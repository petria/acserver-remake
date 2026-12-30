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

func mustConnectionRequest(t *testing.T, request *protocol.ConnectionRequest) []byte {
	t.Helper()
	payload, err := protocol.MarshalConnectionRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestConnectionRejectionPacketsAndErrors(t *testing.T) {
	t.Run("blacklist", func(t *testing.T) {
		s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
		s.blacklist["guid-a"] = struct{}{}
		var sent [][]byte
		client := &TCPClient{Send: func(packet []byte) error {
			sent = append(sent, append([]byte(nil), packet...))
			return nil
		}}
		request := mustConnectionRequest(t, &protocol.ConnectionRequest{ClientVersion: protocol.ProtocolVersion, GUID: "guid-a"})
		err := s.HandleTCPMessage(client, request)
		if !errors.Is(err, ErrCarNotFound) || !errors.Is(err, ErrConnectionRejected) {
			t.Fatalf("blacklist error = %v", err)
		}
		if len(sent) != 1 || !bytes.Equal(sent[0], []byte{protocol.MsgConnectionBlacklisted}) {
			t.Fatalf("blacklist response = %x", sent)
		}
	})

	t.Run("password", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.PickupModeEnabled = true
		cfg.MaxClients = 2
		cfg.Password = "secret"
		cfg.AdminPassword = "admin"
		s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}, {Index: 1, Model: "car_a"}})
		var sent [][]byte
		client := &TCPClient{Send: func(packet []byte) error {
			sent = append(sent, append([]byte(nil), packet...))
			return nil
		}}
		request := mustConnectionRequest(t, &protocol.ConnectionRequest{
			ClientVersion: protocol.ProtocolVersion, GUID: "guid-new", Name: "Player",
			RequestedCar: "car_a", Password: "wrong", Pickup: true,
		})
		err := s.HandleTCPMessage(client, request)
		if !errors.Is(err, ErrAuthenticationDenied) || !errors.Is(err, ErrConnectionRejected) {
			t.Fatalf("password error = %v", err)
		}
		if len(sent) != 1 || !bytes.Equal(sent[0], []byte{protocol.MsgConnectionPasswordRejected}) {
			t.Fatalf("password response = %x", sent)
		}
		if client.Car != nil {
			t.Fatal("rejected password received a car")
		}
	})

	t.Run("full", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.PickupModeEnabled = true
		cfg.MaxClients = 1
		s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}})
		first := &TCPClient{Send: func([]byte) error { return nil }}
		firstRequest := mustConnectionRequest(t, &protocol.ConnectionRequest{
			ClientVersion: protocol.ProtocolVersion, GUID: "guid-one", Name: "One",
			RequestedCar: "car_a", Pickup: true,
		})
		if err := s.HandleTCPMessage(first, firstRequest); err != nil {
			t.Fatal(err)
		}
		var sent [][]byte
		second := &TCPClient{Send: func(packet []byte) error {
			sent = append(sent, append([]byte(nil), packet...))
			return nil
		}}
		secondRequest := mustConnectionRequest(t, &protocol.ConnectionRequest{
			ClientVersion: protocol.ProtocolVersion, GUID: "guid-two", Name: "Two",
			RequestedCar: "car_a", Pickup: true,
		})
		err := s.HandleTCPMessage(second, secondRequest)
		if !errors.Is(err, ErrServerFull) || !errors.Is(err, ErrConnectionRejected) {
			t.Fatalf("full error = %v", err)
		}
		if len(sent) != 1 || !bytes.Equal(sent[0], []byte{protocol.MsgConnectionServerFull}) {
			t.Fatalf("full response = %x", sent)
		}
	})
}

func TestPickupAcceptsServerAndAdminPasswords(t *testing.T) {
	for _, test := range []struct {
		password string
		admin    bool
	}{
		{password: "secret", admin: false},
		{password: "admin", admin: true},
	} {
		password := test.password
		t.Run(password, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.PickupModeEnabled = true
			cfg.MaxClients = 1
			cfg.Password = "secret"
			cfg.AdminPassword = "admin"
			s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}})
			client := &TCPClient{Send: func([]byte) error { return nil }}
			request := mustConnectionRequest(t, &protocol.ConnectionRequest{
				ClientVersion: protocol.ProtocolVersion, GUID: "guid-" + password, Name: "Player",
				RequestedCar: "car_a", Password: password, Pickup: true,
			})
			if err := s.HandleTCPMessage(client, request); err != nil {
				t.Fatal(err)
			}
			if client.Car == nil {
				t.Fatal("accepted password did not assign a car")
			}
			if client.Admin != test.admin {
				t.Fatalf("admin state = %t, want %t", client.Admin, test.admin)
			}
		})
	}
}

