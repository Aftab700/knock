package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
)

const (
	maxCapturedHead = 64 << 10
	maxHeadLine     = 64 << 10
	maxHeadFields   = 1024
)

type callbackContextKey struct{}

type callbackInput struct {
	requestLine []byte
	headers     []byte
	fields      http.Header
	truncated   bool
	malformed   bool
	secure      bool
	serverName  string
}

// PermissiveListener repairs HTTP/1 syntax only for the standard library's
// parser. The original bytes remain available to the callback and rules.
func PermissiveListener(listener net.Listener, secure bool, h2Server ...*http.Server) net.Listener {
	l := &permissiveListener{Listener: listener, secure: secure}
	if len(h2Server) != 0 {
		l.h2Server = h2Server[0]
	}
	if secure {
		l.ready = make(chan acceptedConn)
		l.closed = make(chan struct{})
		go l.acceptTLS()
	}
	return l
}

type permissiveListener struct {
	net.Listener
	secure    bool
	ready     chan acceptedConn
	closed    chan struct{}
	closeOnce sync.Once
	h2Server  *http.Server
	connMu    sync.Mutex
	conns     map[net.Conn]struct{}
	stopped   bool
	workers   sync.WaitGroup
}

type acceptedConn struct {
	conn net.Conn
	err  error
}

func (l *permissiveListener) Accept() (net.Conn, error) {
	if l.secure {
		select {
		case result := <-l.ready:
			return result.conn, result.err
		case <-l.closed:
			return nil, net.ErrClosed
		}
	}
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &permissiveConn{Conn: conn, input: callbackInput{secure: l.secure}}, nil
}

func (l *permissiveListener) Close() error {
	if l.secure {
		l.closeOnce.Do(func() {
			l.connMu.Lock()
			l.stopped = true
			close(l.closed)
			for conn := range l.conns {
				closeCallbackConn(conn)
			}
			l.connMu.Unlock()
		})
	}
	err := l.Listener.Close()
	if l.secure {
		l.workers.Wait()
	}
	return err
}

func closeCallbackConn(conn net.Conn) {
	// Interrupt TLS close-notify writes as well as reads. A peer with a
	// closed receive window must not stall shutdown for each connection.
	if err := conn.SetDeadline(time.Now()); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Debug("interrupt callback connection", "error", err)
	}
	if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Debug("close callback connection", "error", err)
	}
}

func (l *permissiveListener) deliver(result acceptedConn) {
	select {
	case l.ready <- result:
	case <-l.closed:
		if result.conn != nil {
			closeCallbackConn(result.conn)
		}
	}
}

func (l *permissiveListener) acceptTLS() {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			l.deliver(acceptedConn{err: err})
			return
		}
		l.connMu.Lock()
		if l.stopped {
			l.connMu.Unlock()
			closeCallbackConn(conn)
			return
		}
		if l.conns == nil {
			l.conns = make(map[net.Conn]struct{})
		}
		l.conns[conn] = struct{}{}
		l.workers.Add(1)
		l.connMu.Unlock()
		go func() {
			defer l.workers.Done()
			defer func() {
				l.connMu.Lock()
				delete(l.conns, conn)
				l.connMu.Unlock()
				if value := recover(); value != nil {
					slog.Error("panic handling callback TLS connection", "panic", value)
					closeCallbackConn(conn)
				}
			}()
			tlsConn, ok := conn.(*tls.Conn)
			if !ok {
				l.deliver(acceptedConn{conn: &permissiveConn{Conn: conn, input: callbackInput{secure: true}}})
				return
			}
			if err := tlsConn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				slog.Debug("set callback TLS handshake deadline", "error", err)
				closeCallbackConn(tlsConn)
				return
			}
			if err := tlsConn.Handshake(); err != nil {
				slog.Debug("callback TLS handshake", "error", err)
				closeCallbackConn(tlsConn)
				return
			}
			if err := tlsConn.SetDeadline(time.Time{}); err != nil {
				slog.Debug("clear callback TLS handshake deadline", "error", err)
				closeCallbackConn(tlsConn)
				return
			}
			if tlsConn.ConnectionState().NegotiatedProtocol == "h2" {
				if l.h2Server != nil {
					defer func() {
						if closeErr := tlsConn.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
							slog.Debug("close HTTP/2 callback connection", "error", closeErr)
						}
					}()
					base := &http.Server{
						Handler:           l.h2Server.Handler,
						ReadTimeout:       l.h2Server.ReadTimeout,
						ReadHeaderTimeout: l.h2Server.ReadHeaderTimeout,
						WriteTimeout:      l.h2Server.WriteTimeout,
						IdleTimeout:       l.h2Server.IdleTimeout,
						MaxHeaderBytes:    l.h2Server.MaxHeaderBytes,
						ErrorLog:          l.h2Server.ErrorLog,
					}
					(&http2.Server{MaxConcurrentStreams: 128, IdleTimeout: base.IdleTimeout, ReadIdleTimeout: 30 * time.Second, PingTimeout: 10 * time.Second}).ServeConn(newPermissiveH2Conn(tlsConn), &http2.ServeConnOpts{Context: context.WithValue(context.Background(), h2CaptureContextKey{}, true), BaseConfig: base, Handler: base.Handler})
					return
				}
				l.deliver(acceptedConn{conn: tlsConn})
				return
			}
			l.deliver(acceptedConn{conn: &permissiveConn{Conn: tlsConn, input: callbackInput{secure: true}}})
		}()
	}
}

