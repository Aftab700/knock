package responses

import (
	"fmt"
	"net"
	"net/http"
	"strings"

	mdns "github.com/miekg/dns"
)

// Config describes the reply produced by a matching rule. An empty protocol
// records a match without changing the listener's default reply.
type Config struct {
	Protocol string `json:"protocol,omitempty"`
	HTTP     *HTTP  `json:"http,omitempty"`
	DNS      *DNS   `json:"dns,omitempty"`
	SMTP     *SMTP  `json:"smtp,omitempty"`
}

type HTTP struct {
	Status      int               `json:"status"`
	ContentType string            `json:"content_type"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body"`
}

type DNS struct {
	Type       string       `json:"type"`
	Value      string       `json:"value"`
	TTL        uint32       `json:"ttl"`
	Preference uint16       `json:"preference,omitempty"`
	Sequence   *DNSSequence `json:"sequence,omitempty"`
}

type DNSSequence struct {
	FirstCount  int `json:"first_count"`
	SecondCount int `json:"second_count"`
	Second      DNS `json:"second"`
}

type SMTP struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (c Config) AppliesTo(protocol, kind, dnsQueryType string) bool {
	if c.Protocol != protocol {
		return false
	}
	if protocol == "smtp" {
		return kind == "message" || kind == "command"
	}
	if protocol == "dns" {
		return c.DNS != nil && (c.DNS.Type == "NXDOMAIN" || c.DNS.Type == dnsQueryType || dnsQueryType == "ANY" || c.DNS.Type == "CNAME" && (dnsQueryType == "A" || dnsQueryType == "AAAA"))
	}
	return true
}

func (c Config) Validate() error {
	switch c.Protocol {
	case "":
		if c.HTTP != nil || c.DNS != nil || c.SMTP != nil {
			return fmt.Errorf("response protocol is required")
		}
		return nil
	case "http":
		if c.HTTP == nil || c.DNS != nil || c.SMTP != nil {
			return fmt.Errorf("HTTP response fields are required")
		}
		return c.HTTP.validate()
	case "dns":
		if c.DNS == nil || c.HTTP != nil || c.SMTP != nil {
			return fmt.Errorf("DNS response fields are required")
		}
		return c.DNS.validate()
	case "smtp":
		if c.SMTP == nil || c.HTTP != nil || c.DNS != nil {
			return fmt.Errorf("SMTP response fields are required")
		}
		return c.SMTP.validate()
	default:
		return fmt.Errorf("unsupported response protocol %q", c.Protocol)
	}
}

func (r HTTP) validate() error {
	if r.Status < 200 || r.Status > 999 {
		return fmt.Errorf("HTTP final status must be 200–999")
	}
	if (r.Status == http.StatusNoContent || r.Status == http.StatusResetContent || r.Status == http.StatusNotModified) && r.Body != "" {
		return fmt.Errorf("HTTP status %d cannot have a body", r.Status)
	}
	if strings.ContainsAny(r.ContentType, "\r\n\x00") {
		return fmt.Errorf("invalid HTTP content type")
	}
	for name, value := range r.Headers {
		if !validHeaderName(name) || strings.ContainsAny(value, "\r\n\x00") {
			return fmt.Errorf("invalid HTTP header %q", name)
		}
	}
	return nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' {
			continue
		}
		switch ch {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		}
		return false
	}
	return true
}

func (r DNS) validate() error {
	if r.Sequence != nil {
		s := r.Sequence
		if s.FirstCount < 1 || s.FirstCount > 1000000 || s.SecondCount < 1 || s.SecondCount > 1000000 {
			return fmt.Errorf("DNS sequence counts must be between 1 and 1000000")
		}
		if s.Second.Sequence != nil || s.Second.Type != r.Type {
			return fmt.Errorf("DNS sequence responses must have the same record type and cannot be nested")
		}
		if err := s.Second.validate(); err != nil {
			return fmt.Errorf("second DNS response: %w", err)
		}
	}
	if r.Type == "NXDOMAIN" {
		return nil
	}
	if r.Value == "" && r.Type != "TXT" {
		return fmt.Errorf("DNS record value is required")
	}
	switch r.Type {
	case "A":
		if net.ParseIP(r.Value).To4() == nil {
			return fmt.Errorf("A record requires an IPv4 address")
		}
	case "AAAA":
		ip := net.ParseIP(r.Value)
		if ip == nil || ip.To4() != nil {
			return fmt.Errorf("AAAA record requires an IPv6 address")
		}
	case "TXT":
		if len(r.Value) > mdns.MaxMsgSize {
			return fmt.Errorf("TXT record exceeds the DNS message size limit")
		}
	case "CNAME", "MX", "NS":
		if _, ok := mdns.IsDomainName(mdns.Fqdn(r.Value)); !ok {
			return fmt.Errorf("%s record requires a domain name", r.Type)
		}
	default:
		return fmt.Errorf("unsupported DNS response type %q", r.Type)
	}
	return nil
}

func (r SMTP) validate() error {
	if r.Code < 100 || r.Code > 999 {
		return fmt.Errorf("SMTP DATA code must be 100–999")
	}
	if strings.ContainsAny(r.Message, "\r\x00") {
		return fmt.Errorf("SMTP reply text cannot contain CR or NUL")
	}
	return nil
}