func TestPickupAllowsAnyPasswordWhenServerPasswordIsEmpty(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.AdminPassword = "admin"
	cfg.MaxClients = 1
	s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}})
	client := &TCPClient{Send: func([]byte) error { return nil }}
	request := mustConnectionRequest(t, &protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion, GUID: "guid-open-admin", Name: "Player",
		RequestedCar: "car_a", Password: "wrong", Pickup: true,
	})
	if err := s.HandleTCPMessage(client, request); err != nil {
		t.Fatalf("open server rejected a placeholder password: %v", err)
	}
	if client.Car == nil {
		t.Fatal("open server did not assign a car")
	}
	if client.Admin {
		t.Fatal("placeholder password granted admin access")
	}
}

func TestConnectionAdminPasswordAuthorizesCommands(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 1
	cfg.Password = "secret"
	cfg.AdminPassword = "admin"
	cfg.Sessions = map[string]config.SessionConfig{"PRACTICE": {Name: "Practice", Time: 10}}
	s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}})
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	request := mustConnectionRequest(t, &protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion, GUID: "guid-admin", Name: "Admin",
		RequestedCar: "car_a", Password: "admin", Pickup: true,
	})
	if err := s.HandleTCPMessage(client, request); err != nil {
		t.Fatal(err)
	}
	command, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "/restart_session"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, command); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, payload := range sent {
		packet, err := protocol.NewPacket(payload)
		if err != nil || packet.ID != protocol.MsgChat {
			continue
		}
		if _, err := packet.Reader.ReadByte(); err != nil {
			continue
		}
		text, err := packet.Reader.ReadStringW()
		if err == nil && text == restartSessionResponse {
			found = true
		}
	}
	if !found {
		t.Fatalf("admin connection did not authorize restart: %x", sent)
	}
}

func TestPasswordRejectionClosesTCPConnection(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 1
	cfg.Password = "secret"
	s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}})
	network := startLoopbackTestServer(t, s)
	client := newLoopbackACPClient(t, network.tcpAddr)
	request := mustConnectionRequest(t, &protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion, GUID: "guid-new", Name: "Player",
		RequestedCar: "car_a", Password: "wrong", Pickup: true,
	})
	client.sendTCP(request)
	if response := client.readTCP(); !bytes.Equal(response, []byte{protocol.MsgConnectionPasswordRejected}) {
		t.Fatalf("password response = %x", response)
	}
	if err := client.tcp.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := protocol.ReadTCPFrame(client.tcp); err == nil {
		t.Fatal("connection remained open after password rejection")
	}
}

func TestTCPClientRecordsRemoteAddress(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	network := startLoopbackTestServer(t, s)
	client := newLoopbackACPClient(t, network.tcpAddr)
	request := mustConnectionRequest(t, &protocol.ConnectionRequest{ClientVersion: protocol.ProtocolVersion, GUID: "guid-a"})
	client.sendTCP(request)
	_ = client.readTCP()
	s.mu.RLock()
	var remote string
	for connected := range s.clients {
		if connected.Car != nil {
			remote = connected.RemoteAddr
		}
	}
	s.mu.RUnlock()
	if remote != client.tcp.LocalAddr().String() {
		t.Fatalf("recorded remote address = %q, want %q", remote, client.tcp.LocalAddr())
	}
}

