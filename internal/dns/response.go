package dns

import (
	"fmt"
	"net"

	mdns "github.com/miekg/dns"
	"github.com/Aftab700/knock/internal/responses"
)

func applyResponse(message *mdns.Msg, name string, response responses.DNS) error {
	if response.Type == "NXDOMAIN" {
		message.Answer = nil
		message.Rcode = mdns.RcodeNameError
		return nil
	}
	header := mdns.RR_Header{Name: name, Class: mdns.ClassINET, Ttl: response.TTL}
	var record mdns.RR
	switch response.Type {
	case "A":
		header.Rrtype = mdns.TypeA
		record = &mdns.A{Hdr: header, A: net.ParseIP(response.Value).To4()}
	case "AAAA":
		header.Rrtype = mdns.TypeAAAA
		record = &mdns.AAAA{Hdr: header, AAAA: net.ParseIP(response.Value).To16()}
	case "TXT":
		header.Rrtype = mdns.TypeTXT
		parts := make([]string, 0, (len(response.Value)+254)/255)
		for value := response.Value; len(value) > 0; {
			size := min(len(value), 255)
			parts = append(parts, value[:size])
			value = value[size:]
		}
		record = &mdns.TXT{Hdr: header, Txt: parts}
	case "CNAME":
		header.Rrtype = mdns.TypeCNAME
		record = &mdns.CNAME{Hdr: header, Target: mdns.Fqdn(response.Value)}
	case "MX":
		header.Rrtype = mdns.TypeMX
		record = &mdns.MX{Hdr: header, Preference: response.Preference, Mx: mdns.Fqdn(response.Value)}
	case "NS":
		header.Rrtype = mdns.TypeNS
		record = &mdns.NS{Hdr: header, Ns: mdns.Fqdn(response.Value)}
	default:
		return fmt.Errorf("unsupported DNS response type %q", response.Type)
	}
	message.Rcode = mdns.RcodeSuccess
	message.Answer = []mdns.RR{record}
	return nil
}
