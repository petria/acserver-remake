package server

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

// strackerContractReader is intentionally independent of protocol.Reader. It
// follows the ACSP definitions used by Stracker 3.5.1, including UTF-32 strings
// and the counted leaderboard in a lap notification.
type strackerContractReader struct {
	data []byte
	off  int
}

func (r *strackerContractReader) take(count int) []byte {
	if count < 0 || r.off+count > len(r.data) {
		return nil
	}
	value := r.data[r.off : r.off+count]
	r.off += count
	return value
}

func (r *strackerContractReader) byte() byte {
	value := r.take(1)
	if value == nil {
		return 0
	}
	return value[0]
}

func (r *strackerContractReader) uint16() uint16 {
	value := r.take(2)
	if value == nil {
		return 0
	}
	return binary.LittleEndian.Uint16(value)
}

func (r *strackerContractReader) uint32() uint32 {
	value := r.take(4)
	if value == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(value)
}

func (r *strackerContractReader) int32() int32 {
	return int32(r.uint32())
}

func (r *strackerContractReader) float32() float32 {
	return math.Float32frombits(r.uint32())
}

func (r *strackerContractReader) stringW() string {
	count := int(r.byte())
	value := r.take(count * 4)
	if value == nil {
		return ""
	}
	runes := make([]rune, count)
	for i := range runes {
		runes[i] = rune(binary.LittleEndian.Uint32(value[i*4:]))
	}
	return string(runes)
}

func (r *strackerContractReader) ascii() string {
	count := int(r.byte())
	return string(r.take(count))
}

func (r *strackerContractReader) vec3() protocol.Vec3f {
	return protocol.Vec3f{X: r.float32(), Y: r.float32(), Z: r.float32()}
}

func (r *strackerContractReader) finish(t *testing.T) {
	t.Helper()
	if r.off != len(r.data) {
		t.Fatalf("ACSP trailing bytes: consumed %d of %d", r.off, len(r.data))
	}
}

type strackerContractSession struct {
	version     byte
	index       byte
	current     byte
	count       byte
	serverName  string
	track       string
	trackConfig string
	name        string
	sessionType byte
	time        uint16
	laps        uint16
	waitTime    uint16
	ambient     byte
	road        byte
	weather     string
	elapsedMS   int32
}

func readStrackerContractSession(t *testing.T, data []byte, id byte) strackerContractSession {
	t.Helper()
	if len(data) == 0 || data[0] != id {
		t.Fatalf("session packet ID = %#v, want %#x", data, id)
	}
	r := &strackerContractReader{data: data[1:]}
	session := strackerContractSession{
		version: r.byte(), index: r.byte(), current: r.byte(), count: r.byte(),
		serverName: r.stringW(), track: r.ascii(), trackConfig: r.ascii(), name: r.ascii(),
		sessionType: r.byte(), time: r.uint16(), laps: r.uint16(), waitTime: r.uint16(),
		ambient: r.byte(), road: r.byte(), weather: r.ascii(), elapsedMS: r.int32(),
	}
	r.finish(t)
	return session
}

func newStrackerContractServer(t *testing.T) (*Server, *net.UDPAddr, *[][]byte) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Name = "Stracker Contract"
	cfg.Track = "synthetic-track"
	cfg.ConfigTrack = "synthetic-config"
	cfg.MaxClients = 2
	cfg.UDPPluginAddress = "127.0.0.1:9600"
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 20},
		"RACE":     {Name: "Race", Laps: 5, WaitTime: 30},
	}
	s := New(cfg, []config.Entry{
		{Index: 0, GUID: "guid-a", DriverName: "Player A", Team: "Team A", Model: "car_a", Skin: "skin_a"},
		{Index: 1, GUID: "guid-b", DriverName: "Player B", Team: "Team B", Model: "car_b", Skin: "skin_b"},
	})
	s.blacklistPath = filepath.Join(t.TempDir(), "blacklist.txt")
	packets := new([][]byte)
	s.SetPluginSender(func(_ *net.UDPAddr, packet []byte) error {
		*packets = append(*packets, append([]byte(nil), packet...))
		return nil
	})
	return s, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9600}, packets
}

func strackerContractCall(t *testing.T, s *Server, addr *net.UDPAddr, packet []byte) [][]byte {
	t.Helper()
	responses, err := s.HandlePluginUDPPacket(addr, packet)
	if err != nil {
		t.Fatal(err)
	}
	return responses
}

func strackerContractAdminPacket(t *testing.T, command string) []byte {
	t.Helper()
	w := protocol.NewWriter()
	_ = w.WriteByte(0xD1)
	if err := w.WriteStringW(command); err != nil {
		t.Fatal(err)
	}
	return w.Bytes()
}