// CallbackConnContext makes the raw request visible to CallbackHandler.
func CallbackConnContext(ctx context.Context, conn net.Conn) context.Context {
	if c, ok := conn.(*permissiveConn); ok {
		return context.WithValue(ctx, callbackContextKey{}, &c.input)
	}
	return ctx
}

// CallbackConnState resets the HTTP/1 decoder after a completed request.
func CallbackConnState(conn net.Conn, state http.ConnState) {
	if state == http.StateIdle {
		if c, ok := conn.(*permissiveConn); ok {
			c.started = false
			c.pending = nil
			c.bodyRemaining = 0
			c.input = callbackInput{secure: c.input.secure}
		}
	}
}

type permissiveConn struct {
	net.Conn
	reader        *bufio.Reader
	pending       []byte
	started       bool
	bodyRemaining int64
	input         callbackInput
}

func (c *permissiveConn) Read(p []byte) (int, error) {
	if !c.started {
		c.started = true
		if err := c.prepare(); err != nil {
			return 0, err
		}
	}
	if len(c.pending) != 0 {
		n := copy(p, c.pending)
		c.pending = c.pending[n:]
		return n, nil
	}
	if c.bodyRemaining > 0 && int64(len(p)) > c.bodyRemaining {
		p = p[:int(c.bodyRemaining)]
	}
	n, err := c.reader.Read(p)
	if c.bodyRemaining > 0 {
		c.bodyRemaining -= int64(n)
	}
	return n, err
}

