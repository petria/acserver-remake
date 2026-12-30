package server

import (
	"bytes"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestConnectionVersionMismatch(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, packet)
		return nil
	}}
	req := &protocol.ConnectionRequest{ClientVersion: 1, GUID: "guid-a"}
	data, err := protocol.MarshalConnectionRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, data); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0][0] != protocol.MsgVersionMismatch {
		t.Fatalf("sent = %#v", sent)
	}
	packet, _ := protocol.NewPacket(sent[0])
	version, err := packet.Reader.ReadUint16()
	if err != nil {
		t.Fatal(err)
	}
	if version != protocol.ProtocolVersion {
		t.Fatalf("server version = %x", version)
	}
}

func TestExistingCarConnectionUsesHandshakeForNonBookingType(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Book", Time: 10},
	}
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, packet)
		return nil
	}}
	req := &protocol.ConnectionRequest{ClientVersion: protocol.ProtocolVersion, GUID: "guid-a"}
	data, err := protocol.MarshalConnectionRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, data); err != nil {
		t.Fatal(err)
	}
	if client.Car == nil || !client.Car.Connected || len(sent) != 1 || sent[0][0] != protocol.MsgHandshake {
		t.Fatalf("connection state = %#v, sent = %#v", client.Car, sent)
	}
}

func TestPracticeConnectionReceivesHandshake(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
	}
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, packet)
		return nil
	}}
	data, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, data); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0][0] != protocol.MsgHandshake {
		t.Fatalf("practice connection responses = %#v", sent)
	}
}

func TestBookingConnectionWaitsForSessionChange(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = false
	cfg.Sessions = map[string]config.SessionConfig{
		"BOOK":     {Name: "Book", Time: 10},
		"PRACTICE": {Name: "Practice", Time: 10},
	}
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	data, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, data); err != nil {
		t.Fatal(err)
	}
	if client.Car != nil || len(sent) != 0 {
		t.Fatalf("BOOK connection was accepted early: car=%#v sent=%#v", client.Car, sent)
	}

	s.mu.Lock()
	s.currentSession = 1
	s.mu.Unlock()
	if err := s.HandleTCPMessage(client, data); err != nil {
		t.Fatal(err)
	}
	if client.Car == nil || len(sent) != 1 || sent[0][0] != protocol.MsgHandshake {
		t.Fatalf("Practice retry state = %#v, sent = %#v", client.Car, sent)
	}
}

func TestBookingNumericTypeIgnoresDisplayName(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = false
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
	}
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	s.sessions[0].Type = SessionBook
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, packet)
		return nil
	}}
	data, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, data); err != nil {
		t.Fatal(err)
	}
	if client.Car != nil || len(sent) != 0 {
		t.Fatalf("numeric BOOK connection was accepted: car=%#v sent=%#v", client.Car, sent)
	}
}

func TestReusableDuplicateGUIDUsesSessionOrder(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	higher := &Car{SessionID: 1, GUID: "guid-same"}
	lower := &Car{SessionID: 0, GUID: "guid-same"}
	s.cars = map[string]*Car{"z-private": higher, "a-private": lower}
	for i := 0; i < 100; i++ {
		if got := s.findReusableCarByDriverGUIDLocked("guid-same"); got != lower {
			t.Fatalf("reusable car iteration %d = %#v, want session 0", i, got)
		}
	}

	lower.Connected = true
	lower.Conn = &TCPClient{}
	if got := s.findReusableCarByDriverGUIDLocked("guid-same"); got != higher {
		t.Fatalf("active lower car was reused: %#v", got)
	}
}

func TestPickupActiveGUIDAllocatesAnotherSlot(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 2
	s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}, {Index: 1, Model: "car_a"}})
	data, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-same",
		Name:          "Player",
		RequestedCar:  "car_a",
		Pickup:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	first := &TCPClient{Send: func([]byte) error { return nil }}
	if err := s.HandleTCPMessage(first, data); err != nil {
		t.Fatal(err)
	}
	second := &TCPClient{Send: func([]byte) error { return nil }}
	if err := s.HandleTCPMessage(second, data); err != nil {
		t.Fatal(err)
	}
	if first.Car == second.Car || first.Car.SessionID != 0 || second.Car.SessionID != 1 {
		t.Fatalf("active GUID cars = %p/%p, %#v/%#v", first.Car, second.Car, first.Car, second.Car)
	}
	if !first.Car.Connected || !second.Car.Connected || first.Car.Conn != first || second.Car.Conn != second {
		t.Fatalf("active connection state = %#v/%#v", first.Car, second.Car)
	}
	if s.findCarBySessionID(0) != first.Car || s.findCarBySessionID(1) != second.Car {
		t.Fatal("duplicate GUID replacement lost an active car")
	}
}

