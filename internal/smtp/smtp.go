package smtpserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/events"
	"github.com/Aftab700/knock/internal/responses"
	"github.com/emersion/go-sasl"
	smtp "github.com/emersion/go-smtp"
)

type ZoneFunc func(string) string

func NewServer(store db.EventRecorder, zoneFor ZoneFunc, port int, tlsConfig *tls.Config) *smtp.Server {
	backend := smtp.BackendFunc(func(conn *smtp.Conn) (smtp.Session, error) {
		tlsZone := ""
		if state, ok := conn.TLSConnectionState(); ok {
			tlsZone = zoneFor(state.ServerName)
		}
		return &session{store: store, zoneFor: zoneFor, port: port, remote: conn.Conn().RemoteAddr().String(), tlsZone: tlsZone, conn: conn}, nil
	})
	server := smtp.NewServer(backend)
	server.Domain = "knock.local"
	server.TLSConfig = tlsConfig
	// Knock accepts submitted credentials on every configured SMTP port.
	server.AllowInsecureAuth = true
	// DATA is stored with a 64 KiB cap below. Do not refuse a proof because
	// its declared size, recipient count, or line length exceeds mail defaults.
	server.MaxMessageBytes = 0
	server.MaxRecipients = 0
	server.MaxLineLength = 0
	server.Permissive = true
	server.OnCommand = func(conn *smtp.Conn, command, argument string) (int64, int, string) {
		zone := ""
		if state, ok := conn.TLSConnectionState(); ok {
			zone = zoneFor(state.ServerName)
		}
		if zone == "" {
			zone = zoneFor(conn.Hostname())
		}
		if zone == "" {
			if at := strings.LastIndexByte(argument, '@'); at >= 0 {
				zone = zoneFor(strings.Trim(argument[at+1:], "<> \t"))
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		result, err := store.Record(ctx, db.Event{Protocol: "smtp", Kind: "command", Host: zone, Zone: zone, Port: port, Remote: conn.Conn().RemoteAddr().String(), Data: map[string]any{"command": command, "argument": argument, "raw_command": []byte(conn.CommandRaw()), "truncated": conn.CommandTruncated()}})
		if err != nil {
			events.LogError(slog.Default(), "save SMTP command", err)
			return 0, 0, ""
		}
		if result.Response != nil && result.Response.SMTP != nil {
			return result.ID, result.Response.SMTP.Code, result.Response.SMTP.Message
		}
		return result.ID, 0, ""
	}
	server.OnCommandResponse = func(_ *smtp.Conn, eventID int64, raw string) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := store.SaveResponse(ctx, eventID, raw); err != nil {
			events.LogError(slog.Default(), "save SMTP command response", err, "event_id", eventID)
		}
	}
	server.OnRawAuth = func(conn *smtp.Conn, mechanism, token string) {
		zone := ""
		if state, ok := conn.TLSConnectionState(); ok {
			zone = zoneFor(state.ServerName)
		}
		if zone == "" {
			zone = zoneFor(conn.Hostname())
		}
		if zone == "" {
			if at := strings.LastIndexByte(token, '@'); at >= 0 {
				zone = zoneFor(strings.Trim(token[at+1:], "<> \t"))
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		result, err := store.Record(ctx, db.Event{Protocol: "smtp", Kind: "auth", Host: zone, Zone: zone, Port: port, Remote: conn.Conn().RemoteAddr().String(), Data: map[string]any{"mechanism": mechanism, "token": token, "raw_token": []byte(token), "truncated": conn.CommandTruncated()}})
		if err != nil {
			events.LogError(slog.Default(), "save malformed SMTP authentication", err)
			return
		}
		if err := store.SaveResponse(ctx, result.ID, "235 2.7.0 Authentication successful\r\n"); err != nil {
			events.LogError(slog.Default(), "save malformed SMTP authentication response", err, "event_id", result.ID)
		}
	}
	server.OnAuthStep = func(conn *smtp.Conn, mechanism, token string) {
		zone := ""
		if state, ok := conn.TLSConnectionState(); ok {
			zone = zoneFor(state.ServerName)
		}
		if zone == "" {
			zone = zoneFor(conn.Hostname())
		}
		if zone == "" {
			if decoded, err := base64.StdEncoding.DecodeString(token); err == nil {
				if at := bytes.LastIndexByte(decoded, '@'); at >= 0 {
					zone = zoneFor(strings.Trim(string(decoded[at+1:]), "<> \t\x00"))
				}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := store.Record(ctx, db.Event{Protocol: "smtp", Kind: "auth_step", Host: zone, Zone: zone, Port: port, Remote: conn.Conn().RemoteAddr().String(), Data: map[string]any{"mechanism": mechanism, "token": token, "raw_token": []byte(token)}}); err != nil {
			events.LogError(slog.Default(), "save SMTP authentication step", err)
		}
	}
	server.ReadTimeout = 2 * time.Minute
	server.WriteTimeout = 30 * time.Second
	return server
}

type session struct {
	store              db.EventRecorder
	zoneFor            ZoneFunc
	port               int
	remote             string
	tlsZone            string
	conn               *smtp.Conn
	from               string
	to                 []string
	mailCommand        string
	rcptCommands       []string
	recipientCount     int
	recipientTruncated bool
	envelopeTruncated  bool
}

func (s *session) Reset() {
	s.from = ""
	s.to = s.to[:0]
	s.mailCommand = ""
	s.rcptCommands = s.rcptCommands[:0]
	s.recipientCount = 0
	s.recipientTruncated = false
	s.envelopeTruncated = false
}

func (s *session) Logout() error { return nil }

func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	s.from, s.envelopeTruncated = boundedEnvelope(from)
	s.to = s.to[:0]
	s.mailCommand = ""
	s.rcptCommands = s.rcptCommands[:0]
	if s.conn != nil && strings.HasPrefix(strings.ToUpper(s.conn.CommandRaw()), "MAIL") {
		var shortened bool
		s.mailCommand, shortened = boundedEnvelope(s.conn.CommandRaw())
		s.envelopeTruncated = s.envelopeTruncated || shortened
	}
	s.recipientCount = 0
	s.recipientTruncated = false
	s.envelopeTruncated = s.envelopeTruncated || s.conn != nil && s.conn.CommandTruncated()
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.recipientCount++
	if len(s.to) < 256 {
		captured, shortened := boundedEnvelope(to)
		s.to = append(s.to, captured)
		s.envelopeTruncated = s.envelopeTruncated || shortened
		if s.conn != nil {
			command, shortened := boundedEnvelope(s.conn.CommandRaw())
			s.rcptCommands = append(s.rcptCommands, command)
			s.envelopeTruncated = s.envelopeTruncated || shortened
		}
	} else {
		s.recipientTruncated = true
	}
	s.envelopeTruncated = s.envelopeTruncated || s.conn != nil && s.conn.CommandTruncated()
	return nil
}

func boundedEnvelope(value string) (string, bool) {
	const limit = 4096
	const marker = "...[truncated]..."
	if len(value) <= limit {
		return value, false
	}
	first := (limit - len(marker)) / 2
	last := limit - len(marker) - first
	return value[:first] + marker + value[len(value)-last:], true
}

func (s *session) Data(r io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(r, 64*1024+1))
	readError := err
	truncated := len(raw) > 64*1024
	if truncated {
		raw = raw[:64*1024]
	}
	if readError == nil {
		_, readError = io.Copy(io.Discard, r)
	}
	headers := map[string][]string{}
	var headerError string
	if msg, err := mail.ReadMessage(bytes.NewReader(raw)); err == nil {
		for key, values := range msg.Header {
			headers[key] = values
		}
	} else {
		headerError = err.Error()
	}
	// A message can address several tenant zones. Keep each zone's envelope
	// recipients in its own event so every recipient can inspect the capture.
	type delivery struct {
		zone     string
		to       []string
		commands []string
	}
	deliveries := make([]delivery, 0, 1)
	positions := make(map[string]int)
	for recipientIndex, recipient := range s.to {
		zone := ""
		if at := strings.LastIndexByte(recipient, '@'); at >= 0 {
			zone = s.zoneFor(recipient[at+1:])
		}
		index, ok := positions[zone]
		if !ok {
			index = len(deliveries)
			positions[zone] = index
			deliveries = append(deliveries, delivery{zone: zone})
		}
		deliveries[index].to = append(deliveries[index].to, recipient)
		if recipientIndex < len(s.rcptCommands) {
			deliveries[index].commands = append(deliveries[index].commands, s.rcptCommands[recipientIndex])
		}
	}
	if len(deliveries) == 0 {
		deliveries = append(deliveries, delivery{})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ids := make([]int64, 0, len(deliveries))
	var selected *responses.SMTP
	for _, delivery := range deliveries {
		data := map[string]any{"from": s.from, "to": delivery.to, "mail_command": s.mailCommand, "rcpt_commands": delivery.commands, "recipient_count": s.recipientCount, "recipient_truncated": s.recipientTruncated, "raw": raw, "truncated": truncated, "envelope_truncated": s.envelopeTruncated, "headers": headers}
		if s.conn != nil {
			data["data_command"] = s.conn.CommandRaw()
		}
		if headerError != "" {
			data["header_error"] = headerError
		}
		if readError != nil {
			data["read_error"] = readError.Error()
		}
		result, err := s.store.Record(ctx, db.Event{Protocol: "smtp", Kind: "message", Host: delivery.zone, Zone: delivery.zone, Port: s.port, Remote: s.remote, Data: data})
		if err != nil {
			events.LogError(slog.Default(), "save SMTP event", err)
			continue
		}
		ids = append(ids, result.ID)
		if selected == nil && result.Response != nil {
			selected = result.Response.SMTP
		}
	}
	reply := "250 2.0.0 OK\r\n"
	if selected != nil {
		reply = dataReply(*selected)
	}
	for _, id := range ids {
		if err := s.store.SaveResponse(ctx, id, reply); err != nil {
			events.LogError(slog.Default(), "save SMTP response", err, "event_id", id)
		}
	}
	if selected != nil {
		code := selected.Code
		return &smtp.SMTPError{Code: code, EnhancedCode: smtp.EnhancedCode{code / 100, 0, 0}, Message: selected.Message}
	}
	return nil
}

func dataReply(response responses.SMTP) string {
	return dataReplyWithEnhanced(response, strconv.Itoa(response.Code/100)+".0.0")
}

func dataReplyWithEnhanced(response responses.SMTP, enhanced string) string {
	code := strconv.Itoa(response.Code)
	lines := strings.Split(response.Message, "\n")
	var reply strings.Builder
	for _, line := range lines[:len(lines)-1] {
		reply.WriteString(code)
		reply.WriteByte('-')
		reply.WriteString(line)
		reply.WriteString("\r\n")
	}
	reply.WriteString(code)
	reply.WriteByte(' ')
	reply.WriteString(enhanced)
	reply.WriteByte(' ')
	reply.WriteString(lines[len(lines)-1])
	reply.WriteString("\r\n")
	return reply.String()
}

func (s *session) AuthMechanisms() []string { return []string{sasl.Plain, sasl.Login} }

func (s *session) Auth(mechanism string) (sasl.Server, error) {
	switch mechanism {
	case sasl.Plain:
		return sasl.NewPlainServer(func(identity, username, password string) error {
			return s.saveAuth("PLAIN", identity, username, password)
		}), nil
	case sasl.Login:
		return &loginServer{save: func(username, password string) error {
			return s.saveAuth("LOGIN", "", username, password)
		}}, nil
	default:
		return nil, smtp.ErrAuthUnknownMechanism
	}
}

func (s *session) saveAuth(mechanism, identity, username, password string) error {
	zone := s.tlsZone
	if zone == "" && s.conn != nil {
		zone = s.zoneFor(s.conn.Hostname())
	}
	if at := strings.LastIndexByte(username, '@'); at >= 0 {
		// The TLS or EHLO hostname identifies the tenant receiving these credentials.
		// A username in another tenant's domain must not redirect its capture.
		// An apex SNI can still be narrowed to a child zone by the username.
		if usernameZone := s.zoneFor(username[at+1:]); usernameZone != "" &&
			(zone == "" || usernameZone == zone || strings.HasSuffix(usernameZone, "."+zone)) {
			zone = usernameZone
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := s.store.Record(ctx, db.Event{Protocol: "smtp", Kind: "auth", Host: zone, Zone: zone, Port: s.port, Remote: s.remote, Data: map[string]string{"mechanism": mechanism, "identity": identity, "username": username, "password": password}})
	if err != nil {
		events.LogError(slog.Default(), "save SMTP authentication", err)
		return nil
	}
	if err := s.store.SaveResponse(ctx, result.ID, "235 2.7.0 Authentication successful\r\n"); err != nil {
		events.LogError(slog.Default(), "save SMTP authentication response", err, "event_id", result.ID)
	}
	return nil
}

type loginServer struct {
	step     int
	username string
	save     func(string, string) error
}

func (s *loginServer) Next(response []byte) ([]byte, bool, error) {
	switch s.step {
	case 0:
		s.step = 1
		if response != nil {
			s.username = string(response)
			s.step = 2
			return []byte("Password:"), false, nil
		}
		return []byte("Username:"), false, nil
	case 1:
		s.username = string(response)
		s.step = 2
		return []byte("Password:"), false, nil
	case 2:
		s.step = 3
		return nil, true, s.save(s.username, string(response))
	default:
		return nil, false, errors.New("unexpected LOGIN response")
	}
}
