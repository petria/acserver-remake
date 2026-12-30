package server

import (
	"context"
	"net"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestTCPListenerFraming(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- s.ServeTCP(ctx, listener) }()
	conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer conn.Close()
	req := &protocol.ConnectionRequest{ClientVersion: 1, GUID: "guid-a"}
	payload, err := protocol.MarshalConnectionRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := protocol.MarshalTCPFrame(payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(frame); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	response, err := protocol.ReadTCPFrame(conn)
	if err != nil {
		t.Fatal(err)
	}
	if len(response) == 0 || response[0] != protocol.MsgVersionMismatch {
		t.Fatalf("response = %x", response)
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("TCP listener did not stop")
	}
}

func TestUDPListenerCarUpdatePing(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	car := s.CarByGUID("guid-a")
	s.RegisterClient(&TCPClient{Car: car, HandshakeDone: true})
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- s.ServeUDP(ctx, conn) }()
	client, err := net.DialUDP("udp", nil, conn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer client.Close()
	update, err := protocol.MarshalCarUpdate(&protocol.CarUpdate{PakSequenceID: 1, EngineRPM: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(update); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	buffer := make([]byte, protocol.MaxPacketSize)
	n, err := client.Read(buffer)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := protocol.NewPacket(buffer[:n])
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != protocol.MsgPing {
		t.Fatalf("response ID = %x", packet.ID)
	}
	if _, err := protocol.ReadPingMessage(packet.Reader); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("UDP listener did not stop")
	}
}