func TestPickupExplicitDisconnectAllowsReuseAndOldEOFCannotClearReplacement(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 2
	s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}, {Index: 1, Model: "car_a"}})
	data, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-same",
		Name:          "Player",
		RequestedCar:  "car_a",
		Pickup:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	first := &TCPClient{Send: func([]byte) error { return nil }}
	if err := s.HandleTCPMessage(first, data); err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(first, []byte{0x43}); err != nil {
		t.Fatal(err)
	}
	second := &TCPClient{Send: func([]byte) error { return nil }}
	if err := s.HandleTCPMessage(second, data); err != nil {
		t.Fatal(err)
	}
	if first.Car != second.Car || second.Car.SessionID != 0 || second.Car.Conn != second || !second.Car.Connected {
		t.Fatalf("explicit reconnect state = %#v/%#v", first.Car, second.Car)
	}
	s.RegisterClient(first)
	s.RegisterClient(second)
	s.UnregisterClient(first)
	if second.Car.Conn != second || !second.Car.Connected {
		t.Fatalf("old EOF cleared replacement: %#v", second.Car)
	}
}

func TestDuplicateGUIDKickAndBanPreserveOtherCar(t *testing.T) {
	for _, testCase := range []struct {
		name string
		ban  bool
	}{
		{name: "kick"},
		{name: "ban", ban: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.PickupModeEnabled = true
			cfg.MaxClients = 2
			s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}, {Index: 1, Model: "car_a"}})
			s.blacklistPath = filepath.Join(t.TempDir(), "blacklist.txt")
			data, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
				ClientVersion: protocol.ProtocolVersion,
				GUID:          "guid-same",
				Name:          "Player",
				RequestedCar:  "car_a",
				Pickup:        true,
			})
			if err != nil {
				t.Fatal(err)
			}
			first := &TCPClient{Send: func([]byte) error { return nil }}
			second := &TCPClient{Send: func([]byte) error { return nil }}
			if err := s.HandleTCPMessage(first, data); err != nil {
				t.Fatal(err)
			}
			if err := s.HandleTCPMessage(second, data); err != nil {
				t.Fatal(err)
			}
			s.RegisterClient(first)
			s.RegisterClient(second)
			if testCase.ban {
				err = s.banCar(first.Car)
			} else {
				err = s.kickCar(first.Car)
			}
			if err != nil {
				t.Fatal(err)
			}
			if first.Car.GUID != kickedGUIDMarker {
				t.Fatalf("target GUID = %q, want kicked marker", first.Car.GUID)
			}
			if second.Car.GUID != "guid-same" || second.Car.Conn != second || !second.Car.Connected {
				t.Fatalf("other duplicate was changed: %#v", second.Car)
			}
			if got := s.findCarBySessionID(1); got != second.Car {
				t.Fatalf("session lookup = %p, want other duplicate %p", got, second.Car)
			}
			if got := s.findCarByDriverGUID("guid-same"); got != second.Car {
				t.Fatalf("GUID lookup = %p, want other duplicate %p", got, second.Car)
			}
		})
	}
}

func TestPickupHandshakeSent(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 2
	s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}, {Index: 1, Model: "car_a"}})
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, packet)
		return nil
	}}
	req := &protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-new",
		Name:          "New Driver",
		RequestedCar:  "car_a",
		Pickup:        true,
	}
	data, err := protocol.MarshalConnectionRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, data); err != nil {
		t.Fatalf("pickup error = %v", err)
	}
	if client.Car == nil || client.Car.GUID != "guid-new" {
		t.Fatalf("pickup car = %#v", client.Car)
	}
	if len(sent) != 1 || sent[0][0] != protocol.MsgHandshake {
		t.Fatalf("handshake packets = %#v", sent)
	}
}

func TestPickupReconnectReceivesHandshake(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 2
	s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}, {Index: 1, Model: "car_a"}})
	req := &protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-reconnect",
		Name:          "Player",
		RequestedCar:  "car_a",
		Pickup:        true,
	}
	data, err := protocol.MarshalConnectionRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	first := &TCPClient{Send: func([]byte) error { return nil }}
	if err := s.HandleTCPMessage(first, data); err != nil {
		t.Fatal(err)
	}
	s.UnregisterClient(first)
	var sent [][]byte
	second := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	if err := s.HandleTCPMessage(second, data); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0][0] != protocol.MsgHandshake {
		t.Fatalf("reconnect responses = %#v", sent)
	}
}