func TestCarListIncludesStoredDamage(t *testing.T) {
	s, first, _, _, _, _, _ := newGameplayTestServer()
	want := [5]float32{0.1, 0.2, 0.3, 0.4, 0.5}
	first.Damage = want
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	if err := s.sendCarList(client, 0); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("car list packets = %d", len(sent))
	}
	packet, err := protocol.NewPacket(sent[0])
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != 0x40 {
		t.Fatalf("car list ID = %x", packet.ID)
	}
	if _, err := packet.Reader.ReadByte(); err != nil {
		t.Fatal(err)
	}
	if _, err := packet.Reader.ReadByte(); err != nil {
		t.Fatal(err)
	}
	if _, err := packet.Reader.ReadByte(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := packet.Reader.ReadString(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := packet.Reader.ReadByte(); err != nil {
		t.Fatal(err)
	}
	for i, expected := range want {
		got, err := packet.Reader.ReadFloat32()
		if err != nil {
			t.Fatal(err)
		}
		if got != expected {
			t.Fatalf("damage[%d] = %v, want %v", i, got, expected)
		}
	}
}

func TestMandatoryPitStoresAndRelaysToBothClients(t *testing.T) {
	s, first, _, firstClient, secondClient, firstSent, secondSent := newGameplayTestServer()
	firstClient.HandshakeDone = true
	secondClient.HandshakeDone = true
	if err := s.HandleTCPMessage(firstClient, []byte{protocol.MsgMandatoryPit, 1}); err != nil {
		t.Fatal(err)
	}
	if first.MandatoryPit != 1 {
		t.Fatalf("mandatory pit state = %d", first.MandatoryPit)
	}
	want := []byte{protocol.MsgMandatoryPit, first.SessionID, 1}
	if len(*firstSent) != 1 || !bytes.Equal((*firstSent)[0], want) {
		t.Fatalf("sender pit packets = %x", *firstSent)
	}
	if len(*secondSent) != 1 || !bytes.Equal((*secondSent)[0], want) {
		t.Fatalf("peer pit packets = %x", *secondSent)
	}
}

func TestInitialStateUsesPitStateAndOmitsEmptyDRS(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	car := s.CarByGUID("guid-a")
	car.MandatoryPit = 1
	var sent [][]byte
	client := &TCPClient{Car: car, Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	if err := s.sendInitialState(client); err != nil {
		t.Fatal(err)
	}
	wantIDs := []byte{0x5B, 0x78, 0x49, 0x0D, 0x0E, 0x70}
	if len(sent) != len(wantIDs) {
		t.Fatalf("initial state messages = %d, want %d", len(sent), len(wantIDs))
	}
	for i, id := range wantIDs {
		if len(sent[i]) == 0 || sent[i][0] != id {
			t.Fatalf("initial message %d = %x, want ID %x", i, sent[i], id)
		}
	}
	packet, err := protocol.NewPacket(sent[4])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := packet.Reader.ReadByte(); err != nil {
		t.Fatal(err)
	}
	pit, err := protocol.ReadMandatoryPitMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if pit.State != 1 {
		t.Fatalf("initial pit state = %d", pit.State)
	}
}

func TestExplicitDisconnectBroadcastsButUnregisterDoesNot(t *testing.T) {
	s, first, _, firstClient, secondClient, firstSent, secondSent := newGameplayTestServer()
	firstClient.HandshakeDone = true
	secondClient.HandshakeDone = true
	if err := s.HandleTCPMessage(firstClient, []byte{0x43}); err != nil {
		t.Fatal(err)
	}
	want := []byte{protocol.MsgCarDisconnected, first.SessionID}
	if len(*secondSent) != 1 || !bytes.Equal((*secondSent)[0], want) {
		t.Fatalf("disconnect packets = %x, want %x", *secondSent, want)
	}
	if len(*firstSent) != 0 {
		t.Fatalf("disconnect sender packets = %x", *firstSent)
	}
	s.UnregisterClient(firstClient)
	if len(*secondSent) != 1 {
		t.Fatalf("unregister emitted an EOF disconnect: %x", *secondSent)
	}
}

func TestGameplayNotificationsSkipIncompleteHandshake(t *testing.T) {
	for _, test := range []struct {
		name    string
		payload []byte
	}{
		{name: "mandatory pit", payload: []byte{protocol.MsgMandatoryPit, 1}},
		{name: "chat", payload: []byte{protocol.MsgChat, 0, 1, 'x', 0, 0, 0}},
		{name: "sector split", payload: []byte{protocol.MsgSectorSplit, 1, 0, 0, 0, 0, 0}},
		{name: "vote", payload: []byte{protocol.MsgVoteNextSession, 1}},
		{name: "damage", payload: append([]byte{protocol.MsgDamage}, make([]byte, 20)...)},
		{name: "tyre compound", payload: []byte{protocol.MsgTyreCompound, 2, 'S', 'V'}},
		{name: "explicit disconnect", payload: []byte{0x43}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _, _, firstClient, secondClient, _, secondSent := newGameplayTestServer()
			firstClient.HandshakeDone = true
			secondClient.HandshakeDone = false
			if err := s.HandleTCPMessage(firstClient, test.payload); err != nil {
				t.Fatal(err)
			}
			if len(*secondSent) != 0 {
				t.Fatalf("incomplete client received %x", *secondSent)
			}
		})
	}
}

func TestUDPSessionRequestMismatchSendsTargetedCurrentSession(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxClients = 2
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 10},
	}
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a"}, {Index: 1, GUID: "guid-b"}})
	car := s.CarByGUID("guid-a")
	var sent [][]byte
	client := &TCPClient{Car: car, Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12000}
	car.UDPAddr = addr.String()
	responses, err := s.HandleUDPPacket(addr, []byte{protocol.MsgSessionRequest, 3})
	if err != nil || responses != nil {
		t.Fatalf("session request = %v, %v", responses, err)
	}
	if len(sent) != 1 || sent[0][0] != protocol.MsgNewSession {
		t.Fatalf("session responses = %x", sent)
	}
	packet, err := protocol.NewPacket(sent[0])
	if err != nil {
		t.Fatal(err)
	}
	info, err := protocol.ReadSessionInfo(packet.Reader, false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "Practice" || info.Type != 1 || len(info.Grid) != 2 {
		t.Fatalf("session response = %#v", info)
	}
	if _, err := s.HandleUDPPacket(addr, []byte{protocol.MsgSessionRequest, 1}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("matching session request produced another response: %x", sent)
	}
}
