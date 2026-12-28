package server

import (
	"errors"
	"net"
	"testing"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestAdminLoginAndCommandErrors(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.AdminPassword = "secret"
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"RACE":     {Name: "Race", Laps: 2},
	}
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a"}})
	var sent [][]byte
	client := &TCPClient{Car: s.cars["guid-a"], Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	chat := func(text string) []byte {
		packet, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return packet
	}
	for _, text := range []string{"/admin", "/admin wrong", "/admin secret extra"} {
		if err := s.HandleTCPMessage(client, chat(text)); err != nil {
			t.Fatal(err)
		}
	}
	if client.Admin {
		t.Fatal("invalid admin login succeeded")
	}
	if err := s.HandleTCPMessage(client, chat("/admin secret")); err != nil || !client.Admin {
		t.Fatalf("valid admin login = %t, %v", client.Admin, err)
	}
	if response, implemented := s.executeAdminCommand("/next_session"); !implemented || response != nextSessionResponse {
		t.Fatalf("next session response = %q, %t", response, implemented)
	}
	if response, implemented := s.executeAdminCommand("/unknown"); implemented || response != "Command:/unknown not recognized" {
		t.Fatalf("unknown command response = %q, %t", response, implemented)
	}
	if err := s.onPluginAdminCommand("/unknown"); !errors.Is(err, ErrPartialMessage) {
		t.Fatalf("unknown plugin command error = %v", err)
	}
	if err := s.onPluginAdminCommand("/next_session"); err != nil {
		t.Fatal(err)
	}

	disabled := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	if err := disabled.HandleTCPMessage(client, chat("/admin secret")); err != nil {
		t.Fatal(err)
	}
	if len(sent) == 0 {
		t.Fatal("disabled admin login did not respond")
	}
	client.Admin = false
	if err := s.HandleTCPMessage(client, chat("/restart_session")); err != nil {
		t.Fatal(err)
	}
	if err := s.sendServerChat(&TCPClient{Send: func([]byte) error { return errors.New("send failed") }}, "test"); err == nil {
		t.Fatal("expected server chat send error")
	}
}

func TestPluginCommandValidation(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9600}
	unconfigured := New(config.DefaultConfig(), nil)
	if _, err := unconfigured.HandlePluginUDPPacket(addr, []byte{0x38}); !errors.Is(err, ErrPluginNotConfigured) {
		t.Fatalf("unconfigured plugin error = %v", err)
	}
	invalidCfg := config.DefaultConfig()
	invalidCfg.UDPPluginAddress = "invalid"
	invalid := New(invalidCfg, nil)
	if _, err := invalid.HandlePluginUDPPacket(addr, []byte{0x38}); err == nil {
		t.Fatal("expected invalid plugin address error")
	}

	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = addr.String()
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"RACE":     {Name: "Race", Laps: 2},
	}
	s := New(cfg, nil)
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xC8, 1}); err == nil {
		t.Fatal("expected truncated interval error")
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xC8, 1, 0, 0}); err == nil {
		t.Fatal("expected trailing interval error")
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xC8, 1, 0}); err != nil || s.RealtimeInterval() != 1 {
		t.Fatalf("interval = %d, %v", s.RealtimeInterval(), err)
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xCC}); err == nil {
		t.Fatal("expected truncated session index error")
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xCC, 0, 0, 0}); err == nil {
		t.Fatal("expected trailing session index error")
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xCC, 99, 0}); err == nil {
		t.Fatal("expected out-of-range session index error")
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xCC, 255, 255}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xCF, 0}); err == nil {
		t.Fatal("expected trailing next-session error")
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xCF}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xD0, 0}); err == nil {
		t.Fatal("expected trailing restart error")
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xD0}); err != nil {
		t.Fatal(err)
	}

	for _, id := range []byte{0xC9, 0xCA, 0xCD, 0xCE} {
		if _, err := s.HandlePluginUDPPacket(addr, []byte{id}); err == nil {
			t.Fatalf("plugin message %x accepted a truncated packet", id)
		}
	}
	if _, err := s.HandlePluginUDPPacket(addr, []byte{0xFF}); !errors.Is(err, ErrUnknownMessage) {
		t.Fatalf("unknown plugin error = %v", err)
	}

	for _, test := range []struct {
		id   byte
		text string
	}{
		{id: 0xCB, text: "hello"},
		{id: 0xD1, text: "/next_session"},
	} {
		writer := protocol.NewWriter()
		_ = writer.WriteByte(test.id)
		if err := writer.WriteStringW(test.text); err != nil {
			t.Fatal(err)
		}
		if _, err := s.HandlePluginUDPPacket(addr, writer.Bytes()); err != nil {
			t.Fatal(err)
		}
		truncated := writer.Bytes()[:len(writer.Bytes())-1]
		if _, err := s.HandlePluginUDPPacket(addr, truncated); err == nil {
			t.Fatalf("expected truncated plugin text error for %x", test.id)
		}
		trailing := append(append([]byte(nil), writer.Bytes()...), 0)
		if _, err := s.HandlePluginUDPPacket(addr, trailing); err == nil {
			t.Fatalf("expected trailing plugin text error for %x", test.id)
		}
	}
	writer := protocol.NewWriter()
	_ = writer.WriteByte(0xD1)
	_ = writer.WriteStringW("/unknown")
	responses, err := s.HandlePluginUDPPacket(addr, writer.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 {
		t.Fatalf("unknown plugin responses = %d, want 1", len(responses))
	}
	r := pluginPacketReader(t, responses[0], 0x3C)
	message, err := r.ReadStringW()
	if err != nil {
		t.Fatal(err)
	}
	want := "ADMIN COMMAND ERROR:Command:/unknown not recognized on call [/unknown]"
	if message != want {
		t.Fatalf("unknown plugin message = %q, want %q", message, want)
	}
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}

	empty := New(config.DefaultConfig(), nil)
	empty.sessions = nil
	empty.NextSession()
}