func (c *permissiveConn) prepare() error {
	if c.reader == nil {
		c.reader = bufio.NewReader(c.Conn)
	}
	if tlsConn, ok := c.Conn.(*tls.Conn); ok {
		// The handshake is performed by the first read after net/http applies
		// its read deadline. This also gives us the SNI for an invalid Host.
		if err := tlsConn.Handshake(); err != nil {
			return err
		}
		c.input.serverName = tlsConn.ConnectionState().ServerName
	}
	// Go's HTTP server recognizes the cleartext HTTP/2 connection preface when
	// UnencryptedHTTP2 is enabled. Leave it untouched so net/http can hand the
	// connection to its HTTP/2 implementation instead of treating the preface
	// as an HTTP/1 request line.
	if preface, err := c.reader.Peek(len(http2.ClientPreface)); err == nil && bytes.Equal(preface, []byte(http2.ClientPreface)) {
		return nil
	}
	line, cut, err := readHeadLine(c.reader)
	if err != nil && len(line) == 0 {
		return err
	}
	c.input.requestLine = append([]byte(nil), line...)
	c.input.truncated = cut
	requestLine := string(bytes.TrimRight(line, "\r\n"))
	method, target, proto, valid := parseRequestLine(requestLine)
	if !valid || cut {
		c.input.malformed = true
	}
	var sanitized bytes.Buffer
	fmt.Fprintf(&sanitized, "%s %s %s\r\n", method, target, proto)
	type headerField struct{ name, value string }
	fields := make([]headerField, 0, 16)
	fieldBytes := sanitized.Len()
	contentLengths := 0
	chunked := false
	hostFound := false
	for index := 0; ; index++ {
		line, cut, err = readHeadLine(c.reader)
		if len(line) == 0 && err != nil {
			c.input.malformed = true
			break
		}
		appendCapped(&c.input.headers, line, &c.input.truncated)
		if cut {
			c.input.truncated = true
			c.input.malformed = true
		}
		trimmed := bytes.TrimRight(line, "\r\n")
		if len(trimmed) == 0 {
			break
		}
		if cut || index >= maxHeadFields || len(c.input.headers) >= maxCapturedHead {
			c.input.truncated = true
			c.input.malformed = true
			if err != nil {
				break
			}
			continue
		}
		colon := bytes.IndexByte(trimmed, ':')
		if colon < 0 {
			c.input.malformed = true
			continue
		}
		name := string(trimmed[:colon])
		value := strings.TrimSpace(string(trimmed[colon+1:]))
		if c.input.fields == nil {
			c.input.fields = make(http.Header)
		}
		c.input.fields[name] = append(c.input.fields[name], value)
		if !validToken(name) {
			c.input.malformed = true
			name = fmt.Sprintf("X-Knock-Invalid-Header-%d", index)
		}
		if !validHeaderValue(value) {
			c.input.malformed = true
			value = cleanHeaderValue(value)
		}
		if strings.EqualFold(name, "Host") {
			if hostFound || !validHost(value) {
				c.input.malformed = true
				continue
			}
			hostFound = true
		}
		if strings.EqualFold(name, "Content-Length") && !validContentLength(value) {
			c.input.malformed = true
			continue
		}
		if strings.EqualFold(name, "Transfer-Encoding") {
			if chunked || !strings.EqualFold(value, "chunked") {
				c.input.malformed = true
				continue
			}
		}
		if strings.EqualFold(name, "Expect") && !strings.EqualFold(value, "100-continue") {
			c.input.malformed = true
			continue
		}
		if strings.EqualFold(name, "Trailer") && !validTrailerList(value) {
			c.input.malformed = true
			continue
		}
		if fieldBytes+len(name)+len(value)+4 > maxCapturedHead {
			c.input.truncated = true
			c.input.malformed = true
			continue
		}
		if strings.EqualFold(name, "Content-Length") {
			contentLengths++
		}
		if strings.EqualFold(name, "Transfer-Encoding") {
			chunked = true
		}
		fields = append(fields, headerField{name, value})
		fieldBytes += len(name) + len(value) + 4
		if err != nil {
			c.input.malformed = true
			break
		}
	}
	if contentLengths > 1 || contentLengths > 0 && chunked {
		c.input.malformed = true
	}
	for _, field := range fields {
		if strings.EqualFold(field.name, "Content-Length") && (contentLengths > 1 || chunked) {
			continue
		}
		if strings.EqualFold(field.name, "Content-Length") {
			c.bodyRemaining, _ = strconv.ParseInt(field.value, 10, 64)
		}
		fmt.Fprintf(&sanitized, "%s: %s\r\n", field.name, field.value)
	}
	if !hostFound {
		host := c.input.serverName
		if !validHost(host) {
			host = "localhost"
		}
		fmt.Fprintf(&sanitized, "Host: %s\r\n", host)
		c.input.malformed = true
	}
	if chunked {
		sanitized.WriteString("Connection: close\r\n")
	}
	sanitized.WriteString("\r\n")
	c.pending = sanitized.Bytes()
	return nil
}

func readHeadLine(reader *bufio.Reader) ([]byte, bool, error) {
	var line []byte
	truncated := false
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > maxHeadLine {
			part = part[:max(0, maxHeadLine-len(line))]
			truncated = true
		}
		line = append(line, part...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, truncated, err
	}
}

func appendCapped(dst *[]byte, src []byte, truncated *bool) {
	space := maxCapturedHead - len(*dst)
	if len(src) > space {
		*truncated = true
		src = src[:space]
	}
	*dst = append(*dst, src...)
}

func parseRequestLine(line string) (method, target, proto string, valid bool) {
	parts := strings.Split(line, " ")
	if len(parts) == 3 && validToken(parts[0]) && parts[1] != "" && (parts[2] == "HTTP/1.0" || parts[2] == "HTTP/1.1") {
		if _, err := url.ParseRequestURI(parts[1]); err == nil {
			return parts[0], parts[1], parts[2], true
		}
	}
	return http.MethodGet, "/", "HTTP/1.1", false
}

func validToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' {
			continue
		}
		if !strings.ContainsRune("!#$%&'*+-.^_`|~", rune(b)) {
			return false
		}
	}
	return true
}

func validHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] < ' ' && value[i] != '\t' || value[i] == 0x7f {
			return false
		}
	}
	return true
}

func cleanHeaderValue(value string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' || r == 0x7f {
			return ' '
		}
		return r
	}, value)
}

func validHost(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		b := value[i]
		if b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' {
			continue
		}
		if !strings.ContainsRune("-._:[]", rune(b)) {
			return false
		}
	}
	return true
}

func validContentLength(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	_, err := strconv.ParseInt(value, 10, 64)
	return err == nil
}

func validTrailerList(value string) bool {
	if value == "" {
		return false
	}
	for field := range strings.SplitSeq(value, ",") {
		field = strings.TrimSpace(field)
		if !validToken(field) || strings.EqualFold(field, "Host") || strings.EqualFold(field, "Content-Length") || strings.EqualFold(field, "Transfer-Encoding") || strings.EqualFold(field, "Trailer") {
			return false
		}
	}
	return true
}

var _ io.Reader = (*permissiveConn)(nil)
