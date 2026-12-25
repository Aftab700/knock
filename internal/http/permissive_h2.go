package httpserver

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/http2/hpack"
)

const h2CaptureHeader = "x-knock-original-h2-headers"

type h2CaptureContextKey struct{}

const maxH2FrameSize = 16 << 10
const maxH2HeaderBlock = 256 << 10
const maxH2TrackedStreams = 128

type h2Capture struct {
	Fields     map[string][]string `json:"fields"`
	Raw        []byte              `json:"raw"`
	Truncated  bool                `json:"truncated"`
	ParseError string              `json:"parse_error,omitempty"`
}

// The standard HTTP/2 server rejects invalid header fields before invoking
// a handler. This connection decodes header blocks, preserves their originals,
// and passes safe equivalents into that server.
type permissiveH2Conn struct {
	*tls.Conn
	pending    []byte
	preface    bool
	remaining  int
	decoder    *hpack.Decoder
	encoder    *hpack.Encoder
	encoded    bytes.Buffer
	serverName string
	streams    map[uint32]struct{}
}

func newPermissiveH2Conn(conn *tls.Conn) net.Conn {
	c := &permissiveH2Conn{Conn: conn, serverName: conn.ConnectionState().ServerName, streams: make(map[uint32]struct{})}
	c.decoder = hpack.NewDecoder(4096, nil)
	c.decoder.SetMaxStringLength(1 << 20)
	c.encoder = hpack.NewEncoder(&c.encoded)
	return c
}