func TestStrackerSessionContract(t *testing.T) {
	s, addr, packets := newStrackerContractServer(t)
	responses := strackerContractCall(t, s, addr, []byte{0xCC, 0xFF, 0xFF})
	if len(responses) != 1 {
		t.Fatalf("session query responses = %d", len(responses))
	}
	session := readStrackerContractSession(t, responses[0], 0x3B)
	if session.version != 4 || session.index != 0 || session.current != 0 || session.count != 3 ||
		session.serverName != "Stracker Contract" || session.track != "synthetic-track" ||
		session.trackConfig != "synthetic-config" || session.name != "Practice" ||
		session.sessionType != 1 || session.time != 10 || session.laps != 0 {
		t.Fatalf("current session = %#v", session)
	}

	w := protocol.NewWriter()
	_ = w.WriteByte(0xCD)
	_ = w.WriteByte(2)
	if err := w.WriteStringW("Stracker Race"); err != nil {
		t.Fatal(err)
	}
	_ = w.WriteByte(3)
	w.WriteUint32(7)
	w.WriteUint32(12)
	w.WriteUint32(30)
	responses = strackerContractCall(t, s, addr, w.Bytes())
	if len(responses) != 1 {
		t.Fatalf("set session responses = %d", len(responses))
	}
	session = readStrackerContractSession(t, responses[0], 0x3B)
	if session.index != 2 || session.current != 0 || session.name != "Stracker Race" ||
		session.sessionType != 3 || session.time != 12 || session.laps != 7 || session.waitTime != 30000 {
		t.Fatalf("updated session = %#v", session)
	}
	if got := s.Sessions()[2]; got.Name != "Stracker Race" || got.Time != 12 || got.Laps != 7 || got.WaitTime != 30000 {
		t.Fatalf("stored session = %#v", got)
	}

	*packets = nil
	strackerContractCall(t, s, addr, []byte{0xCF})
	if s.CurrentSession().Name != "Qualify" || len(*packets) != 1 || (*packets)[0][0] != 0x32 {
		t.Fatalf("next session state/packets = %#v %#v", s.CurrentSession(), *packets)
	}
	newSession := readStrackerContractSession(t, (*packets)[0], 0x32)
	if newSession.current != 1 || newSession.index != 1 {
		t.Fatalf("next session packet = %#v", newSession)
	}

	*packets = nil
	strackerContractCall(t, s, addr, []byte{0xD0})
	if s.CurrentSession().Name != "Qualify" || len(*packets) != 1 || (*packets)[0][0] != 0x32 {
		t.Fatalf("restart session state/packets = %#v %#v", s.CurrentSession(), *packets)
	}

	*packets = nil
	strackerContractCall(t, s, addr, strackerContractAdminPacket(t, "/next_session"))
	if s.CurrentSession().Name != "Stracker Race" {
		t.Fatalf("admin next session = %#v", s.CurrentSession())
	}
	*packets = nil
	strackerContractCall(t, s, addr, strackerContractAdminPacket(t, "/restart_session"))
	if s.CurrentSession().Name != "Stracker Race" || len(*packets) != 1 || (*packets)[0][0] != 0x32 {
		t.Fatalf("admin restart session = %#v %#v", s.CurrentSession(), *packets)
	}
}

func TestStrackerAdminKickAndBanContract(t *testing.T) {
	for _, test := range []struct {
		name     string
		command  string
		wantMode byte
		wantBan  bool
	}{
		{name: "kick", command: "/kick_id 1", wantMode: 0},
		{name: "ban", command: "/ban_id 1", wantMode: 2, wantBan: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, addr, _ := newStrackerContractServer(t)
			car := s.findCarBySessionID(1)
			var gamePackets [][]byte
			client := &TCPClient{Car: car, HandshakeDone: true, Send: func(packet []byte) error {
				gamePackets = append(gamePackets, append([]byte(nil), packet...))
				return nil
			}}
			s.RegisterClient(client)
			strackerContractCall(t, s, addr, strackerContractAdminPacket(t, test.command))
			if car.GUID != kickedGUIDMarker {
				t.Fatalf("target GUID = %q", car.GUID)
			}
			if test.wantBan && !s.isGuidBlacklisted("guid-b") {
				t.Fatal("ban did not blacklist the original GUID")
			}
			foundKick := false
			for _, packet := range gamePackets {
				if len(packet) == 3 && packet[0] == protocol.MsgKick && packet[1] == 1 && packet[2] == test.wantMode {
					foundKick = true
				}
			}
			if !foundKick {
				t.Fatalf("kick packet missing from %#v", gamePackets)
			}
		})
	}
}

