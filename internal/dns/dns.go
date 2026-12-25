package dns

import (
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/events"
	"github.com/Aftab700/knock/internal/netlimit"
	"github.com/Aftab700/knock/internal/zones"
	"github.com/libdns/libdns"
	mdns "github.com/miekg/dns"
)

const ttl = 60

type Handler struct {
	IP     net.IP
	IPv6   net.IP
	Store  db.EventRecorder
	Logger *slog.Logger
	TXT    *TXTStore
	Zones  *zones.Registry
	// dashboardDomain is a separate DNS authority, never a payload tenant.
	// Set it before serving requests.
	dashboardDomain string
	buffers         sync.Pool
	invalid         sync.WaitGroup
	udpSlots        *netlimit.Limit
}

// WaitMalformed waits for malformed UDP requests already dispatched by the
// reader, so the database stays open until their replies are recorded.
func (h *Handler) WaitMalformed() { h.invalid.Wait() }

func NewHandler(domains []string, ip net.IP, store db.EventRecorder, logger *slog.Logger, registry *zones.Registry) *Handler {
	h := &Handler{IP: ip, Store: store, Logger: logger, TXT: NewTXTStore(domains), Zones: registry, udpSlots: netlimit.New(128)}
	h.buffers.New = func() any { return make([]byte, 4096) }
	return h
}

// SetUDPLimit configures admission before the handler starts serving.
func (h *Handler) SetUDPLimit(limit *netlimit.Limit) { h.udpSlots = limit }

func (h *Handler) Zone(name string) string {
	return h.Zones.Resolve(name)
}

// SetDashboardDomain enables DNS-01 for a separately delegated dashboard
// hostname without registering a payload apex. Call only before serving DNS.
func (h *Handler) SetDashboardDomain(domain string) {
	h.dashboardDomain = domain
	h.TXT.AddDomain(domain)
}

func (h *Handler) ServeDNS(w mdns.ResponseWriter, req *mdns.Msg) {
	defer func() {
		if w.LocalAddr().Network() == "udp" {
			h.udpSlots.Release()
		}
		if value := recover(); value != nil {
			h.Logger.Error("panic handling DNS request", "panic", value)
		}
	}()
	var eventID int64
	var defaultAnswer []mdns.RR
	resp := new(mdns.Msg)
	resp.SetReply(req)
	if len(resp.Question) > 1 {
		// A reply can represent one selected question without echoing a
		// potentially huge or cross-tenant malformed question section.
		resp.Question = resp.Question[:1]
	}
	resp.Authoritative = true
	resp.Compress = false
	defaultRcode := mdns.RcodeSuccess
	udpLimit := 0
	if w.LocalAddr().Network() == "udp" {
		udpLimit = mdns.MinMsgSize
	}
	if opt := req.IsEdns0(); opt != nil {
		// Advertise only the payload size this listener can serve. A client
		// can request less than 512 bytes, but RFC 6891 treats that as 512.
		size := max(mdns.MinMsgSize, min(int(opt.UDPSize()), 4096))
		resp.SetEdns0(uint16(size), false)
		if udpLimit != 0 {
			udpLimit = size
		}
	}
	if len(req.Question) == 0 {
		// The library delivered a decodable message, so return an empty
		// successful reply. There is no name from which to resolve a tenant.
		resp.Rcode = mdns.RcodeSuccess
		resp.Authoritative = false
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		result, err := h.Store.Record(ctx, db.Event{Protocol: "dns", Kind: "query", Port: 53, Remote: w.RemoteAddr().String(), Data: map[string]any{"question_count": 0, "opcode": req.Opcode}})
		cancel()
		if err != nil {
			events.LogError(h.Logger, "save DNS event", err)
		} else {
			eventID = result.ID
		}
	} else {
		question := req.Question[0]
		name := strings.ToLower(question.Name)
		zone := h.Zone(name)
		base := strings.TrimSuffix(name, ".")
		dashboardDNS := h.dashboardDomain != "" && (base == h.dashboardDomain || strings.HasSuffix(base, "."+h.dashboardDomain))
		if dashboardDNS {
			h.answerDashboard(resp, name, question.Qtype)
			defaultRcode = resp.Rcode
		} else if zone == "" {
			resp.Authoritative = false
		} else {
			h.answer(resp, name, question.Qtype)
		}
		defaultAnswer = resp.Answer
		// ACME challenges live in memory. A database outage must not break
		// certificate issuance or renewal for an otherwise healthy DNS server.
		challenge := zone != "" && question.Qtype == mdns.TypeTXT && len(resp.Answer) != 0
		if !dashboardDNS {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			result, err := h.Store.Record(ctx, db.Event{Protocol: "dns", Kind: "query", Host: strings.TrimSuffix(name, "."), Zone: zone, Port: 53, Remote: w.RemoteAddr().String(), SkipResponse: challenge, Data: map[string]any{"type": dnsCodeName(mdns.TypeToString, "TYPE", question.Qtype), "class": dnsCodeName(mdns.ClassToString, "CLASS", question.Qclass), "question_count": len(req.Question), "opcode": req.Opcode}})
			cancel()
			if err != nil {
				events.LogError(h.Logger, "save DNS event", err)
			} else {
				eventID = result.ID
				if zone != "" && result.Response != nil && result.Response.DNS != nil && !challenge {
					if err := applyResponse(resp, name, *result.Response.DNS); err != nil {
						h.Logger.Error("apply custom DNS response", "error", err)
					}
				}
			}
		}
	}
	if udpLimit != 0 {
		resp.Truncate(udpLimit)
	}
	buf := h.buffers.Get().([]byte)
	defer h.buffers.Put(buf)
	packed, err := resp.PackBuffer(buf)
	if err != nil {
		h.Logger.Error("pack DNS response; using default", "error", err)
		resp.Answer = defaultAnswer
		resp.Rcode = defaultRcode
		resp.Truncated = false
		if udpLimit != 0 {
			resp.Truncate(udpLimit)
		}
		packed, err = resp.PackBuffer(buf)
	}
	if err != nil {
		// A decodable but unrepresentable question can still receive a
		// minimal reply instead of leaving the client waiting.
		resp.Question = nil
		resp.Answer = nil
		resp.Extra = nil
		resp.Truncated = false
		resp.Rcode = mdns.RcodeSuccess
		packed, err = resp.PackBuffer(buf)
	}
	if err == nil {
		_, err = w.Write(packed)
	}
	if err != nil {
		h.Logger.Error("write DNS response", "error", err)
	} else if eventID != 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := h.Store.SaveResponse(ctx, eventID, resp.String()); err != nil {
			events.LogError(h.Logger, "save DNS response", err, "event_id", eventID)
		}
		cancel()
	}
}

