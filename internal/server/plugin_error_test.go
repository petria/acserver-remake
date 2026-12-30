package server

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func udpTestPair(t *testing.T) (*net.UDPConn, *net.UDPConn) {
	t.Helper()
	serverConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	clientConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		_ = serverConn.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = serverConn.Close()
		_ = clientConn.Close()
	})
	return serverConn, clientConn
}

func TestPluginErrorResponseUsesValidatedSource(t *testing.T) {
	serverConn, clientConn := udpTestPair(t)
	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = clientConn.LocalAddr().String()
	s := New(cfg, nil)
	s.sendPluginErrorResponse(serverConn, clientConn.LocalAddr().(*net.UDPAddr), errors.New("bad request"))
	if err := clientConn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, protocol.MaxPacketSize)
	n, _, err := clientConn.ReadFromUDP(buffer)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := protocol.NewPacket(buffer[:n])
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != protocol.MsgProtocolError {
		t.Fatalf("error packet ID = %x", packet.ID)
	}
	message, err := protocol.ReadProtocolError(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
	if message != "bad request" {
		t.Fatalf("error message = %q", message)
	}
}

func TestPluginErrorResponseIgnoresUnauthorizedSource(t *testing.T) {
	serverConn, clientConn := udpTestPair(t)
	_, unauthorizedConn := udpTestPair(t)
	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = clientConn.LocalAddr().String()
	s := New(cfg, nil)
	s.sendPluginErrorResponse(serverConn, unauthorizedConn.LocalAddr().(*net.UDPAddr), errors.New("bad request"))
	if err := unauthorizedConn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, protocol.MaxPacketSize)
	if _, _, err := unauthorizedConn.ReadFromUDP(buffer); err == nil {
		t.Fatal("unauthorized plugin source received an error response")
	} else if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
		t.Fatalf("unauthorized source read error = %v", err)
	}
}

func readPluginPacketUntil(t *testing.T, conn *net.UDPConn, id byte) []byte {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	buffer := make([]byte, protocol.MaxPacketSize)
	for time.Now().Before(deadline) {
		if err := conn.SetReadDeadline(time.Now().Add(time.Until(deadline))); err != nil {
			t.Fatal(err)
		}
		n, _, err := conn.ReadFromUDP(buffer)
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 && buffer[0] == id {
			return append([]byte(nil), buffer[:n]...)
		}
	}
	t.Fatalf("packet 0x%02X was not received", id)
	return nil
}

func TestServePluginUDPSendsProtocolErrorForInvalidRequest(t *testing.T) {
	serverConn, clientConn := udpTestPair(t)
	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = clientConn.LocalAddr().String()
	s := New(cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- s.ServePluginUDP(ctx, serverConn)
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("ServePluginUDP returned %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("ServePluginUDP did not stop")
		}
	}()

	serverAddress := serverConn.LocalAddr().(*net.UDPAddr)
	if _, err := clientConn.WriteToUDP([]byte{0x38}, serverAddress); err != nil {
		t.Fatal(err)
	}
	_ = readPluginPacketUntil(t, clientConn, 0x38)
	if _, err := clientConn.WriteToUDP([]byte{0xCC, 99, 0}, serverAddress); err != nil {
		t.Fatal(err)
	}
	data := readPluginPacketUntil(t, clientConn, protocol.MsgProtocolError)
	packet, err := protocol.NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	message, err := protocol.ReadProtocolError(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
	if message == "" {
		t.Fatal("empty plugin error message")
	}
}
