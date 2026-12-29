package server

import (
	"errors"
	"net"
	"reflect"
	"testing"
	"time"

	"acserver/internal/protocol"
)

func collisionTestServer(t *testing.T) (*resultTestFixture, *[][]byte) {
	t.Helper()
	fixture := newResultTestFixture(t, practiceResultSessions())
	fixture.server.cfg.UDPPluginAddress = "127.0.0.1:9600"
	packets := new([][]byte)
	fixture.server.SetPluginSender(func(_ *net.UDPAddr, packet []byte) error {
		*packets = append(*packets, append([]byte(nil), packet...))
		return nil
	})
	return fixture, packets
}

func readCollisionPluginPacket(t *testing.T, data []byte) protocol.ClientEvent {
	t.Helper()
	packet, err := protocol.NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != protocol.MsgClientEvent {
		t.Fatalf("packet ID = %x, want %x", packet.ID, protocol.MsgClientEvent)
	}
	event, err := protocol.ReadUDPCollisionEvent(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
	return *event
}

func TestCollisionEventsRelayAndRecordJSON(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	*pluginPackets = nil

	events := []protocol.ClientEvent{
		{
			Type:          protocol.ClientEventCollisionCar,
			OtherCarID:    1,
			ImpactSpeed:   14.5,
			WorldPosition: protocol.Vec3f{X: 1, Y: 2, Z: 3},
			RelPosition:   protocol.Vec3f{X: 4, Y: 5, Z: 6},
		},
		{
			Type:          protocol.ClientEventCollisionEnv,
			ImpactSpeed:   2.5,
			WorldPosition: protocol.Vec3f{X: -1, Y: -2, Z: -3},
			RelPosition:   protocol.Vec3f{X: 7, Y: 8, Z: 9},
		},
	}
	data, err := protocol.MarshalClientEvents(events)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.server.HandleTCPMessage(fixture.clients[0], data); err != nil {
		t.Fatal(err)
	}
	if len(*pluginPackets) != 2 {
		t.Fatalf("collision plugin packets = %d, want 2", len(*pluginPackets))
	}
	carEvent := readCollisionPluginPacket(t, (*pluginPackets)[0])
	if carEvent.Type != protocol.ClientEventCollisionCar || carEvent.CarID != 0 || carEvent.OtherCarID != 1 || carEvent.ImpactSpeed != 14.5 {
		t.Fatalf("car collision = %#v", carEvent)
	}
	envEvent := readCollisionPluginPacket(t, (*pluginPackets)[1])
	if envEvent.Type != protocol.ClientEventCollisionEnv || envEvent.CarID != 0 || envEvent.ImpactSpeed != 2.5 {
		t.Fatalf("environment collision = %#v", envEvent)
	}

	path := fixture.saveResult(t)
	result := readResultJSON(t, path)
	if len(result.Events) != 2 {
		t.Fatalf("JSON events = %d, want 2", len(result.Events))
	}
	if result.Events[0].Type != jsonEventCollisionCar || result.Events[0].CarId != 0 || result.Events[0].OtherCarId != 1 ||
		result.Events[0].ImpactSpeed != 14.5 || !reflect.DeepEqual(result.Events[0].WorldPosition, events[0].WorldPosition) {
		t.Fatalf("JSON car event = %#v", result.Events[0])
	}
	if result.Events[1].Type != jsonEventCollisionEnv || result.Events[1].CarId != 0 || result.Events[1].OtherCarId != 0 ||
		result.Events[1].ImpactSpeed != 2.5 || !reflect.DeepEqual(result.Events[1].RelPosition, events[1].RelPosition) {
		t.Fatalf("JSON environment event = %#v", result.Events[1])
	}
}

func TestCollisionBatchRejectsUnknownCarAtomically(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	events := []protocol.ClientEvent{
		{Type: protocol.ClientEventCollisionCar, OtherCarID: 1},
		{Type: protocol.ClientEventCollisionCar, OtherCarID: 99},
	}
	data, err := protocol.MarshalClientEvents(events)
	if err != nil {
		t.Fatal(err)
	}
	err = fixture.server.HandleTCPMessage(fixture.clients[0], data)
	if !errors.Is(err, ErrCarNotFound) {
		t.Fatalf("unknown car error = %v", err)
	}
	if len(*pluginPackets) != 0 || len(fixture.server.jsonResult.Events) != 0 {
		t.Fatalf("invalid batch produced output/events: packets=%d events=%d", len(*pluginPackets), len(fixture.server.jsonResult.Events))
	}
}

func TestCollisionRejectsUnboundReportingCar(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	staleClient := &TCPClient{Car: &Car{SessionID: 0, GUID: "stale"}}
	data, err := protocol.MarshalClientEvents([]protocol.ClientEvent{{Type: protocol.ClientEventCollisionEnv}})
	if err != nil {
		t.Fatal(err)
	}
	err = fixture.server.HandleTCPMessage(staleClient, data)
	if !errors.Is(err, ErrCarNotFound) {
		t.Fatalf("unbound reporting car error = %v", err)
	}
	if len(*pluginPackets) != 0 || len(fixture.server.jsonResult.Events) != 0 {
		t.Fatal("unbound reporting car produced an event")
	}
}

func TestCollisionPluginCallbackDoesNotHoldServerLock(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	fixture.server.cfg.UDPPluginAddress = "127.0.0.1:9600"
	fixture.server.SetPluginSender(func(_ *net.UDPAddr, _ []byte) error {
		_ = fixture.server.CurrentSession()
		_ = fixture.server.ConnectedCarCount()
		return nil
	})
	data, err := protocol.MarshalClientEvents([]protocol.ClientEvent{{Type: protocol.ClientEventCollisionEnv}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- fixture.server.HandleTCPMessage(fixture.clients[0], data)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("collision plugin callback deadlocked on the server lock")
	}
}
