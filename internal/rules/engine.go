package rules

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/responses"
	"github.com/expr-lang/expr/vm"
)

type compiledRule struct {
	id       int64
	zoneID   int64
	program  *vm.Program
	response responses.Config
}

type ruleKey struct {
	zone     string
	protocol string
}

type Engine struct {
	store   *db.Store
	logger  *slog.Logger
	onMatch func(ruleID, eventID int64, protocol string)
	mu      sync.Mutex
	active  atomic.Pointer[map[ruleKey][]compiledRule]
}

// NewEngine accepts an optional notification function called after a new match
// is persisted. It must return without waiting for I/O.
func NewEngine(store *db.Store, logger *slog.Logger, onMatch func(ruleID, eventID int64, protocol string)) *Engine {
	engine := &Engine{store: store, logger: logger, onMatch: onMatch}
	empty := make(map[ruleKey][]compiledRule)
	engine.active.Store(&empty)
	return engine
}

func (e *Engine) Reload(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	rows, err := e.store.DB.QueryContext(ctx, `SELECT r.id, r.zone_id, z.name, r.protocol, r.expression, r.response FROM rules r JOIN zones z ON z.id = r.zone_id WHERE r.enabled = true ORDER BY r.id ASC`)
	if err != nil {
		return fmt.Errorf("load rules: %w", err)
	}
	defer rows.Close()
	next := make(map[ruleKey][]compiledRule)
	for rows.Next() {
		var id, zoneID int64
		var zone, protocol, source string
		var raw []byte
		if err := rows.Scan(&id, &zoneID, &zone, &protocol, &source, &raw); err != nil {
			return err
		}
		var response responses.Config
		if err := json.Unmarshal(raw, &response); err != nil {
			e.logger.Error("skip invalid stored response", "rule_id", id, "error", err)
			continue
		}
		if err := response.Validate(); err != nil {
			e.logger.Error("skip invalid stored response", "rule_id", id, "error", err)
			continue
		}
		if response.Protocol != "" && response.Protocol != protocol {
			e.logger.Error("skip mismatched stored response", "rule_id", id)
			continue
		}
		program, err := CompileFor(protocol, source)
		if err != nil {
			e.logger.Error("skip invalid stored rule", "rule_id", id, "error", err)
			continue
		}
		key := ruleKey{zone: zone, protocol: protocol}
		next[key] = append(next[key], compiledRule{id: id, zoneID: zoneID, program: program, response: response})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	e.active.Store(&next)
	return nil
}

func (e *Engine) RemoveZone(zone string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	current := *e.active.Load()
	next := make(map[ruleKey][]compiledRule, len(current))
	for key, compiled := range current {
		if key.zone != zone {
			next[key] = compiled
		}
	}
	e.active.Store(&next)
}

func (e *Engine) Evaluate(ctx context.Context, eventID int64, event db.Event) (*responses.Config, error) {
	rules := (*e.active.Load())[ruleKey{zone: event.Zone, protocol: event.Protocol}]
	if len(rules) == 0 {
		return nil, nil
	}
	input := ContextFromEvent(event)
	var selected *responses.Config
	for i := range rules {
		if err := ctx.Err(); err != nil {
			return selected, err
		}
		rule := &rules[i]
		matched, err := MatchFor(rule.program, event.Protocol, input)
		if err != nil {
			e.logger.Error("evaluate rule", "rule_id", rule.id, "error", err)
			continue
		}
		if matched {
			var sequenceResponse *responses.Config
			if rule.response.DNS != nil && rule.response.DNS.Sequence != nil {
				position, err := e.store.AdvanceDNSResponse(ctx, rule.id, rule.response)
				if err != nil {
					e.logger.Error("advance DNS response sequence", "rule_id", rule.id, "error", err)
				} else {
					chosen := rule.response
					if position >= rule.response.DNS.Sequence.FirstCount {
						chosen.DNS = &rule.response.DNS.Sequence.Second
					}
					sequenceResponse = &chosen
				}
			}
			if selected == nil && !event.SkipResponse && rule.response.AppliesTo(event.Protocol, event.Kind, input.DNS.Type) {
				if rule.response.DNS != nil && rule.response.DNS.Sequence != nil {
					selected = sequenceResponse
				} else {
					selected = &rule.response
				}
			}
			saved, err := e.store.SaveRuleMatch(ctx, rule.zoneID, rule.id, eventID)
			if err != nil {
				return selected, fmt.Errorf("save rule match: %w", err)
			}
			if saved && e.onMatch != nil {
				e.onMatch(rule.id, eventID, event.Protocol)
			}
		}
	}
	return selected, nil
}

func ContextFromEvent(event db.Event) Context {
	value := Context{Protocol: event.Protocol, Kind: event.Kind, Zone: event.Zone, Host: event.Host}
	switch data := event.Data.(type) {
	case map[string]any:
		switch event.Protocol {
		case "http":
			value.Req.Method, _ = data["method"].(string)
			value.Req.Path, _ = data["path"].(string)
			value.Req.Host = event.Host
			value.Req.HostHeader, _ = data["host_header"].(string)
			value.Req.RawRequestLine, _ = data["raw_request_line"].([]byte)
			value.Req.RawHeaders, _ = data["raw_headers"].([]byte)
			value.Req.RawTrailers, _ = data["raw_trailers"].([]byte)
			value.Req.Malformed, _ = data["malformed"].(bool)
			value.Req.HeadersTruncated, _ = data["headers_truncated"].(bool)
			value.Req.TrailersTruncated, _ = data["trailers_truncated"].(bool)
			value.Req.Proto, _ = data["proto"].(string)
			switch body := data["body"].(type) {
			case []byte:
				value.Req.Body = string(body)
			case string:
				value.Req.Body = body
			}
			value.Req.BodyError, _ = data["body_error"].(string)
			value.Req.Truncated, _ = data["truncated"].(bool)
			if headers, ok := data["headers"].(http.Header); ok {
				value.Req.Headers = map[string][]string(headers)
			}
			if trailers, ok := data["trailers"].(http.Header); ok {
				value.Req.Trailers = map[string][]string(trailers)
			}
			value.Req.Remote = event.Remote
		case "dns":
			value.DNS.Name = event.Host
			value.DNS.Type, _ = data["type"].(string)
			value.DNS.Class, _ = data["class"].(string)
			value.DNS.Raw, _ = data["raw"].([]byte)
			value.DNS.ParseError, _ = data["parse_error"].(string)
			value.DNS.QuestionCount, _ = data["question_count"].(int)
			value.DNS.Opcode, _ = data["opcode"].(int)
			value.DNS.Remote = event.Remote
		case "smtp":
			value.SMTP.Command, _ = data["command"].(string)
			value.SMTP.Argument, _ = data["argument"].(string)
			value.SMTP.From, _ = data["from"].(string)
			value.SMTP.To, _ = data["to"].([]string)
			value.SMTP.MailCommand, _ = data["mail_command"].(string)
			value.SMTP.RcptCommands, _ = data["rcpt_commands"].([]string)
			value.SMTP.DataCommand, _ = data["data_command"].(string)
			value.SMTP.Headers, _ = data["headers"].(map[string][]string)
			value.SMTP.Raw, _ = data["raw"].([]byte)
			value.SMTP.HeaderError, _ = data["header_error"].(string)
			value.SMTP.ReadError, _ = data["read_error"].(string)
			value.SMTP.Truncated, _ = data["truncated"].(bool)
			value.SMTP.EnvelopeTruncated, _ = data["envelope_truncated"].(bool)
			value.SMTP.RecipientCount, _ = data["recipient_count"].(int)
			value.SMTP.RecipientTruncated, _ = data["recipient_truncated"].(bool)
			value.SMTP.Token, _ = data["token"].(string)
			value.SMTP.Port = event.Port
			value.SMTP.Remote = event.Remote
		}
	case map[string]string:
		if event.Protocol == "smtp" {
			value.SMTP.Command = data["command"]
			value.SMTP.Argument = data["argument"]
			value.SMTP.Username = data["username"]
			value.SMTP.Password = data["password"]
			value.SMTP.Token = data["token"]
			value.SMTP.Port = event.Port
			value.SMTP.Remote = event.Remote
		}
	}
	return value
}
