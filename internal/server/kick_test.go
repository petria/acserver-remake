package server

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestPluginKickIDCommandBroadcastsWithoutClosingClient(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 19601}
	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = addr.String()
	cfg.BlacklistMode = 1
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a", DriverName: "Player"}})
	car := s.cars["guid-a"]
	car.Connected = true
	closed := false
	var sent [][]byte
	client := &TCPClient{Car: car, HandshakeDone: true, Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}, Close: func() error {
		closed = true
		return nil
	}}
	s.RegisterClient(client)
	var notifications [][]byte
	s.SetPluginSender(func(_ *net.UDPAddr, packet []byte) error {
		notifications = append(notifications, append([]byte(nil), packet...))
		return nil
	})

	writer := protocol.NewWriter()
	_ = writer.WriteByte(0xD1)
	if err := writer.WriteStringW("/kick_id 0"); err != nil {
		t.Fatal(err)
	}
	responses, err := s.HandlePluginUDPPacket(addr, writer.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 0 {
		t.Fatalf("plugin responses = %#v", responses)
	}
	if closed {
		t.Fatal("kick command closed the player TCP connection directly")
	}
	if !car.Connected {
		t.Fatal("kick command changed the connection state directly")
	}
	if len(sent) != 2 {
		t.Fatalf("kick broadcasts = %d, want 2", len(sent))
	}
	if text := readLoopbackChat(t, sent[0]); text != "Player kicked from the server" {
		t.Fatalf("kick chat = %q", text)
	}
	if !bytes.Equal(sent[1], []byte{protocol.MsgKick, 0, 1}) {
		t.Fatalf("kick packet = %x", sent[1])
	}
	if len(notifications) != 0 {
		t.Fatalf("plugin connection notifications = %#v", notifications)
	}
}

func TestPluginKickIDCommandValidation(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	for _, text := range []string{
		"/kick_id",
		"/kick_id nope",
		"/kick_id 256",
		"/kick_id 0 extra",
	} {
		if err := s.onPluginAdminCommand(text); err == nil {
			t.Errorf("invalid command %q was accepted", text)
		}
	}
	if err := s.onPluginAdminCommand("/kick_id 0"); !errors.Is(err, ErrCarNotFound) {
		t.Fatalf("missing player error = %v", err)
	}
}

func TestPluginKickIDCommandLeavesLoopbackTCPOpen(t *testing.T) {
	pluginAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 19601}
	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = pluginAddr.String()
	cfg.BlacklistMode = 1
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a", DriverName: "Player"}})
	network := startLoopbackTestServer(t, s)
	client := newLoopbackACPClient(t, network.tcpAddr)
	request, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	client.sendTCP(request)
	if response := client.readTCP(); len(response) == 0 {
		t.Fatal("empty connection response")
	}
	s.findCarBySessionID(0).Conn.HandshakeDone = true

	writer := protocol.NewWriter()
	_ = writer.WriteByte(0xD1)
	if err := writer.WriteStringW("/kick_id 0"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HandlePluginUDPPacket(pluginAddr, writer.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := client.tcp.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	chatPacket, err := protocol.ReadTCPFrame(client.tcp)
	if err != nil {
		t.Fatal(err)
	}
	if text := readLoopbackChat(t, chatPacket); text != "Player kicked from the server" {
		t.Fatalf("kick chat = %q", text)
	}
	kickPacket, err := protocol.ReadTCPFrame(client.tcp)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kickPacket, []byte{protocol.MsgKick, 0, 1}) {
		t.Fatalf("kick packet = %x", kickPacket)
	}
	if err := client.tcp.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 1)
	if _, err := client.tcp.Read(buffer); err == nil {
		t.Fatal("player TCP connection closed after kick")
	} else if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
		t.Fatalf("player TCP read error = %v, want timeout", err)
	}
}
