package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"acserver/internal/protocol"
)

// ServeTCP accepts framed ACP connections until the context is cancelled.
func (s *Server) ServeTCP(ctx context.Context, listener net.Listener) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = listener.Close()
		case <-done:
		}
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.serveTCPConn(conn)
	}
}

func (s *Server) serveTCPConn(conn net.Conn) {
	client := &TCPClient{RemoteAddr: conn.RemoteAddr().String()}
	client.Send = func(payload []byte) error {
		frame, err := protocol.MarshalTCPFrame(payload)
		if err != nil {
			return err
		}
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return writeFull(conn, frame)
	}
	client.Close = func() error { return conn.Close() }
	s.RegisterClient(client)
	defer func() {
		s.UnregisterClient(client)
		_ = conn.Close()
	}()
	for {
		payload, err := protocol.ReadTCPFrame(conn)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.logError("tcp read", err)
			}
			return
		}
		if err := s.HandleTCPMessage(client, payload); err != nil {
			if errors.Is(err, ErrConnectionRejected) || errors.Is(err, ErrAuthenticationDenied) {
				return
			}
			operation := "tcp message"
			if len(payload) > 0 {
				operation = fmt.Sprintf("tcp message from %s id 0x%02X len %d", conn.RemoteAddr(), payload[0], len(payload))
			}
			s.logError(operation, err)
		}
	}
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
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

func (s *Server) logError(operation string, err error) {
	s.mu.RLock()
	logger := s.logger
	s.mu.RUnlock()
	if logger != nil {
		logger.Printf("%s: %v", operation, err)
	}
}