func (c *permissiveH2Conn) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if len(c.pending) == 0 && c.remaining > 0 {
		n, err := c.Conn.Read(dst[:min(len(dst), c.remaining)])
		c.remaining -= n
		return n, err
	}
	if len(c.pending) == 0 {
		if !c.preface {
			c.preface = true
			c.pending = make([]byte, 24)
			if _, err := io.ReadFull(c.Conn, c.pending); err != nil {
				return 0, err
			}
		} else {
			var header [9]byte
			_, err := io.ReadFull(c.Conn, header[:])
			if err != nil {
				return 0, err
			}
			length := int(header[0])<<16 | int(header[1])<<8 | int(header[2])
			if length > maxH2FrameSize {
				return 0, errors.New("HTTP/2 frame exceeds receive limit")
			}
			if header[3] != 1 { // Only HEADERS need full-frame buffering.
				if header[3] == 3 || header[3] == 0 && header[4]&0x1 != 0 {
					delete(c.streams, binary.BigEndian.Uint32(header[5:9])&0x7fffffff)
				}
				c.pending = append(c.pending, header[:]...)
				c.remaining = length
			} else {
				frame := make([]byte, 9+length)
				copy(frame, header[:])
				if _, err := io.ReadFull(c.Conn, frame[9:]); err != nil {
					return 0, err
				}
				c.pending, err = c.rewriteFrame(frame)
				if err != nil {
					return 0, err
				}
			}
		}
	}
	n := copy(dst, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (c *permissiveH2Conn) readFrame() ([]byte, error) {
	var header [9]byte
	if _, err := io.ReadFull(c.Conn, header[:]); err != nil {
		return nil, err
	}
	length := int(header[0])<<16 | int(header[1])<<8 | int(header[2])
	if length > maxH2FrameSize {
		return nil, errors.New("HTTP/2 frame exceeds receive limit")
	}
	frame := make([]byte, 9+length)
	copy(frame, header[:])
	_, err := io.ReadFull(c.Conn, frame[9:])
	return frame, err
}

func (c *permissiveH2Conn) rewriteFrame(frame []byte) ([]byte, error) {
	if frame[3] != 1 { // HEADERS
		if frame[3] == 0 && frame[4]&0x1 != 0 { // DATA with END_STREAM
			delete(c.streams, binary.BigEndian.Uint32(frame[5:9])&0x7fffffff)
		}
		return frame, nil
	}
	streamID := binary.BigEndian.Uint32(frame[5:9]) & 0x7fffffff
	if streamID == 0 {
		return frame, nil
	}
	endStream := frame[4]&0x1 != 0
	_, trailer := c.streams[streamID]
	if !trailer && len(c.streams) >= maxH2TrackedStreams {
		return nil, errors.New("too many HTTP/2 streams")
	}
	c.streams[streamID] = struct{}{}
	fragment, err := h2HeaderFragment(frame)
	if err != nil {
		return nil, err
	}
	block := append([]byte(nil), fragment...)
	continuations := 0
	for frame[4]&0x4 == 0 { // END_HEADERS
		continuations++
		if continuations > 64 {
			return nil, errors.New("too many HTTP/2 header continuations")
		}
		frame, err = c.readFrame()
		if err != nil {
			return nil, err
		}
		if frame[3] != 9 || binary.BigEndian.Uint32(frame[5:9])&0x7fffffff != streamID {
			return nil, errors.New("HTTP/2 header block interrupted")
		}
		if len(block)+len(frame)-9 > maxH2HeaderBlock {
			return nil, errors.New("HTTP/2 header block exceeds receive limit")
		}
		block = append(block, frame[9:]...)
	}
	fields := make([]hpack.HeaderField, 0, 16)
	fieldBytes := 0
	overflow := false
	c.decoder.SetEmitFunc(func(field hpack.HeaderField) {
		fieldBytes += len(field.Name) + len(field.Value)
		if len(fields) < maxHeadFields && fieldBytes <= maxCapturedHead {
			fields = append(fields, field)
		} else {
			overflow = true
		}
	})
	_, decodeErr := c.decoder.Write(block)
	if closeErr := c.decoder.Close(); decodeErr == nil {
		decodeErr = closeErr
	}
	if decodeErr != nil {
		if !trailer {
			fields = c.fallbackH2Fields()
		}
		capture := h2Capture{Raw: append([]byte(nil), block[:min(len(block), maxCapturedHead)]...), Truncated: len(block) > maxCapturedHead, ParseError: decodeErr.Error()}
		fields = append(fields, hpack.HeaderField{Name: h2CaptureHeader, Value: encodeH2Capture(capture)})
	} else if overflow || malformedH2Fields(fields, trailer) {
		fields = c.sanitizeH2Fields(fields, trailer, overflow)
	}
	if !trailer && !endStream {
		declared := false
		for _, field := range fields {
			if field.Name == "trailer" && strings.Contains(strings.ToLower(field.Value), h2CaptureHeader) {
				declared = true
				break
			}
		}
		if !declared {
			fields = append(fields, hpack.HeaderField{Name: "trailer", Value: h2CaptureHeader})
		}
	}
	c.encoded.Reset()
	for _, field := range fields {
		if err := c.encoder.WriteField(field); err != nil {
			return nil, fmt.Errorf("encode HTTP/2 field: %w", err)
		}
	}
	if endStream {
		delete(c.streams, streamID)
	}
	return packH2Headers(streamID, endStream, c.encoded.Bytes()), nil
}

func h2HeaderFragment(frame []byte) ([]byte, error) {
	payload := frame[9:]
	if frame[4]&0x8 != 0 { // PADDED
		if len(payload) == 0 {
			return nil, errors.New("empty padded HTTP/2 HEADERS")
		}
		padding := int(payload[0])
		payload = payload[1:]
		if padding > len(payload) {
			return nil, errors.New("invalid HTTP/2 HEADERS padding")
		}
		payload = payload[:len(payload)-padding]
	}
	if frame[4]&0x20 != 0 { // PRIORITY
		if len(payload) < 5 {
			return nil, errors.New("short HTTP/2 HEADERS priority")
		}
		payload = payload[5:]
	}
	return payload, nil
}

func (c *permissiveH2Conn) fallbackH2Fields() []hpack.HeaderField {
	host := c.serverName
	if !validHost(host) {
		host = "localhost"
	}
	return []hpack.HeaderField{{Name: ":method", Value: "GET"}, {Name: ":scheme", Value: "https"}, {Name: ":authority", Value: host}, {Name: ":path", Value: "/"}}
}

func malformedH2Fields(fields []hpack.HeaderField, trailer bool) bool {
	seen := make(map[string]bool, 5)
	regular := false
	method := ""
	for _, field := range fields {
		if strings.HasPrefix(field.Name, ":") {
			if trailer {
				return true
			}
			if regular || seen[field.Name] {
				return true
			}
			seen[field.Name] = true
			switch field.Name {
			case ":method":
				if !validToken(field.Value) {
					return true
				}
				method = field.Value
			case ":scheme":
				if field.Value != "http" && field.Value != "https" {
					return true
				}
			case ":authority":
				if !validHost(field.Value) {
					return true
				}
			case ":path":
				if _, err := url.ParseRequestURI(field.Value); err != nil {
					return true
				}
			case ":protocol":
			default:
				return true
			}
		} else if field.Name == h2CaptureHeader || field.Name == "" || !validToken(field.Name) || strings.ToLower(field.Name) != field.Name || isH2ForbiddenHeader(field.Name, field.Value) {
			return true
		} else {
			regular = true
			if field.Name == "content-length" {
				if seen[field.Name] || !validContentLength(field.Value) {
					return true
				}
				seen[field.Name] = true
			}
		}
		if !validHeaderValue(field.Value) {
			return true
		}
	}
	if !trailer && (!seen[":method"] || !seen[":authority"] || method != "CONNECT" && (!seen[":path"] || !seen[":scheme"])) {
		return true
	}
	return false
}

func isH2ForbiddenHeader(name, value string) bool {
	switch name {
	case "connection", "proxy-connection", "keep-alive", "transfer-encoding", "upgrade":
		return true
	case "te":
		return !strings.EqualFold(value, "trailers")
	}
	return false
}

func (c *permissiveH2Conn) sanitizeH2Fields(original []hpack.HeaderField, trailer, truncated bool) []hpack.HeaderField {
	capture := h2Capture{Fields: make(map[string][]string), Truncated: truncated}
	var raw bytes.Buffer
	for _, field := range original {
		capture.Fields[field.Name] = append(capture.Fields[field.Name], field.Value)
		if raw.Len()+len(field.Name)+len(field.Value)+4 <= maxCapturedHead {
			fmt.Fprintf(&raw, "%s: %s\r\n", field.Name, field.Value)
		} else {
			capture.Truncated = true
		}
	}
	capture.Raw = raw.Bytes()
	var fields []hpack.HeaderField
	if !trailer {
		fields = c.fallbackH2Fields()
	}
	seen := make(map[string]bool, 4)
	seenLength := false
	for _, field := range original {
		name, value := field.Name, field.Value
		if strings.HasPrefix(name, ":") {
			// Pseudo headers are never legal in trailers; there are no
			// fallback request fields to update in a trailer block.
			if trailer {
				continue
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			switch name {
			case ":method":
				if validToken(value) {
					fields[0].Value = value
				}
			case ":scheme":
				if value == "http" || value == "https" {
					fields[1].Value = value
				}
			case ":authority":
				if validHost(value) {
					fields[2].Value = value
				}
			case ":path":
				if _, err := url.ParseRequestURI(value); err == nil {
					fields[3].Value = value
				}
			}
			continue
		}
		if name == "" || !validToken(name) || strings.ToLower(name) != name || isH2ForbiddenHeader(name, value) || name == h2CaptureHeader {
			continue
		}
		if name == "content-length" {
			if seenLength || !validContentLength(value) {
				continue
			}
			seenLength = true
		}
		if !validHeaderValue(value) {
			value = cleanHeaderValue(value)
		}
		fields = append(fields, hpack.HeaderField{Name: name, Value: value})
	}
	fields = append(fields, hpack.HeaderField{Name: h2CaptureHeader, Value: encodeH2Capture(capture)})
	return fields
}

func encodeH2Capture(capture h2Capture) string {
	encoded, err := json.Marshal(capture)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(encoded)
}

func decodeH2Capture(encoded string) (h2Capture, bool) {
	var capture h2Capture
	if len(encoded) > 512<<10 {
		return capture, false
	}
	payload, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || json.Unmarshal(payload, &capture) != nil {
		return h2Capture{}, false
	}
	return capture, true
}

func packH2Headers(streamID uint32, endStream bool, block []byte) []byte {
	var output []byte
	first := true
	for {
		length := min(len(block), 16<<10)
		typeByte := byte(9) // CONTINUATION
		flags := byte(0)
		if first {
			typeByte = 1 // HEADERS
			if endStream {
				flags |= 0x1
			}
		}
		if length == len(block) {
			flags |= 0x4 // END_HEADERS
		}
		start := len(output)
		output = append(output, 0, 0, 0, typeByte, flags, 0, 0, 0, 0)
		output[start] = byte(length >> 16)
		output[start+1] = byte(length >> 8)
		output[start+2] = byte(length)
		binary.BigEndian.PutUint32(output[start+5:start+9], streamID)
		output = append(output, block[:length]...)
		block = block[length:]
		if len(block) == 0 {
			return output
		}
		first = false
	}
}
