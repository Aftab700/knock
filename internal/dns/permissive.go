package dns

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/events"
	mdns "github.com/miekg/dns"
)

// DecorateReader handles packets that miekg/dns cannot unpack before they
// reach its discard path. Decodable packets continue through the library.
func (h *Handler) DecorateReader(reader mdns.Reader) mdns.Reader {
	return &permissiveReader{Reader: reader, handler: h}
}

type permissiveReader struct {
	mdns.Reader
	handler *Handler
}

func (r *permissiveReader) ReadTCP(conn net.Conn, timeout time.Duration) ([]byte, error) {
	for {
		packet, err := r.Reader.ReadTCP(conn, timeout)
		if err != nil {
			return nil, err
		}
		if err := decodeError(packet); err == nil {
			return packet, nil
		} else {
			r.handler.serveMalformed(packet, err, conn.RemoteAddr().String(), false, func(reply []byte) error {
				if deadlineErr := conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); deadlineErr != nil {
					return deadlineErr
				}
				defer func() {
					if deadlineErr := conn.SetWriteDeadline(time.Time{}); deadlineErr != nil {
						r.handler.Logger.Error("clear malformed DNS write deadline", "error", deadlineErr)
					}
				}()
				var length [2]byte
				binary.BigEndian.PutUint16(length[:], uint16(len(reply)))
				if writeErr := writeAll(conn, length[:]); writeErr != nil {
					return writeErr
				}
				return writeAll(conn, reply)
			})
		}
	}
}

