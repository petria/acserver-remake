package server

import (
	"net"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func pluginPacketReader(t *testing.T, packet []byte, id byte) *protocol.Reader {
	t.Helper()
	parsed, err := protocol.NewPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ID != id {
		t.Fatalf("packet ID = %02x, want %02x", parsed.ID, id)
	}
	return parsed.Reader
}

func readPluginSession(t *testing.T, packet []byte, id byte) {
	t.Helper()
	r := pluginPacketReader(t, packet, id)
	if version, err := r.ReadByte(); err != nil || version != PluginProtocolVersion {
		t.Fatalf("version = %d, %v", version, err)
	}
	if _, err := r.ReadByte(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadByte(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadByte(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadStringW(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := r.ReadString(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.ReadByte(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := r.ReadUint16(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := r.ReadByte(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.ReadString(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadInt32(); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}
}

func TestPluginSessionQueryReturnsInfoWithoutChangingSession(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = "127.0.0.1:9600"
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"RACE":     {Name: "Race", Laps: 5, WaitTime: 60},
	}
	s := New(cfg, nil)
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9600}
	responses, err := s.HandlePluginUDPPacket(addr, []byte{0xCC, 0xFF, 0xFF})
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 {
		t.Fatalf("responses = %d", len(responses))
	}
	readPluginSession(t, responses[0], pluginSessionInfo)
	if s.CurrentSession().Name != "Practice" {
		t.Fatalf("session query changed current session to %q", s.CurrentSession().Name)
	}
	responses, err = s.HandlePluginUDPPacket(addr, []byte{0xCC, 1, 0})
	if err != nil {
		t.Fatal(err)
	}
	readPluginSession(t, responses[0], pluginSessionInfo)
	if s.CurrentSession().Name != "Practice" {
		t.Fatal("session query changed current session")
	}
	if s.sessions[1].WaitTime != 60000 {
		t.Fatalf("wait time = %d, want 60000", s.sessions[1].WaitTime)
	}
}

func TestPluginCarConnectionAndChatPackets(t *testing.T) {
	s, addr := pluginTestServer()
	car := &Car{SessionID: 0, GUID: "guid-a", Name: "Player", Team: "Team", Model: "car_a", Skin: "skin_a", Connected: true}
	s.cars[car.GUID] = car
	responses, err := s.HandlePluginUDPPacket(addr, []byte{0xC9, 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 {
		t.Fatalf("car info responses = %d", len(responses))
	}
	r := pluginPacketReader(t, responses[0], pluginCarInfo)
	if id, _ := r.ReadByte(); id != 0 {
		t.Fatalf("car ID = %d", id)
	}
	if connected, _ := r.ReadByte(); connected != 1 {
		t.Fatalf("connected = %d", connected)
	}
	for _, want := range []string{"car_a", "skin_a", "Player", "Team", "guid-a"} {
		got, err := r.ReadStringW()
		if err != nil || got != want {
			t.Fatalf("car info string = %q, %v; want %q", got, err, want)
		}
	}
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}

	var sent [][]byte
	s.SetPluginSender(func(_ *net.UDPAddr, packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	})
	s.sendPluginConnection(pluginNewConnection, car)
	s.sendPluginClientLoaded(car)
	s.sendPluginChat(car, "hello")
	if len(sent) != 3 {
		t.Fatalf("sent packets = %d", len(sent))
	}
	if sent[0][0] != pluginNewConnection || sent[1][0] != pluginClientLoaded || sent[2][0] != pluginChat {
		t.Fatalf("packet IDs = %02x %02x %02x", sent[0][0], sent[1][0], sent[2][0])
	}
	if len(sent[1]) != 2 || sent[1][1] != 0 {
		t.Fatalf("loaded packet = %x", sent[1])
	}
	r = pluginPacketReader(t, sent[2], pluginChat)
	if id, _ := r.ReadByte(); id != 0 {
		t.Fatalf("chat car ID = %d", id)
	}
	if text, err := r.ReadStringW(); err != nil || text != "hello" {
		t.Fatalf("chat text = %q, %v", text, err)
	}
}

func TestPluginExplicitDisconnectEmitsConnectionClosed(t *testing.T) {
	s, _ := pluginTestServer()
	car := &Car{SessionID: 0, GUID: "guid-a", Name: "Player", Model: "car_a", Connected: true}
	s.cars[car.GUID] = car
	client := &TCPClient{Car: car, Send: func([]byte) error { return nil }}
	s.RegisterClient(client)
	var packets [][]byte
	s.SetPluginSender(func(_ *net.UDPAddr, packet []byte) error {
		packets = append(packets, append([]byte(nil), packet...))
		return nil
	})
	if err := s.HandleTCPMessage(client, []byte{0x43}); err != nil {
		t.Fatal(err)
	}
	if len(packets) != 1 || len(packets[0]) == 0 || packets[0][0] != pluginConnectionClose {
		t.Fatalf("explicit disconnect plugin packets = %#v", packets)
	}
}

func TestPluginRealtimeUpdateAndThrottle(t *testing.T) {
	s, _ := pluginTestServer()
	base := time.Unix(1000, 0)
	s.startedAt = base
	car := &Car{SessionID: 2, GUID: "guid-a", LastUpdate: protocol.CarUpdate{
		Pos: protocol.Vec3f{X: 1, Y: 2, Z: 3}, Velocity: protocol.Vec3f{X: 4, Y: 5, Z: 6},
		Gear: 3, EngineRPM: 5000, NormalizedPos: 0.5,
	}}
	s.cars[car.GUID] = car
	client := &TCPClient{Car: car, HandshakeDone: true}
	s.RegisterClient(client)
	s.realtimeInterval = 200
	var sent [][]byte
	s.SetPluginSender(func(_ *net.UDPAddr, packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	})
	now := base.Add(time.Second)
	s.stepPluginUpdates(now)
	s.stepPluginUpdates(now)
	if len(sent) != 1 {
		t.Fatalf("throttled packets = %d", len(sent))
	}
	if len(sent[0]) != 33 {
		t.Fatalf("realtime packet length = %d", len(sent[0]))
	}
	r := pluginPacketReader(t, sent[0], pluginCarUpdate)
	if id, _ := r.ReadByte(); id != 2 {
		t.Fatalf("car ID = %d", id)
	}
	if pos, err := r.ReadVec3f(); err != nil || pos != (protocol.Vec3f{X: 1, Y: 2, Z: 3}) {
		t.Fatalf("position = %#v, %v", pos, err)
	}
	if velocity, err := r.ReadVec3f(); err != nil || velocity != (protocol.Vec3f{X: 4, Y: 5, Z: 6}) {
		t.Fatalf("velocity = %#v, %v", velocity, err)
	}
	if gear, _ := r.ReadByte(); gear != 3 {
		t.Fatalf("gear = %d", gear)
	}
	if rpm, _ := r.ReadUint16(); rpm != 5000 {
		t.Fatalf("RPM = %d", rpm)
	}
	if normalized, _ := r.ReadFloat32(); normalized != 0.5 {
		t.Fatalf("normalized position = %f", normalized)
	}
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}
	s.stepPluginUpdates(now.Add(200 * time.Millisecond))
	if len(sent) != 1 {
		t.Fatalf("packets at the exact interval boundary = %d, want 1", len(sent))
	}
	s.stepPluginUpdates(now.Add(201 * time.Millisecond))
	if len(sent) != 2 {
		t.Fatalf("packets after interval = %d", len(sent))
	}
}

func TestPluginSetSessionInfo(t *testing.T) {
	s, addr := pluginTestServer()
	writer := protocol.NewWriter()
	_ = writer.WriteByte(0xCD)
	_ = writer.WriteByte(1)
	if err := writer.WriteStringW("Custom Race"); err != nil {
		t.Fatal(err)
	}
	_ = writer.WriteByte(3)
	writer.WriteUint32(7)
	writer.WriteUint32(12)
	writer.WriteUint32(30)
	responses, err := s.HandlePluginUDPPacket(addr, writer.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 {
		t.Fatalf("responses = %d", len(responses))
	}
	readPluginSession(t, responses[0], pluginSessionInfo)
	session := s.sessions[1]
	if session.Name != "Custom Race" || session.Type != SessionRace || session.Laps != 7 || session.Time != 12 || session.WaitTime != 30000 {
		t.Fatalf("updated session = %#v", session)
	}
}
