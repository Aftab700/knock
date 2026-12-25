// Package netlimit bounds accepted TCP connections before TLS handshakes or
// protocol goroutines allocate resources. A limit can be shared across ports.
package netlimit

import (
	"errors"
	"log/slog"
	"net"
	"sync"
)

func (l *Limit) Listener(base net.Listener) net.Listener {
	return &listener{Listener: base, limit: l}
}

type listener struct {
	net.Listener
	limit *Limit
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.limit.Acquire() {
			return &connection{Conn: conn, limit: l.limit}, nil
		}
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			slog.Debug("close excess connection", "error", err)
		}
	}
}

type connection struct {
	net.Conn
	limit *Limit
	once  sync.Once
	err   error
}

func (c *connection) Close() error {
	c.once.Do(func() {
		c.err = c.Conn.Close()
		c.limit.Release()
	})
	return c.err
}