func TestPickupReusesNamedMatchingSlotAndRejectsUnknownModel(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 3
	s := New(cfg, []config.Entry{
		{Index: 0, GUID: "guid-a", Model: "car_a", Skin: "skin-a"},
		{Index: 1, GUID: "guid-b", Model: "car_b", Skin: "skin-b", Ballast: 25, Restrictor: 80},
		{Index: 2, Model: "car_b", Skin: "skin-c"},
	})

	request := func(guid, model string) []byte {
		data, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
			ClientVersion: protocol.ProtocolVersion,
			GUID:          guid,
			Name:          "New Driver",
			Team:          "New Team",
			Nation:        "NEW",
			RequestedCar:  model,
			Pickup:        true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	client := &TCPClient{Send: func([]byte) error { return nil }}
	if err := s.HandleTCPMessage(client, request("guid-new", "car_b")); err != nil {
		t.Fatalf("pickup error = %v", err)
	}
	if client.Car == nil || client.Car.SessionID != 1 || client.Car.GUID != "guid-new" {
		t.Fatalf("pickup did not reuse the named matching slot: %#v", client.Car)
	}
	if client.Car.Model != "car_b" || client.Car.Skin != "skin-b" || client.Car.Ballast != 25 || client.Car.Restrictor != 80 {
		t.Fatalf("pickup changed entry-list settings: %#v", client.Car)
	}
	if client.Car.Name != "New Driver" || client.Car.Team != "New Team" || client.Car.Nation != "NEW" {
		t.Fatalf("pickup identity = %#v", client.Car)
	}
	if s.cars["guid-b"] != nil || s.cars["guid-new"] != client.Car {
		t.Fatalf("pickup map keys were not replaced: %#v", s.cars)
	}

	if err := s.HandleTCPMessage(&TCPClient{}, request("guid-other", "car_c")); !errors.Is(err, ErrServerFull) {
		t.Fatalf("unknown model error = %v, want %v", err, ErrServerFull)
	}
}

func TestTCPChatAndSectorBroadcast(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	car := s.CarByGUID("guid-a")
	var received [][]byte
	sender := &TCPClient{Car: car, Send: func([]byte) error { return nil }}
	sender.HandshakeDone = true
	receiver := &TCPClient{Send: func(packet []byte) error {
		received = append(received, append([]byte(nil), packet...))
		return nil
	}}
	receiver.Car = &Car{SessionID: 1}
	receiver.HandshakeDone = true
	s.cars[receiver.Car.GUID] = receiver.Car
	s.RegisterClient(sender)
	s.RegisterClient(receiver)
	chat := &protocol.ChatMessage{SessionID: 0, Text: "hello"}
	data, err := protocol.MarshalChatMessage(chat)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(sender, data); err != nil {
		t.Fatal(err)
	}
	if len(received) != 1 {
		t.Fatalf("chat broadcasts = %d", len(received))
	}
	split := &protocol.SectorSplitClient{SplitIndex: 1, SplitTime: 1234, Cuts: 0}
	data, err = protocol.MarshalSectorSplitClient(split)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(sender, data); err != nil {
		t.Fatal(err)
	}
	if len(received) != 2 {
		t.Fatalf("sector broadcasts = %d", len(received))
	}
	packet, _ := protocol.NewPacket(received[1])
	got, err := protocol.ReadSectorSplitServer(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != car.SessionID || got.SplitTime != split.SplitTime {
		t.Fatalf("sector response = %#v", got)
	}
}

func TestUDPFirstUpdateAndPing(t *testing.T) {
	now := time.Unix(1000, 0)
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	s.startedAt = now
	s.sessionStarted = now
	s.clock = func() time.Time { return now }
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12000}
	var packets [][]byte
	s.SetUDPSender(func(_ *net.UDPAddr, packet []byte) error {
		packets = append(packets, append([]byte(nil), packet...))
		return nil
	})
	update := &protocol.CarUpdate{PakSequenceID: 1, RemoteTimestamp: 100, EngineRPM: 5000}
	data, err := protocol.MarshalCarUpdate(update)
	if err != nil {
		t.Fatal(err)
	}
	responses, err := s.HandleUDPPacket(addr, data)
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 0 {
		t.Fatalf("first update returned a synchronous response = %#v", responses)
	}
	car := s.CarByGUID("guid-a")
	if car.UDPAddr != addr.String() || car.LastUpdate.EngineRPM != 5000 {
		t.Fatalf("UDP car = %#v", car)
	}
	client := &TCPClient{Car: car, HandshakeDone: true}
	s.RegisterClient(client)
	if client.lastPingTime != 0 {
		t.Fatalf("first ping timestamp = %d, want zero", client.lastPingTime)
	}
	now = now.Add(1001 * time.Millisecond)
	s.sendDuePings()
	if len(packets) != 1 || packets[0][0] != protocol.MsgPing {
		t.Fatalf("due ping packets = %#v", packets)
	}
	if client.lastPingTime != 1001 {
		t.Fatalf("last ping timestamp = %d, want 1001", client.lastPingTime)
	}
	packet, _ := protocol.NewPacket(packets[0])
	ping, err := protocol.ReadPingMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	syncData, err := protocol.MarshalTimeSyncMessage(&protocol.TimeSyncMessage{ServerTime: ping.Time, ClientTime: 123})
	if err != nil {
		t.Fatal(err)
	}
	before := s.signedMillisecondsSince(s.startedAt)
	responses, err = s.HandleUDPPacket(addr, syncData)
	after := s.signedMillisecondsSince(s.startedAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 0 {
		t.Fatalf("time sync responses = %#v", responses)
	}
	minimum := before - 123 - car.Ping/2
	maximum := after - 123 - car.Ping/2
	if car.TargetTimeOffset < minimum || car.TargetTimeOffset > maximum {
		t.Fatalf("target offset = %d, want between %d and %d", car.TargetTimeOffset, minimum, maximum)
	}
}

func TestUnknownAndPartialMessagesAreDistinct(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	client := &TCPClient{Car: s.CarByGUID("guid-a")}
	if err := s.HandleTCPMessage(client, []byte{0xFF}); !errors.Is(err, ErrUnknownMessage) {
		t.Fatalf("unknown error = %v", err)
	}
	if err := s.HandleTCPMessage(client, []byte{0x3B}); !errors.Is(err, ErrPartialMessage) {
		t.Fatalf("partial error = %v", err)
	}
}

func TestLobbyCheckReturnsHTTPPort(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.HTTPPort = 18081
	s := New(cfg, nil)
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12000}
	responses, err := s.HandleUDPPacket(addr, []byte{protocol.MsgLobbyCheck})
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 {
		t.Fatalf("lobby responses = %d", len(responses))
	}
	packet, err := protocol.NewPacket(responses[0])
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != protocol.MsgLobbyCheck {
		t.Fatalf("lobby response ID = %x", packet.ID)
	}
	response, err := protocol.ReadLobbyCheckResponse(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if response.HTTPPort != 18081 {
		t.Fatalf("HTTP port = %d", response.HTTPPort)
	}
}

func TestP2PResponseIncludesSessionID(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	var sent [][]byte
	client := &TCPClient{Car: &Car{SessionID: 7, P2PCount: 0x1234}, Send: func(packet []byte) error {
		sent = append(sent, packet)
		return nil
	}}
	if err := s.HandleTCPMessage(client, []byte{0x0D, 0xFF, 0xFF, 0xAB}); err != nil {
		t.Fatal(err)
	}
	expected := []byte{0x0D, 0x07, 0x34, 0x12, 0x00}
	if len(sent) != 1 || !bytes.Equal(sent[0], expected) {
		t.Fatalf("P2P response = %#v, expected %#v", sent, expected)
	}
	if client.Car.P2PCount != 0x1234 {
		t.Fatalf("P2P request changed stored count = %x", client.Car.P2PCount)
	}
}

func TestChecksumMessageStoresAllMD5Values(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	car := &Car{}
	client := &TCPClient{Car: car}
	payload := make([]byte, 1+4*16)
	payload[0] = 0x44
	for i := 1; i < len(payload); i++ {
		payload[i] = byte(i)
	}
	s.checksums = []checksumDefinition{{Path: "one"}, {Path: "two"}, {Path: "three"}}
	for i := range s.checksums {
		copy(s.checksums[i].MD5[:], payload[1+i*16:1+(i+1)*16])
	}
	s.carChecksums = map[string][]byte{"": append([]byte(nil), payload[1+3*16:]...)}
	if err := s.HandleTCPMessage(client, payload); err != nil {
		t.Fatal(err)
	}
	if !car.ChecksumsReceived || len(car.Checksums) != 4 {
		t.Fatalf("checksum state = %#v", car)
	}
}

func TestUDPConnectionCheckAssociatesAddressAndReturnsIdentifierOnly(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	car := &Car{SessionID: 3}
	s.cars["guid-a"] = car
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12000}
	responses, err := s.HandleUDPPacket(addr, []byte{0x4E, 0x03})
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 || !bytes.Equal(responses[0], []byte{0x4E}) {
		t.Fatalf("UDP check responses = %#v", responses)
	}
	if car.UDPAddr != addr.String() {
		t.Fatalf("UDP address = %q, expected %q", car.UDPAddr, addr.String())
	}
	responses, err = s.HandleUDPPacket(addr, []byte{0x4F, 0x01})
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 0 {
		t.Fatalf("session request responses = %#v", responses)
	}
}

func TestFirstUDPUpdateSendsInitialStateOnce(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxClients = 2
	s := New(cfg, []config.Entry{{
		Index: 0, GUID: "guid-a", Model: "car_a", Skin: "skin", DriverName: "Driver",
		Ballast: 12.5, Restrictor: 2.5,
	}})
	car := s.CarByGUID("guid-a")
	car.P2PCount = 0
	car.P2PControl = 0
	s.dynamicGrip = 0.89
	s.weather = WeatherState{Ambient: 15.7, Road: 13.7, Graphics: "7_heavy_clouds"}
	s.drsZones = []protocol.DRSZone{{First: 0.401, Second: 0.676}}
	var sent [][]byte
	client := &TCPClient{Car: car, Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	if err := s.HandleTCPMessage(client, []byte{0x0D, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	sent = nil
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12000}
	update, err := protocol.MarshalCarUpdate(&protocol.CarUpdate{PakSequenceID: 1, EngineRPM: 5000})
	if err != nil {
		t.Fatal(err)
	}
	responses, err := s.HandleUDPPacket(addr, update)
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 0 {
		t.Fatalf("first update returned a synchronous response = %#v", responses)
	}
	wantIDs := []byte{0x5B, 0x78, 0x49, 0x0D, 0x0E, 0x70, 0x53}
	if len(sent) != len(wantIDs) {
		t.Fatalf("initial messages = %d, want %d", len(sent), len(wantIDs))
	}
	for i, id := range wantIDs {
		if len(sent[i]) == 0 || sent[i][0] != id {
			t.Fatalf("message %d ID = %x, want %x", i, sent[i][0], id)
		}
	}
	if !bytes.Equal(sent[3], []byte{0x0D, 0, 0, 0, 0}) {
		t.Fatalf("initial P2P state = %x", sent[3])
	}
	packet, _ := protocol.NewPacket(sent[0])
	drivers, err := protocol.ReadDriverListMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(drivers.Entries) != 1 || drivers.Entries[0].Name != "Driver" {
		t.Fatalf("drivers = %#v", drivers)
	}
	packet, _ = protocol.NewPacket(sent[1])
	weather, err := protocol.ReadWeatherMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if weather.Ambient != 15 || weather.Road != 13 || weather.Graphics != "7_heavy_clouds" {
		t.Fatalf("weather = %#v", weather)
	}
	packet, _ = protocol.NewPacket(sent[2])
	leaderboard, err := protocol.ReadLapCompletedServer(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if leaderboard.Count != 1 || leaderboard.Entries[0].EntryU32 != noLapTime || leaderboard.TrailingFloat != 0.89 {
		t.Fatalf("leaderboard = %#v", leaderboard)
	}
	packet, _ = protocol.NewPacket(sent[5])
	settings, err := protocol.ReadCarSettingsMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Entries) != 1 || settings.Entries[0].Ballast != 12.5 || settings.Entries[0].Restrictor != 2.5 {
		t.Fatalf("settings = %#v", settings)
	}
	packet, _ = protocol.NewPacket(sent[6])
	drs, err := protocol.ReadDRSMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(drs.Zones) != 1 || drs.Zones[0].First != 0.401 || drs.Zones[0].Second != 0.676 {
		t.Fatalf("DRS = %#v", drs)
	}
	before := len(sent)
	if _, err := s.HandleUDPPacket(addr, update); err != nil {
		t.Fatal(err)
	}
	if len(sent) != before {
		t.Fatalf("initial state was sent twice")
	}
}
