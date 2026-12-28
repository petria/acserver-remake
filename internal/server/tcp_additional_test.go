package server

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"acserver/internal/config"
)

type shortTestWriter struct {
	max    int
	calls  int
	failAt int
}

func (w *shortTestWriter) Write(data []byte) (int, error) {
	w.calls++
	if w.failAt > 0 && w.calls == w.failAt {
		return 0, errors.New("write failed")
	}
	if w.max == 0 {
		return 0, nil
	}
	if len(data) > w.max {
		data = data[:w.max]
	}
	return len(data), nil
}

func TestWriteFull(t *testing.T) {
	writer := &shortTestWriter{max: 2}
	if err := writeFull(writer, []byte{1, 2, 3, 4, 5}); err != nil || writer.calls != 3 {
		t.Fatalf("short write = %v, calls = %d", err, writer.calls)
	}
	if err := writeFull(&shortTestWriter{}, []byte{1}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("zero write error = %v", err)
	}
	if err := writeFull(&shortTestWriter{max: 1, failAt: 2}, []byte{1, 2}); err == nil {
		t.Fatal("expected writer error")
	}
}

func TestServeTCPConnReadError(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	s := New(config.DefaultConfig(), nil)
	done := make(chan struct{})
	go func() {
		s.serveTCPConn(serverConn)
		close(done)
	}()
	if _, err := clientConn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	_ = clientConn.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("TCP connection handler did not stop")
	}
}

func TestBroadcastUDP(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	s.cars["a"] = &Car{UDPAddr: "127.0.0.1:10001"}
	s.cars["b"] = &Car{UDPAddr: "127.0.0.1:10002"}
	s.cars["bad"] = &Car{UDPAddr: "invalid"}
	var addresses []string
	s.SetUDPSender(func(addr *net.UDPAddr, packet []byte) error {
		addresses = append(addresses, addr.String())
		return nil
	})
	s.broadcastUDP([]byte{1}, "127.0.0.1:10001")
	if len(addresses) != 1 || addresses[0] != "127.0.0.1:10002" {
		t.Fatalf("UDP broadcast addresses = %v", addresses)
	}
	s.SetUDPSender(nil)
	s.broadcastUDP([]byte{1}, "")
}