func writeAll(writer io.Writer, data []byte) error {
	for len(data) != 0 {
		n, err := writer.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func (r *permissiveReader) ReadUDP(conn *net.UDPConn, timeout time.Duration) ([]byte, *mdns.SessionUDP, error) {
	for {
		packet, session, err := r.Reader.ReadUDP(conn, timeout)
		if err != nil {
			return nil, nil, err
		}
		if parseErr := decodeError(packet); parseErr == nil {
			if !r.admitUDP(packet) {
				continue
			}
			return packet, session, nil
		} else {
			packet = append([]byte(nil), packet...)
			remote := session.RemoteAddr().String()
			r.dispatch(func() {
				r.handler.serveMalformed(packet, parseErr, remote, true, func(reply []byte) error {
					_, writeErr := mdns.WriteToSessionUDP(conn, reply, session)
					return writeErr
				})
			})
		}
	}
}

func (r *permissiveReader) ReadPacketConn(conn net.PacketConn, timeout time.Duration) ([]byte, net.Addr, error) {
	base, ok := r.Reader.(mdns.PacketConnReader)
	if !ok {
		return nil, nil, errors.New("DNS reader does not support PacketConn")
	}
	for {
		packet, remote, err := base.ReadPacketConn(conn, timeout)
		if err != nil {
			return nil, nil, err
		}
		if parseErr := decodeError(packet); parseErr == nil {
			if !r.admitUDP(packet) {
				continue
			}
			return packet, remote, nil
		} else {
			packet = append([]byte(nil), packet...)
			r.dispatch(func() {
				r.handler.serveMalformed(packet, parseErr, remote.String(), true, func(reply []byte) error {
					_, writeErr := conn.WriteTo(reply, remote)
					return writeErr
				})
			})
		}
	}
}

func (r *permissiveReader) dispatch(handle func()) {
	if !r.handler.udpSlots.Acquire() {
		// Drop excess datagrams before creating a goroutine or touching SQL.
		return
	}
	r.handler.invalid.Add(1)
	go func() {
		defer func() {
			r.handler.udpSlots.Release()
			r.handler.invalid.Done()
			if value := recover(); value != nil {
				r.handler.Logger.Error("panic handling malformed DNS packet", "panic", value)
			}
		}()
		handle()
	}()
}

func (r *permissiveReader) admitUDP(packet []byte) bool {
	// The DNS library ignores responses, which would otherwise leak a slot.
	if len(packet) < 12 || packet[2]&0x80 != 0 {
		return false
	}
	return r.handler.udpSlots.Acquire()
}

func decodeError(packet []byte) error {
	var request mdns.Msg
	return request.Unpack(packet)
}

func (h *Handler) serveMalformed(packet []byte, parseErr error, remote string, udp bool, write func([]byte) error) {
	defer func() {
		if value := recover(); value != nil {
			h.Logger.Error("panic handling malformed DNS request", "panic", value)
		}
	}()
	name, qtype, qclass := PartialQuestion(packet)
	zone := h.Zone(name)
	data := map[string]any{"raw": packet, "parse_error": parseErr.Error(), "type": qtype, "class": qclass}
	if len(packet) >= 12 {
		data["question_count"] = int(binary.BigEndian.Uint16(packet[4:6]))
		data["opcode"] = int(binary.BigEndian.Uint16(packet[2:4])>>11) & 0xf
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	result, err := h.Store.Record(ctx, db.Event{Protocol: "dns", Kind: "invalid", Host: name, Zone: zone, Port: 53, Remote: remote, Data: data})
	cancel()
	if err != nil {
		events.LogError(h.Logger, "save malformed DNS packet", err)
	}
	if len(packet) >= 3 && packet[2]&0x80 != 0 {
		return
	}
	request := new(mdns.Msg)
	if len(packet) >= 2 {
		request.Id = binary.BigEndian.Uint16(packet[:2])
	} else if len(packet) == 1 {
		request.Id = uint16(packet[0]) << 8
	}
	if len(packet) >= 4 {
		request.Opcode = int(binary.BigEndian.Uint16(packet[2:4])>>11) & 0xf
	}
	if name != "" && qtype != "" && qclass != "" {
		questionName := name + "."
		_, offset, unpackErr := mdns.UnpackDomainName(packet, 12)
		if unpackErr == nil && offset+4 <= len(packet) {
			request.Question = []mdns.Question{{Name: questionName, Qtype: binary.BigEndian.Uint16(packet[offset : offset+2]), Qclass: binary.BigEndian.Uint16(packet[offset+2 : offset+4])}}
		}
	}
	response := new(mdns.Msg)
	response.SetReply(request)
	response.Authoritative = zone != ""
	if len(request.Question) != 0 && zone != "" {
		h.answer(response, request.Question[0].Name, request.Question[0].Qtype)
	}
	defaultAnswer := response.Answer
	if err == nil && zone != "" && result.Response != nil && result.Response.DNS != nil {
		if applyErr := applyResponse(response, name+".", *result.Response.DNS); applyErr != nil {
			h.Logger.Error("apply custom malformed DNS response", "error", applyErr)
		}
	}
	if udp {
		response.Truncate(mdns.MinMsgSize)
	}
	buf := h.buffers.Get().([]byte)
	defer h.buffers.Put(buf)
	packed, packErr := response.PackBuffer(buf)
	if packErr != nil {
		h.Logger.Error("pack malformed DNS response", "error", packErr)
		response.Answer = defaultAnswer
		response.Rcode = mdns.RcodeSuccess
		response.Truncated = false
		if udp {
			response.Truncate(mdns.MinMsgSize)
		}
		packed, packErr = response.PackBuffer(buf)
	}
	if packErr != nil {
		response.Question = nil
		response.Answer = nil
		response.Ns = nil
		response.Extra = nil
		response.Truncated = false
		response.Rcode = mdns.RcodeSuccess
		packed, packErr = response.PackBuffer(buf)
	}
	if packErr == nil {
		if writeErr := write(packed); writeErr != nil {
			h.Logger.Error("write malformed DNS response", "error", writeErr)
		} else if err == nil {
			responseCtx, responseCancel := context.WithTimeout(context.Background(), 2*time.Second)
			if saveErr := h.Store.SaveResponse(responseCtx, result.ID, response.String()); saveErr != nil {
				events.LogError(h.Logger, "save malformed DNS response", saveErr, "event_id", result.ID)
			}
			responseCancel()
		}
	} else {
		h.Logger.Error("pack malformed DNS fallback", "error", fmt.Errorf("response: %w", packErr))
	}
}
