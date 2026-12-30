package server

import (
	"net"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestNewTCPClientInitializesPingTimestamp(t *testing.T) {
	base := time.Unix(1000, 0)
	s := New(config.DefaultConfig(), nil)
	s.startedAt = base
	s.clock = func() time.Time { return base.Add(1234 * time.Millisecond) }
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()
	client := s.newTCPClient(serverConn)
	if client.lastPingTime != 1234 {
		t.Fatalf("new connection ping timestamp = %d, want 1234", client.lastPingTime)
	}
}

func TestDeferredTCPCloseAllowsReplacementBeforeCleanup(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 2
	s := New(cfg, []config.Entry{
		{Index: 0, GUID: "guid-a", Model: "car_a"},
		{Index: 1, GUID: "guid-b", Model: "car_a"},
	})
	oldCar := s.CarByGUID("guid-a")
	oldClient := &TCPClient{Car: oldCar, HandshakeDone: true, closeChan: make(chan bool, 1)}
	s.RegisterClient(oldClient)
	s.signalTCPClose(oldClient)

	replacement := &TCPClient{closeChan: make(chan bool, 1), Send: func([]byte) error { return nil }}
	s.RegisterClient(replacement)
	request, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-new",
		Name:          "Replacement",
		RequestedCar:  "car_a",
		Pickup:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(replacement, request); err != nil {
		t.Fatal(err)
	}
	if replacement.Car == nil || replacement.Car.SessionID != 1 {
		t.Fatalf("replacement car = %#v, want session 1", replacement.Car)
	}
	if oldCar.Conn != oldClient {
		t.Fatal("old connection was cleaned up before the queued replacement")
	}

	s.stepCarConnections()
	if _, exists := s.clients[oldClient]; exists {
		t.Fatal("closed client remained registered after the server step")
	}
	if oldCar.Conn != nil {
		t.Fatal("old car still points to the closed connection")
	}
	if replacement.Car.Conn != replacement {
		t.Fatal("replacement connection was detached by the old EOF signal")
	}
}

func TestDeferredTCPClosePreservesReplacementOnSameCar(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	car := s.CarByGUID("guid-a")
	oldClient := &TCPClient{Car: car, closeChan: make(chan bool, 1)}
	s.RegisterClient(oldClient)
	replacement := &TCPClient{Car: car, closeChan: make(chan bool, 1)}
	s.RegisterClient(replacement)
	s.signalTCPClose(oldClient)

	s.stepCarConnections()
	if _, exists := s.clients[oldClient]; exists {
		t.Fatal("stale client remained registered")
	}
	if car.Conn != replacement {
		t.Fatal("stale EOF detached the replacement connection")
	}
}
