package server

import (
	"testing"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestAdminRestartSessionBroadcastsSessionAndWeather(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.AdminPassword = "test-admin"
	cfg.MaxClients = 3
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
	}
	s := New(cfg, []config.Entry{
		{Index: 0, GUID: "guid-a", Model: "car_a", DriverName: "Player"},
		{Index: 1, Model: "car_empty", DriverName: "Empty slot"},
		{Index: 2, GUID: "guid-b", Model: "car_b", DriverName: "Other"},
	})
	var sent [][]byte
	client := &TCPClient{Car: s.cars["guid-a"], Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)

	sendChat := func(text string) {
		t.Helper()
		packet, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.HandleTCPMessage(client, packet); err != nil {
			t.Fatal(err)
		}
	}

	sendChat("/restart_session")
	if len(sent) != 1 || sent[0][0] != protocol.MsgChat {
		t.Fatalf("unauthorized response = %#v", sent)
	}
	packet, _ := protocol.NewPacket(sent[0])
	if _, err := packet.Reader.ReadByte(); err != nil {
		t.Fatal(err)
	}
	text, err := packet.Reader.ReadStringW()
	if err != nil {
		t.Fatal(err)
	}
	if text != notAdminResponse {
		t.Fatalf("unauthorized text = %q", text)
	}

	sendChat("/admin test-admin")
	if !client.Admin {
		t.Fatal("admin login did not authorize the connection")
	}
	sendChat("/restart_session")
	if len(sent) != 5 {
		t.Fatalf("packet count = %d, want 5", len(sent))
	}
	if sent[1][0] != protocol.MsgChat || sent[2][0] != protocol.MsgNewSession || sent[3][0] != protocol.MsgWeather || sent[4][0] != protocol.MsgChat {
		t.Fatalf("packet IDs = %x %x %x %x %x", sent[0][0], sent[1][0], sent[2][0], sent[3][0], sent[4][0])
	}

	packet, _ = protocol.NewPacket(sent[2])
	session, err := protocol.ReadSessionInfo(packet.Reader, false, 3)
	if err != nil {
		t.Fatal(err)
	}
	if session.Name != "Practice" || session.Index != 0 || session.Type != 1 || len(session.Grid) != 3 || session.Grid[0] != 0 || session.Grid[1] != 1 || session.Grid[2] != 2 {
		t.Fatalf("session = %#v", session)
	}
	packet, _ = protocol.NewPacket(sent[4])
	if _, err := packet.Reader.ReadByte(); err != nil {
		t.Fatal(err)
	}
	text, err = packet.Reader.ReadStringW()
	if err != nil {
		t.Fatal(err)
	}
	if text != restartSessionResponse {
		t.Fatalf("restart response = %q", text)
	}
}

func TestPluginAdminRestartUsesSessionBroadcastWithoutChatResponse(t *testing.T) {
	s, addr := pluginTestServer()
	car := &Car{SessionID: 0, GUID: "guid-a"}
	s.cars[car.GUID] = car
	var sent [][]byte
	client := &TCPClient{Car: car, Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	writer := protocol.NewWriter()
	_ = writer.WriteByte(0xD1)
	if err := writer.WriteStringW("/restart_session"); err != nil {
		t.Fatal(err)
	}
	responses, err := s.HandlePluginUDPPacket(addr, writer.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 0 {
		t.Fatalf("plugin responses = %#v", responses)
	}
	if len(sent) != 2 || sent[0][0] != protocol.MsgNewSession || sent[1][0] != protocol.MsgWeather {
		t.Fatalf("sent packet IDs = %#v", sent)
	}
}
