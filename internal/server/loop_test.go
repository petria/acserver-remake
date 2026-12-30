package server

import (
	"bytes"
	"net"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestCentralLoopDrainsUDPBeforeTCP(t *testing.T) {
	s, firstCar, _, firstClient, secondClient, _, _ := newGameplayTestServer()
	s.EnableCentralLoop()
	defer s.finishCentralLoop()

	var events []string
	installLoopSendHook(firstClient, &events)
	installLoopSendHook(secondClient, &events)
	s.SetUDPSender(func(_ *net.UDPAddr, _ []byte) error {
		events = append(events, "udp")
		return nil
	})

	chat, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: firstCar.SessionID, Text: "queued"})
	if err != nil {
		t.Fatal(err)
	}
	s.enqueueUDPMessage(&net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9600}, []byte{protocol.MsgLobbyCheck})
	s.enqueueTCPMessage(firstClient, chat)
	if len(events) != 0 {
		t.Fatalf("enqueue handled a packet immediately: %v", events)
	}

	s.drainNetworkQueues(s.udpEvents, s.tcpEvents)
	if len(events) != 3 || events[0] != "udp" || events[1] != "tcp" || events[2] != "tcp" {
		t.Fatalf("network handling order = %v, want udp then two TCP broadcasts", events)
	}
}

// installLoopSendHook installs a send hook without changing the car's
// connection or handshake state.
func installLoopSendHook(client *TCPClient, events *[]string) {
	client.Send = func([]byte) error {
		*events = append(*events, "tcp")
		return nil
	}
}

func TestQueuedPluginRequestUsesPluginSender(t *testing.T) {
	s, addr := pluginTestServer()
	s.EnableCentralLoop()
	defer s.finishCentralLoop()

	var sent [][]byte
	s.SetPluginSender(func(_ *net.UDPAddr, packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	})
	s.enqueuePluginMessage(addr, []byte{0x38})
	if len(sent) != 0 {
		t.Fatal("plugin enqueue handled the request immediately")
	}
	s.drainPluginQueue(s.pluginEvents)
	if len(sent) != 1 || !bytes.Equal(sent[0], []byte{0x38, PluginProtocolVersion}) {
		t.Fatalf("plugin version responses = %x, want %x", sent, []byte{0x38, PluginProtocolVersion})
	}
}

func TestServerLoopIntervalUsesConnectedCarSleepTime(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.SleepTime = 25
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a"}})
	if got := s.serverLoopInterval(); got != 50*time.Millisecond {
		t.Fatalf("idle interval = %s, want 50ms", got)
	}
	car := s.CarByGUID("guid-a")
	s.RegisterClient(&TCPClient{Car: car, HandshakeDone: true})
	if got := s.serverLoopInterval(); got != 25*time.Millisecond {
		t.Fatalf("connected interval = %s, want 25ms", got)
	}
	s.cfg.SleepTime = 0
	if got := s.serverLoopInterval(); got != time.Millisecond {
		t.Fatalf("zero connected interval = %s, want 1ms", got)
	}
}

func TestStepSunAngleStrictThresholdAndClamp(t *testing.T) {
	s, _, _, _, _, firstSent, _ := newGameplayTestServer()
	base := time.Unix(1000, 0)
	s.startedAt = base
	s.currentSession = 0
	s.sessions[0].StartTime = 0
	s.cfg.SunAngle = 10
	s.cfg.TimeOfDayMult = 2
	*firstSent = nil

	s.stepSunAngle(base.Add(time.Second))
	if len(*firstSent) != 0 {
		t.Fatal("sun angle broadcast before the one-minute threshold")
	}
	if got, want := s.currentSunAngle, float32(10.0088); got != want {
		t.Fatalf("sun angle = %f, want %f", got, want)
	}

	s.stepSunAngle(base.Add(60 * time.Second))
	if len(*firstSent) != 0 {
		t.Fatal("sun angle broadcast at the exact one-minute boundary")
	}
	s.stepSunAngle(base.Add(60*time.Second + time.Millisecond))
	if len(*firstSent) != 1 {
		t.Fatalf("sun angle packets after threshold = %d, want 1", len(*firstSent))
	}
	packet, err := protocol.NewPacket((*firstSent)[0])
	if err != nil || packet.ID != protocol.MsgSunAngle {
		t.Fatalf("sun angle packet = %#v, %v", packet, err)
	}
	angle, err := protocol.ReadSunAngleMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if angle.Angle <= 0 || angle.Angle > 100 {
		t.Fatalf("broadcast sun angle = %f, want a clamped positive value", angle.Angle)
	}

	s.sessions[0].StartTime = 1000000
	s.cfg.SunAngle = -99
	s.cfg.TimeOfDayMult = 1
	s.stepSunAngle(base)
	if s.currentSunAngle != -100 {
		t.Fatalf("lower clamp = %f, want -100", s.currentSunAngle)
	}
	s.sessions[0].StartTime = -1000000
	s.cfg.SunAngle = 99
	s.stepSunAngle(base)
	if s.currentSunAngle != 100 {
		t.Fatalf("upper clamp = %f, want 100", s.currentSunAngle)
	}
}

func TestPluginUpdatesUseOneGlobalIntervalInSessionOrder(t *testing.T) {
	s, _ := pluginTestServer()
	base := time.Unix(1000, 0)
	s.startedAt = base
	s.realtimeInterval = 100
	for _, car := range []*Car{
		{SessionID: 1, GUID: "guid-b"},
		{SessionID: 0, GUID: "guid-a"},
	} {
		s.cars[car.GUID] = car
		s.RegisterClient(&TCPClient{Car: car, HandshakeDone: true})
	}
	var ids []byte
	s.SetPluginSender(func(_ *net.UDPAddr, packet []byte) error {
		if len(packet) > 1 {
			ids = append(ids, packet[1])
		}
		return nil
	})

	s.stepPluginUpdates(base.Add(time.Second))
	if !bytes.Equal(ids, []byte{0, 1}) {
		t.Fatalf("first update car order = %v, want [0 1]", ids)
	}
	s.stepPluginUpdates(base.Add(time.Second + 100*time.Millisecond))
	if !bytes.Equal(ids, []byte{0, 1}) {
		t.Fatalf("exact global interval produced an update: %v", ids)
	}
	s.stepPluginUpdates(base.Add(time.Second + 101*time.Millisecond))
	if !bytes.Equal(ids, []byte{0, 1, 0, 1}) {
		t.Fatalf("next global update car order = %v, want [0 1 0 1]", ids)
	}
}
