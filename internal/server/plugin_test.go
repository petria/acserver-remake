package server

import (
	"bytes"
	"errors"
	"net"
	"testing"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func pluginTestServer() (*Server, *net.UDPAddr) {
	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = "127.0.0.1:9600"
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"RACE":     {Name: "Race", Laps: 5},
	}
	return New(cfg, nil), &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9600}
}

func TestPluginVersionAndSourceCheck(t *testing.T) {
	s, addr := pluginTestServer()
	responses, err := s.HandlePluginUDPPacket(addr, []byte{0x38})
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 || len(responses[0]) != 2 || responses[0][0] != 0x38 || responses[0][1] != PluginProtocolVersion {
		t.Fatalf("version response = %#v", responses)
	}
	wrong := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9601}
	if _, err := s.HandlePluginUDPPacket(wrong, []byte{0x38}); !errors.Is(err, ErrPluginSource) {
		t.Fatalf("source error = %v", err)
	}
}

func TestPluginIntervalAndSessionControls(t *testing.T) {
	s, addr := pluginTestServer()
	interval := []byte{0xC8, 0x2C, 0x01}
	if _, err := s.HandlePluginUDPPacket(addr, interval); err != nil {
		t.Fatal(err)
	}
	if s.RealtimeInterval() != 300 {
		t.Fatalf("interval = %d", s.RealtimeInterval())
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xCF}); err != nil {
		t.Fatal(err)
	}
	if s.CurrentSession().Name != "Race" {
		t.Fatalf("current session = %#v", s.CurrentSession())
	}
	if err := s.SetSessionIndex(0); err != nil {
		t.Fatal(err)
	}
	if s.CurrentSession().Name != "Practice" {
		t.Fatalf("selected session = %#v", s.CurrentSession())
	}
	if err := s.SetSessionIndex(99); err == nil {
		t.Fatal("expected out-of-range session error")
	}
}

func TestPluginBroadcastChatUsesServerSession(t *testing.T) {
	s, addr := pluginTestServer()
	car := &Car{SessionID: 0, GUID: "guid-a", Connected: true}
	s.cars[car.GUID] = car
	var sent [][]byte
	client := &TCPClient{Car: car, HandshakeDone: true, Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	writer := protocol.NewWriter()
	_ = writer.WriteByte(0xCB)
	if err := writer.WriteStringW("123 testing"); err != nil {
		t.Fatal(err)
	}
	responses, err := s.HandlePluginUDPPacket(addr, writer.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 0 {
		t.Fatalf("plugin responses = %#v", responses)
	}
	expected, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0xFF, Text: "123 testing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !bytes.Equal(sent[0], expected) {
		t.Fatalf("broadcast = %#v, expected %x", sent, expected)
	}
}

func TestPluginPrivateChatUsesServerSession(t *testing.T) {
	s, addr := pluginTestServer()
	car := &Car{SessionID: 0, GUID: "guid-a", Name: "Player", Model: "car_a", Connected: true}
	s.cars[car.GUID] = car
	var sent [][]byte
	client := &TCPClient{Car: car, Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	writer := protocol.NewWriter()
	_ = writer.WriteByte(0xCA)
	_ = writer.WriteByte(car.SessionID)
	if err := writer.WriteStringW("private testing"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HandlePluginUDPPacket(addr, writer.Bytes()); err != nil {
		t.Fatal(err)
	}
	expected, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0xFF, Text: "private testing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !bytes.Equal(sent[0], expected) {
		t.Fatalf("private chat = %#v, expected %x", sent, expected)
	}

	car.Conn = nil
	if _, err := s.HandlePluginUDPPacket(addr, writer.Bytes()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("disconnected private chat sent %d packets", len(sent))
	}
}