func dnsCodeName(names map[uint16]string, prefix string, code uint16) string {
	if name := names[code]; name != "" {
		return name
	}
	return prefix + strconv.Itoa(int(code))
}

// PartialQuestion extracts a first question from a packet that the full DNS
// decoder rejected. It lets malformed traffic with a readable name remain
// visible in the owning zone's interaction log.
func PartialQuestion(packet []byte) (name, qtype, qclass string) {
	if len(packet) < 12 || binary.BigEndian.Uint16(packet[4:6]) == 0 {
		return "", "", ""
	}
	decoded, offset, err := mdns.UnpackDomainName(packet, 12)
	if err != nil {
		return "", "", ""
	}
	name = strings.TrimSuffix(strings.ToLower(decoded), ".")
	if offset+4 > len(packet) {
		return name, "", ""
	}
	qtype = dnsCodeName(mdns.TypeToString, "TYPE", binary.BigEndian.Uint16(packet[offset:offset+2]))
	qclass = dnsCodeName(mdns.ClassToString, "CLASS", binary.BigEndian.Uint16(packet[offset+2:offset+4]))
	return name, qtype, qclass
}

func (h *Handler) answer(resp *mdns.Msg, name string, qtype uint16) {
	base := strings.TrimSuffix(name, ".")
	isApex := h.Zones.IsApex(base)
	h.answerForApex(resp, name, qtype, isApex)
}

func (h *Handler) answerForApex(resp *mdns.Msg, name string, qtype uint16, isApex bool) {
	base := strings.TrimSuffix(name, ".")
	if qtype == mdns.TypeTXT || qtype == mdns.TypeANY {
		for _, value := range h.TXT.Values(base) {
			resp.Answer = append(resp.Answer, &mdns.TXT{Hdr: mdns.RR_Header{Name: name, Rrtype: mdns.TypeTXT, Class: mdns.ClassINET, Ttl: ttl}, Txt: []string{value}})
		}
	}
	if qtype == mdns.TypeA || qtype == mdns.TypeANY {
		if ipv4 := h.IP.To4(); ipv4 != nil {
			resp.Answer = append(resp.Answer, &mdns.A{Hdr: mdns.RR_Header{Name: name, Rrtype: mdns.TypeA, Class: mdns.ClassINET, Ttl: ttl}, A: ipv4})
		}
	}
	if qtype == mdns.TypeAAAA || qtype == mdns.TypeANY {
		if ipv6 := h.IPv6.To16(); ipv6 != nil && h.IPv6.To4() == nil {
			resp.Answer = append(resp.Answer, &mdns.AAAA{Hdr: mdns.RR_Header{Name: name, Rrtype: mdns.TypeAAAA, Class: mdns.ClassINET, Ttl: ttl}, AAAA: ipv6})
		}
	}
	if isApex && (qtype == mdns.TypeNS || qtype == mdns.TypeANY) {
		resp.Answer = append(resp.Answer, &mdns.NS{Hdr: mdns.RR_Header{Name: name, Rrtype: mdns.TypeNS, Class: mdns.ClassINET, Ttl: ttl}, Ns: "ns1." + name})
	}
	if isApex && (qtype == mdns.TypeSOA || qtype == mdns.TypeANY) {
		resp.Answer = append(resp.Answer, &mdns.SOA{Hdr: mdns.RR_Header{Name: name, Rrtype: mdns.TypeSOA, Class: mdns.ClassINET, Ttl: ttl}, Ns: "ns1." + name, Mbox: "hostmaster." + name, Serial: uint32(time.Now().UTC().Unix() / 86400), Refresh: 3600, Retry: 600, Expire: 86400, Minttl: ttl})
	}
}

