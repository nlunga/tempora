package smtpgate

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"
)

// ConnHandler serves one connection.
type ConnHandler interface {
	Serve(ctx context.Context, rw io.ReadWriter) error
}

// idleConn extends the read deadline before every read, closing
// connections Postfix leaves idle.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c idleConn) Read(p []byte) (int, error) {
	if err := c.SetDeadline(time.Now().Add(c.idle)); err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}

// Server is a small TCP server with a connection cap.
type Server struct {
	Name     string
	Addr     string
	Handler  ConnHandler
	MaxConns int
	Idle     time.Duration
	Logger   *slog.Logger
}

// ListenAndServe serves until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.Addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Serve accepts connections on ln until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.Logger.Info("listening", "listener", s.Name, "addr", ln.Addr().String())
	sem := make(chan struct{}, s.MaxConns)
	var wg sync.WaitGroup
	conns := sync.Map{}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
		conns.Range(func(k, _ any) bool { _ = k.(net.Conn).Close(); return true })
	}()
	defer wg.Wait()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		select {
		case sem <- struct{}{}:
		default:
			s.Logger.Warn("connection limit reached; refusing", "listener", s.Name)
			_ = c.Close()
			continue
		}
		wg.Add(1)
		conns.Store(c, struct{}{})
		go func() {
			defer func() {
				conns.Delete(c)
				_ = c.Close()
				<-sem
				wg.Done()
			}()
			if err := s.Handler.Serve(ctx, idleConn{Conn: c, idle: s.Idle}); err != nil && ctx.Err() == nil {
				var ne net.Error
				if !errors.As(err, &ne) || !ne.Timeout() {
					s.Logger.Warn("connection error", "listener", s.Name, "error", err)
				}
			}
		}()
	}
}
