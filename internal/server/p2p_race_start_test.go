package server

import (
	"bytes"
	"net"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestP2POrdinaryUpdateUsesHandshakeBroadcast(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	senderCar := &Car{SessionID: 0, P2PCount: 0xFFFF}
	receiverCar := &Car{SessionID: 1}
	incompleteCar := &Car{SessionID: 2}
	var senderSent, receiverSent, incompleteSent [][]byte
	sender := &TCPClient{Car: senderCar, HandshakeDone: true, Send: func(packet []byte) error {
		senderSent = append(senderSent, append([]byte(nil), packet...))
		return nil
	}}
	receiver := &TCPClient{Car: receiverCar, HandshakeDone: true, Send: func(packet []byte) error {
		receiverSent = append(receiverSent, append([]byte(nil), packet...))
		return nil
	}}
	incomplete := &TCPClient{Car: incompleteCar, Send: func(packet []byte) error {
		incompleteSent = append(incompleteSent, append([]byte(nil), packet...))
		return nil
	}}
	s.cars["sender"] = senderCar
	s.cars["receiver"] = receiverCar
	s.cars["incomplete"] = incompleteCar
	s.RegisterClient(sender)
	s.RegisterClient(receiver)
	s.RegisterClient(incomplete)

	if err := s.HandleTCPMessage(sender, []byte{protocol.MsgP2P, 0x07, 0x00, 0xAB}); err != nil {
		t.Fatal(err)
	}
	want := []byte{protocol.MsgP2P, 0x00, 0x07, 0x00, 0xAB}
	if len(senderSent) != 1 || !bytes.Equal(senderSent[0], want) {
		t.Fatalf("sender P2P packets = %x", senderSent)
	}
	if len(receiverSent) != 1 || !bytes.Equal(receiverSent[0], want) {
		t.Fatalf("receiver P2P packets = %x", receiverSent)
	}
	if len(incompleteSent) != 0 {
		t.Fatalf("incomplete client received %x", incompleteSent)
	}
	if senderCar.P2PCount != 7 {
		t.Fatalf("stored P2P count = %d", senderCar.P2PCount)
	}

	if err := s.HandleTCPMessage(sender, []byte{protocol.MsgP2P, 0xFF, 0xFF, 0x00}); err != nil {
		t.Fatal(err)
	}
	if len(senderSent) != 2 || !bytes.Equal(senderSent[1], []byte{protocol.MsgP2P, 0x00, 0x07, 0x00, 0x00}) {
		t.Fatalf("P2P state response = %x", senderSent)
	}
	if len(receiverSent) != 1 {
		t.Fatalf("state response was broadcast: %x", receiverSent)
	}
}

func TestPickupAnnouncementReachesEstablishedClients(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 2
	s := New(cfg, []config.Entry{
		{Index: 0, GUID: "existing", DriverName: "Existing", Model: "car_a"},
		{Index: 1, Model: "car_a"},
	})
	existingCar := s.CarByGUID("existing")
	existingCar.Nation = "OLD"
	var existingSent [][]byte
	existing := &TCPClient{Car: existingCar, HandshakeDone: true, Send: func(packet []byte) error {
		existingSent = append(existingSent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(existing)

	var joiningSent [][]byte
	joining := &TCPClient{Send: func(packet []byte) error {
		joiningSent = append(joiningSent, append([]byte(nil), packet...))
		return nil
	}}
	request, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "new-driver",
		Name:          "Test Player 1",
		Team:          "Test Team",
		Nation:        "TST",
		RequestedCar:  "car_a",
		Pickup:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(joining, request); err != nil {
		t.Fatal(err)
	}
	want, err := protocol.MarshalPickupMessage(&protocol.PickupMessage{
		SessionID:  1,
		DriverName: "Test Player 1",
		Nation:     "TST",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(existingSent) != 1 || !bytes.Equal(existingSent[0], want) {
		t.Fatalf("pickup announcement = %x, want %x", existingSent, want)
	}
	if len(joiningSent) != 1 || joiningSent[0][0] != protocol.MsgHandshake {
		t.Fatalf("joining client packets = %x", joiningSent)
	}

	// Reconnecting the same pickup driver announces it again, but the
	// reconnecting socket is still excluded until its handshake completes.
	s.UnregisterClient(joining)
	var reconnectSent [][]byte
	reconnect := &TCPClient{Send: func(packet []byte) error {
		reconnectSent = append(reconnectSent, append([]byte(nil), packet...))
		return nil
	}}
	if err := s.HandleTCPMessage(reconnect, request); err != nil {
		t.Fatal(err)
	}
	if len(existingSent) != 2 || !bytes.Equal(existingSent[1], want) {
		t.Fatalf("reconnect announcement = %x, want two copies of %x", existingSent, want)
	}
	if len(reconnectSent) != 1 || reconnectSent[0][0] != protocol.MsgHandshake {
		t.Fatalf("reconnecting client packets = %x", reconnectSent)
	}
}

func TestRaceStartTimingOffsetsAndThrottle(t *testing.T) {
	base := time.Unix(1000, 0)
	s := New(config.DefaultConfig(), nil)
	s.startedAt = base
	s.sessionStarted = base
	s.sessions = []Session{{Name: "Practice", Type: SessionPractice, StartTime: 0}}
	s.currentSession = 0
	s.lastRaceStart = 0

	readyCar := &Car{SessionID: 3, UDPAddr: "127.0.0.1:12000", TimeOffset: 100, Ping: 42}
	ready := &TCPClient{Car: readyCar, HandshakeDone: true}
	waitingCar := &Car{SessionID: 4, UDPAddr: "127.0.0.1:12001"}
	waiting := &TCPClient{Car: waitingCar, HandshakeDone: false}
	s.cars["ready"] = readyCar
	s.cars["waiting"] = waitingCar
	s.RegisterClient(ready)
	s.RegisterClient(waiting)

	var packets [][]byte
	var addresses []string
	s.SetUDPSender(func(address *net.UDPAddr, packet []byte) error {
		addresses = append(addresses, address.String())
		packets = append(packets, append([]byte(nil), packet...))
		return nil
	})

	now := base.Add(1001 * time.Millisecond)
	s.broadcastRaceStart(now)
	want, err := protocol.MarshalRaceStartMessage(&protocol.RaceStartMessage{
		SessionStart: -100,
		Now:          901,
		Ping:         42,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(packets) != 1 || !bytes.Equal(packets[0], want) || len(addresses) != 1 || addresses[0] != readyCar.UDPAddr {
		t.Fatalf("race-start packets = %x, addresses = %v, want %x to %s", packets, addresses, want, readyCar.UDPAddr)
	}

	s.broadcastRaceStart(now.Add(100 * time.Millisecond))
	if len(packets) != 1 {
		t.Fatalf("throttle allowed an early packet: %d", len(packets))
	}
	s.broadcastRaceStart(base.Add(2001 * time.Millisecond))
	if len(packets) != 1 {
		t.Fatalf("strict one-second boundary allowed a packet: %d", len(packets))
	}
	s.broadcastRaceStart(base.Add(2002 * time.Millisecond))
	if len(packets) != 2 {
		t.Fatalf("race-start packet count = %d, want 2", len(packets))
	}
	s.broadcastRaceStart(base.Add(raceStartWindow))
	if len(packets) != 2 {
		t.Fatalf("packet sent at the five-second cutoff: %d", len(packets))
	}
}