func (h *Handler) answerDashboard(resp *mdns.Msg, name string, qtype uint16) {
	base := strings.TrimSuffix(name, ".")
	switch base {
	case h.dashboardDomain:
		h.answerForApex(resp, name, qtype, true)
	case "ns1." + h.dashboardDomain:
		if qtype == mdns.TypeA || qtype == mdns.TypeAAAA || qtype == mdns.TypeANY {
			h.answerForApex(resp, name, qtype, false)
		}
	case "_acme-challenge." + h.dashboardDomain:
		if qtype == mdns.TypeTXT || qtype == mdns.TypeANY {
			h.answerForApex(resp, name, mdns.TypeTXT, false)
		}
	default:
		resp.Rcode = mdns.RcodeNameError
	}
	if len(resp.Answer) == 0 {
		// Negative answers identify the DNS authority for ACME SOA discovery
		// and never synthesize wildcard addresses for dashboard subdomains.
		authority := new(mdns.Msg)
		h.answerForApex(authority, h.dashboardDomain+".", mdns.TypeSOA, true)
		resp.Ns = authority.Answer
	}
}

// TXTStore is also the CertMagic DNS provider. The authoritative handler reads
// the same map, so DNS-01 records become visible without an external DNS API.
type TXTStore struct {
	mu      sync.RWMutex
	domains map[string]struct{}
	values  map[string]map[string]int
}

func NewTXTStore(domains []string) *TXTStore {
	allowed := make(map[string]struct{}, len(domains))
	for _, domain := range domains {
		allowed[domain] = struct{}{}
	}
	return &TXTStore{domains: allowed, values: make(map[string]map[string]int)}
}

func (s *TXTStore) AddDomain(domain string) {
	s.mu.Lock()
	s.domains[domain] = struct{}{}
	s.mu.Unlock()
}

func (s *TXTStore) AppendRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	zone = strings.TrimSuffix(strings.ToLower(zone), ".")
	created := make([]libdns.Record, 0, len(records))
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.domains[zone]; !ok {
		return nil, fmt.Errorf("unconfigured DNS zone %q", zone)
	}
	// Validate the complete batch before publishing any challenge. CertMagic
	// treats a provider error as failure and may not clean up partial writes.
	for _, record := range records {
		rr := record.RR()
		if rr.Type != "TXT" || rr.Name == "" {
			return nil, fmt.Errorf("unsupported DNS challenge record %s %q", rr.Type, rr.Name)
		}
	}
	for _, record := range records {
		rr := record.RR()
		name := strings.ToLower(rr.Name + "." + zone)
		if s.values[name] == nil {
			s.values[name] = make(map[string]int)
		}
		s.values[name][rr.Data]++
		created = append(created, libdns.TXT{Name: rr.Name, TTL: rr.TTL, Text: rr.Data})
	}
	return created, nil
}

func (s *TXTStore) DeleteRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	zone = strings.TrimSuffix(strings.ToLower(zone), ".")
	deleted := make([]libdns.Record, 0, len(records))
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.domains[zone]; !ok {
		return nil, fmt.Errorf("unconfigured DNS zone %q", zone)
	}
	for _, record := range records {
		rr := record.RR()
		name := strings.ToLower(rr.Name + "." + zone)
		if count := s.values[name][rr.Data]; count > 0 {
			if count == 1 {
				delete(s.values[name], rr.Data)
			} else {
				s.values[name][rr.Data] = count - 1
			}
			if len(s.values[name]) == 0 {
				delete(s.values, name)
			}
			deleted = append(deleted, libdns.TXT{Name: rr.Name, TTL: rr.TTL, Text: rr.Data})
		}
	}
	return deleted, nil
}

func (s *TXTStore) Values(name string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	values := s.values[name]
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	return result
}
