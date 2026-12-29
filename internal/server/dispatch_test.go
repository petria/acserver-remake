package server

import (
	"errors"
	"net"
	"testing"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestTCPDispatchValidation(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	car := s.CarByGUID("guid-a")
	client := &TCPClient{Car: car}
	for _, id := range []byte{0x3B, 0x82} {
		if err := s.HandleTCPMessage(client, []byte{id}); !errors.Is(err, ErrPartialMessage) {
			t.Fatalf("message %x error = %v", id, err)
		}
	}
	if err := s.HandleTCPMessage(client, []byte{0xFF}); !errors.Is(err, ErrUnknownMessage) {
		t.Fatalf("unknown message error = %v", err)
	}
	if err := s.HandleTCPMessage(&TCPClient{}, []byte{protocol.MsgChat}); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("not connected error = %v", err)
	}
	for _, payload := range [][]byte{
		{0x3F},
		{0x3F, 0, 1},
		{protocol.MsgChat, 0},
		{protocol.MsgChat, 0, 1, 0},
		{protocol.MsgSectorSplit, 0},
		{protocol.MsgP2P, 0},
		{0x44},
		{0x44, 1},
		{protocol.MsgMandatoryPit},
		{protocol.MsgMandatoryPit, 1, 2},
		{protocol.MsgDamage},
		{protocol.MsgDamage, 1, 2},
		{protocol.MsgTyreCompound},
		{protocol.MsgTyreCompound, 4, 'a'},
		{protocol.MsgVoteNextSession},
		{protocol.MsgVoteRestartSession},
		{protocol.MsgVoteKick},
		{protocol.MsgVoteKick, 1},
		{protocol.MsgCarReady, 1},
		{0x43, 1},
	} {
		if err := s.HandleTCPMessage(client, payload); err == nil {
			t.Fatalf("expected error for payload %x", payload)
		}
	}
}

func TestTCPDispatchValidMessages(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	car := s.CarByGUID("guid-a")
	var sent [][]byte
	client := &TCPClient{Car: car, Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	if err := s.HandleTCPMessage(client, []byte{0x3F, 0}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0][0] != 0x40 {
		t.Fatalf("car list response = %x", sent)
	}
	if err := s.HandleTCPMessage(client, []byte{protocol.MsgMandatoryPit, 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, []byte{protocol.MsgTyreCompound, 4, 'S', 'O', 'F', 'T'}); err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, []byte{protocol.MsgCarReady}); err != nil || !car.Ready {
		t.Fatalf("car ready = %t, %v", car.Ready, err)
	}
	if err := s.HandleTCPMessage(client, []byte{0x43}); err != nil || car.Connected {
		t.Fatalf("car connected = %t, %v", car.Connected, err)
	}
	s.RegisterClient(client)
	client.HandshakeDone = true
	if err := s.HandleTCPMessage(client, []byte{protocol.MsgP2P, 0x34, 0x12, 0xAB}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[1][0] != protocol.MsgP2P || sent[1][1] != car.SessionID {
		t.Fatalf("P2P response = %x", sent)
	}
}

func TestConnectionRequestErrors(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	if err := s.HandleTCPMessage(&TCPClient{}, []byte{protocol.MsgConnectionRequest}); err == nil {
		t.Fatal("expected truncated connection request error")
	}
	missing, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{ClientVersion: protocol.ProtocolVersion, GUID: "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(&TCPClient{}, missing); !errors.Is(err, ErrCarNotFound) {
		t.Fatalf("missing car error = %v", err)
	}

	fullCfg := config.DefaultConfig()
	fullCfg.PickupModeEnabled = true
	fullCfg.MaxClients = 0
	full := New(fullCfg, nil)
	request, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "new-guid",
		Name:          "Player",
		RequestedCar:  "car_a",
		Pickup:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := full.HandleTCPMessage(&TCPClient{}, request); !errors.Is(err, ErrServerFull) {
		t.Fatalf("full server error = %v", err)
	}

	trailing, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{ClientVersion: protocol.ProtocolVersion, GUID: "guid-a"})
	if err != nil {
		t.Fatal(err)
	}
	trailing = append(trailing, 0)
	withCar := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	if err := withCar.HandleTCPMessage(&TCPClient{}, trailing); err == nil {
		t.Fatal("expected trailing connection request error")
	}
}

func TestUDPReadyCompletesHandshake(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	car := s.CarByGUID("guid-a")
	client := &TCPClient{Car: car}
	s.RegisterClient(client)
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12000}
	car.UDPAddr = addr.String()
	if client.HandshakeDone {
		t.Fatal("handshake completed before UDP ready")
	}
	if _, err := s.HandleUDPPacket(addr, []byte{protocol.MsgCarReady}); err != nil {
		t.Fatal(err)
	}
	if !client.HandshakeDone {
		t.Fatal("UDP ready did not complete the handshake")
	}
}

func TestUDPDispatchValidation(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12000}
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	if _, err := s.HandleUDPPacket(addr, nil); err == nil {
		t.Fatal("expected empty UDP packet error")
	}
	if responses, err := s.HandleUDPPacket(addr, []byte{0x3D}); err != nil || responses != nil {
		t.Fatalf("connection check = %v, %v", responses, err)
	}
	if _, err := s.HandleUDPPacket(addr, []byte{protocol.MsgPing}); !errors.Is(err, ErrPartialMessage) {
		t.Fatalf("ping error = %v", err)
	}
	if _, err := s.HandleUDPPacket(addr, []byte{0x4E}); err == nil {
		t.Fatal("expected missing session ID error")
	}
	if _, err := s.HandleUDPPacket(addr, []byte{0x4E, 0, 1}); err == nil {
		t.Fatal("expected trailing session ID error")
	}
	if _, err := s.HandleUDPPacket(addr, []byte{0x4E, 99}); !errors.Is(err, ErrCarNotFound) {
		t.Fatalf("unknown session error = %v", err)
	}
	update, err := protocol.MarshalCarUpdate(&protocol.CarUpdate{PakSequenceID: 1})
	if err != nil {
		t.Fatal(err)
	}
	empty := New(config.DefaultConfig(), nil)
	if _, err := empty.HandleUDPPacket(addr, update); !errors.Is(err, ErrCarNotFound) {
		t.Fatalf("unassigned update error = %v", err)
	}

	car := s.CarByGUID("guid-a")
	car.UDPAddr = addr.String()
	for _, payload := range [][]byte{
		{protocol.MsgCarReady, 1},
		{protocol.MsgSessionRequest},
		{protocol.MsgSessionRequest, 0, 1},
		{protocol.MsgTimeSync, 1},
		{0xFF},
	} {
		if _, err := s.HandleUDPPacket(addr, payload); err == nil {
			t.Fatalf("expected UDP error for payload %x", payload)
		}
	}
	if _, err := s.HandleUDPPacket(addr, []byte{protocol.MsgCarReady}); err != nil || !car.Ready {
		t.Fatalf("UDP car ready = %t, %v", car.Ready, err)
	}
	if responses, err := s.HandleUDPPacket(addr, []byte{protocol.MsgSessionRequest, 0}); err != nil || responses != nil {
		t.Fatalf("session request = %v, %v", responses, err)
	}
	if responses, err := s.HandleUDPPacket(addr, []byte{0xC8}); err != nil || len(responses) != 1 || responses[0][0] != 0xC8 {
		t.Fatalf("lobby check = %v, %v", responses, err)
	}
}