func TestStrackerDirectKickContract(t *testing.T) {
	s, addr, _ := newStrackerContractServer(t)
	car := s.findCarBySessionID(1)
	var gamePackets [][]byte
	client := &TCPClient{Car: car, HandshakeDone: true, Send: func(packet []byte) error {
		gamePackets = append(gamePackets, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(client)
	strackerContractCall(t, s, addr, []byte{0xCE, 1})
	if car.GUID != kickedGUIDMarker {
		t.Fatalf("direct kick GUID = %q", car.GUID)
	}
	foundKick := false
	for _, packet := range gamePackets {
		if len(packet) == 3 && packet[0] == protocol.MsgKick && packet[1] == 1 {
			foundKick = true
		}
	}
	if !foundKick {
		t.Fatalf("direct kick packet missing from %#v", gamePackets)
	}
}

func TestStrackerStChatAndSessionUpdateContract(t *testing.T) {
	s, addr, packets := newStrackerContractServer(t)
	car := s.findCarBySessionID(0)
	client := &TCPClient{Car: car, Send: func(packet []byte) error { return nil }}
	s.RegisterClient(client)
	chat, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "/st session ptime 60"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(client, chat); err != nil {
		t.Fatal(err)
	}
	if len(*packets) != 1 || (*packets)[0][0] != pluginChat {
		t.Fatalf("Stracker chat packets = %#v", *packets)
	}
	r := &strackerContractReader{data: (*packets)[0][1:]}
	if r.byte() != 0 || r.stringW() != "/st session ptime 60" {
		t.Fatalf("Stracker chat event = %x", (*packets)[0])
	}
	r.finish(t)

	// Stracker's SessionManager translates the ptime command into this ACSP
	// set-session request for the next session.
	w := protocol.NewWriter()
	_ = w.WriteByte(0xCD)
	_ = w.WriteByte(1)
	if err := w.WriteStringW("Qualify"); err != nil {
		t.Fatal(err)
	}
	_ = w.WriteByte(2)
	w.WriteUint32(0)
	w.WriteUint32(60)
	w.WriteUint32(0)
	responses := strackerContractCall(t, s, addr, w.Bytes())
	if len(responses) != 1 {
		t.Fatalf("session update responses = %d", len(responses))
	}
	session := readStrackerContractSession(t, responses[0], 0x3B)
	if session.index != 1 || session.time != 60 || session.sessionType != 2 {
		t.Fatalf("updated session = %#v", session)
	}
}

func TestStrackerLapAndEndSessionContract(t *testing.T) {
	fixture, packets := collisionTestServer(t)
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	if len(*packets) != 1 {
		t.Fatalf("lap packets = %d", len(*packets))
	}
	lap := (*packets)[0]
	if len(lap) == 0 || lap[0] != protocol.MsgLapCompleted {
		t.Fatalf("lap packet = %x", lap)
	}
	r := &strackerContractReader{data: lap[1:]}
	carID := r.byte()
	lapTime := r.uint32()
	cuts := r.byte()
	count := int(r.byte())
	if carID != 0 || lapTime != 60000 || cuts != 0 || count != 2 {
		t.Fatalf("lap header = car=%d time=%d cuts=%d count=%d", carID, lapTime, cuts, count)
	}
	for i := 0; i < count; i++ {
		_ = r.byte()
		_ = r.uint32()
		_ = r.uint16()
		_ = r.byte()
	}
	_ = r.float32()
	r.finish(t)

	*packets = nil
	fixture.server.NextSession()
	if len(*packets) != 2 || (*packets)[0][0] != protocol.MsgEndSession || (*packets)[1][0] != 0x32 {
		t.Fatalf("end-session packets = %#v", *packets)
	}
	end := (*packets)[0]
	r = &strackerContractReader{data: end[1:]}
	filename := r.stringW()
	r.finish(t)
	if filename == "" || filepath.IsAbs(filename) {
		t.Fatalf("end-session filename = %q", filename)
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workingDirectory, filename))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Cars", "Result", "Laps", "Events", "Type"} {
		if _, ok := result[key]; !ok {
			t.Errorf("result JSON missing %s", key)
		}
	}
}

func TestStrackerConnectionAndChatContract(t *testing.T) {
	s, _, packets := newStrackerContractServer(t)
	car := s.findCarBySessionID(0)
	s.sendPluginConnection(pluginNewConnection, car)
	s.sendPluginConnection(pluginConnectionClose, car)
	s.sendPluginClientLoaded(car)
	s.sendPluginChat(car, "synthetic chat")
	if len(*packets) != 4 {
		t.Fatalf("connection/chat packets = %d", len(*packets))
	}
	for i, id := range []byte{pluginNewConnection, pluginConnectionClose} {
		packet := (*packets)[i]
		if len(packet) == 0 || packet[0] != id {
			t.Fatalf("connection packet = %x", packet)
		}
		r := &strackerContractReader{data: packet[1:]}
		if r.stringW() != "Player A" || r.stringW() != "guid-a" || r.byte() != 0 || r.ascii() != "car_a" || r.ascii() != "skin_a" {
			t.Fatalf("connection fields = %#v", packet)
		}
		r.finish(t)
	}
	if packet := (*packets)[2]; len(packet) != 2 || packet[0] != pluginClientLoaded || packet[1] != 0 {
		t.Fatalf("loaded packet = %x", packet)
	}
	r := &strackerContractReader{data: (*packets)[3][1:]}
	if (*packets)[3][0] != pluginChat || r.byte() != 0 || r.stringW() != "synthetic chat" {
		t.Fatalf("chat packet = %x", (*packets)[3])
	}
	r.finish(t)
}
