package server

import (
	"bytes"
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"testing"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

type adminParityFixture struct {
	server *Server
	car    *Car
	other  *Car
	client *TCPClient
	sent   [][]byte
}

func newAdminParityFixture(t *testing.T, blacklistMode int) *adminParityFixture {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.AdminPassword = "secret"
	cfg.BlacklistMode = blacklistMode
	cfg.MaxClients = 4
	cfg.UDPPluginAddress = "127.0.0.1:19601"
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"RACE":     {Name: "Race", Laps: 2},
	}
	s := New(cfg, []config.Entry{
		{Index: 0, GUID: "guid-a", DriverName: "Player", Model: "car_a"},
		{Index: 1, GUID: "guid-b", DriverName: "Other", Model: "car_b"},
	})
	s.blacklistPath = filepath.Join(t.TempDir(), "blacklist.txt")
	s.blacklist = make(map[string]struct{})
	s.blacklistOrder = nil
	car := s.cars["guid-a"]
	other := s.cars["guid-b"]
	car.Connected = true
	other.Connected = true
	f := &adminParityFixture{server: s, car: car, other: other}
	f.client = &TCPClient{Car: car, Admin: true, HandshakeDone: true, Send: func(packet []byte) error {
		f.sent = append(f.sent, append([]byte(nil), packet...))
		return nil
	}}
	s.RegisterClient(&TCPClient{Car: other, HandshakeDone: true})
	s.RegisterClient(f.client)
	return f
}

func (f *adminParityFixture) sendChat(t *testing.T, text string) {
	t.Helper()
	packet, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.server.HandleTCPMessage(f.client, packet); err != nil {
		t.Fatal(err)
	}
}

func makeAdminPluginPacket(t *testing.T, text string) []byte {
	t.Helper()
	w := protocol.NewWriter()
	_ = w.WriteByte(0xD1)
	if err := w.WriteStringW(text); err != nil {
		t.Fatal(err)
	}
	return w.Bytes()
}

func TestAdminLoginPrefixAndPasswordParsing(t *testing.T) {
	for _, test := range []struct {
		text     string
		admin    bool
		response string
	}{
		{text: "/administrator secret", admin: true, response: adminLoginResponse},
		{text: "/adminfoo secret", admin: true, response: adminLoginResponse},
		{text: "/admin secret", admin: true, response: adminLoginResponse},
		{text: "/admin wrong", response: adminRefusedResponse},
		{text: "/admin", response: adminRefusedResponse},
		{text: "/admin secret extra", response: adminRefusedResponse},
		{text: "/admin  secret", response: adminRefusedResponse},
		{text: "/admin\tsecret", response: adminRefusedResponse},
	} {
		f := newAdminParityFixture(t, 0)
		f.client.Admin = false
		f.sendChat(t, test.text)
		if f.client.Admin != test.admin {
			t.Errorf("%q admin = %t, want %t", test.text, f.client.Admin, test.admin)
		}
		if len(f.sent) == 0 {
			t.Errorf("%q produced no response", test.text)
			continue
		}
		if got := readLoopbackChat(t, f.sent[len(f.sent)-1]); got != test.response {
			t.Errorf("%q response = %q, want %q", test.text, got, test.response)
		}
	}
}

func TestAdminChatUsesPacketCarConnection(t *testing.T) {
	f := newAdminParityFixture(t, 0)
	var otherSent [][]byte
	otherClient := &TCPClient{Car: f.other, Send: func(packet []byte) error {
		otherSent = append(otherSent, append([]byte(nil), packet...))
		return nil
	}}
	f.server.RegisterClient(otherClient)
	f.client.Admin = true
	otherClient.Admin = false

	packet, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 1, Text: "/restart_session"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.server.HandleTCPMessage(f.client, packet); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) == 0 || readLoopbackChat(t, f.sent[len(f.sent)-1]) != notAdminResponse {
		t.Fatal("sender admin state was used instead of packet car connection")
	}
	if len(otherSent) != 0 {
		t.Fatal("command response was sent to the packet car connection")
	}

	f.client.Admin = false
	packet, err = protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 1, Text: "/admin secret"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.server.HandleTCPMessage(f.client, packet); err != nil {
		t.Fatal(err)
	}
	if !otherClient.Admin || f.client.Admin {
		t.Fatalf("admin state = sender %t, packet car %t", f.client.Admin, otherClient.Admin)
	}
	if len(f.sent) == 0 || readLoopbackChat(t, f.sent[len(f.sent)-1]) != adminLoginResponse {
		t.Fatal("login response was not sent to the sender")
	}
	if len(otherSent) != 0 {
		t.Fatal("login response was sent to the packet car connection")
	}
}

func TestAdminChatFromConnectionWithoutCar(t *testing.T) {
	f := newAdminParityFixture(t, 0)
	f.client.Admin = false
	var sent [][]byte
	sender := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	packet, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "/admin secret"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.server.HandleTCPMessage(sender, packet); err != nil {
		t.Fatal(err)
	}
	if !f.client.Admin {
		t.Fatal("packet car connection did not receive admin state")
	}
	if len(sent) != 1 || readLoopbackChat(t, sent[0]) != adminLoginResponse {
		t.Fatalf("sender response = %#v", sent)
	}
}

func readAdminPluginError(t *testing.T, packet []byte) string {
	t.Helper()
	parsed, err := protocol.NewPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ID != 0x3C {
		t.Fatalf("plugin error packet ID = %02x, want 3c", parsed.ID)
	}
	text, err := parsed.Reader.ReadStringW()
	if err != nil {
		t.Fatal(err)
	}
	if err := parsed.Finish(); err != nil {
		t.Fatal(err)
	}
	return text
}

func TestAdminHelpAuthorizationAndUnknownCommands(t *testing.T) {
	f := newAdminParityFixture(t, 0)
	f.client.Admin = false
	if got := f.server.onAdminCommand(f.client, "/help"); got != adminHelpResponse {
		t.Fatalf("public help = %q", got)
	}
	if got := f.server.onAdminCommand(f.client, "/restart_session"); got != notAdminResponse {
		t.Fatalf("unauthorized response = %q", got)
	}
	f.client.Admin = true
	for _, test := range []struct {
		input string
		want  string
	}{
		{input: "/client_list", want: "Command:/client_list not recognized"},
		{input: "/unknown", want: "Command:/unknown not recognized"},
		{input: "/helpful", want: adminHelpResponse},
	} {
		if got := f.server.onAdminCommand(f.client, test.input); got != test.want {
			t.Errorf("command %q response = %q, want %q", test.input, got, test.want)
		}
	}

	f.sendChat(t, "/client_list")
	if len(f.sent) == 0 {
		t.Fatal("TCP command produced no response")
	}
	if got := readLoopbackChat(t, f.sent[len(f.sent)-1]); got != "Command:/client_list not recognized" {
		t.Fatalf("TCP unknown response = %q", got)
	}
}

func TestAdminSessionAliasesAndStallGuard(t *testing.T) {
	for _, input := range []string{"/next_session", "/ksns"} {
		f := newAdminParityFixture(t, 0)
		if got := f.server.onAdminCommand(f.client, input); got != nextSessionResponse {
			t.Errorf("%s response = %q", input, got)
		}
	}
	for _, input := range []string{"/restart", "/restart_session", "/ksrs"} {
		f := newAdminParityFixture(t, 0)
		if got := f.server.onAdminCommand(f.client, input); got != restartSessionResponse {
			t.Errorf("%s response = %q", input, got)
		}
	}

	f := newAdminParityFixture(t, 0)
	current := f.server.CurrentSession().Index
	f.server.connectionInProcess = 1
	if got := f.server.onAdminCommand(f.client, "/next_session"); got != cantSkipSessionResponse {
		t.Fatalf("stalled next response = %q", got)
	}
	if got := f.server.onAdminCommand(f.client, "/restart"); got != cantRestartSessionResponse {
		t.Fatalf("stalled restart response = %q", got)
	}
	if got := f.server.CurrentSession().Index; got != current {
		t.Fatalf("stalled command changed session from %d to %d", current, got)
	}
}

func TestAdminKickAndBanResponses(t *testing.T) {
	for _, test := range []struct {
		command string
		want    string
		chat    string
		mode    byte
	}{
		{command: "/kick Other", want: "OK. Kicking Other", chat: "Other kicked from the server", mode: 1},
		{command: "/kick_id 1", want: "OK. Kicking Other", chat: "Other kicked from the server", mode: 1},
		{command: "/ban_id 1", want: "OK. Other BANNED", chat: "Other banned from the server", mode: 2},
	} {
		f := newAdminParityFixture(t, 1)
		got, ok, err := f.server.executeAdminCommandForClient(f.client, test.command)
		if err != nil || !ok || got != test.want {
			t.Errorf("%s = %q, %t, %v; want %q, true, nil", test.command, got, ok, err, test.want)
			continue
		}
		if len(f.sent) != 2 {
			t.Errorf("%s broadcast count = %d, want 2", test.command, len(f.sent))
			continue
		}
		if text := readLoopbackChat(t, f.sent[0]); text != test.chat {
			t.Errorf("%s chat = %q, want %q", test.command, text, test.chat)
		}
		if wantPacket := []byte{protocol.MsgKick, 1, test.mode}; !bytes.Equal(f.sent[1], wantPacket) {
			t.Errorf("%s kick packet = %x, want %x", test.command, f.sent[1], wantPacket)
		}
		if f.other.GUID != kickedGUIDMarker || !f.other.Connected {
			t.Errorf("%s changed car state unexpectedly: GUID=%q connected=%t", test.command, f.other.GUID, f.other.Connected)
		}
	}

	f := newAdminParityFixture(t, 0)
	if got, ok, err := f.server.executeAdminCommandForClient(f.client, "/kick Player"); err != nil || !ok || got != "OK. Kicking Player" {
		t.Fatalf("name self-kick = %q, %t, %v", got, ok, err)
	}
}

func TestAdminCommandValidationAndSelfTargeting(t *testing.T) {
	for _, test := range []struct {
		command string
		want    string
	}{
		{command: "/kick", want: "ERROR: Cannot find driver named /kick"},
		{command: "/kickfoo", want: "ERROR: Cannot find driver named /kickfoo"},
		{command: "/kick ", want: kickSyntaxResponse},
		{command: "/kick_id", want: kickIDSyntaxResponse},
		{command: "/kick_id nope", want: kickIDSyntaxResponse},
		{command: "/kick_id 0 extra", want: kickIDSyntaxResponse},
		{command: "/kick_id 2147483648", want: kickIDSyntaxResponse},
		{command: "/kick_id -2147483649", want: kickIDSyntaxResponse},
		{command: "/ban_id", want: banIDSyntaxResponse},
		{command: "/ban_id nope", want: banIDSyntaxResponse},
		{command: "/ban_id 2147483648", want: banIDSyntaxResponse},
		{command: "/ban_id -2147483649", want: banIDSyntaxResponse},
		{command: "/kick Missing", want: "ERROR: Cannot find driver named Missing"},
		{command: "/kick_id 99", want: "ERROR: Cannot find driver id 99"},
		{command: "/ban_id 99", want: "ERROR: Cannot find driver id 99"},
	} {
		f := newAdminParityFixture(t, 0)
		got, ok, err := f.server.executeAdminCommandForClient(f.client, test.command)
		if err != nil || ok || got != test.want {
			t.Errorf("%s = %q, %t, %v; want %q, false, nil", test.command, got, ok, err, test.want)
		}
	}

	for _, test := range []struct {
		command string
		want    string
	}{
		{command: "/kick_id 0", want: selfKickResponse},
		{command: "/ban_id 0", want: selfBanResponse},
	} {
		f := newAdminParityFixture(t, 0)
		got, ok, err := f.server.executeAdminCommandForClient(f.client, test.command)
		if err != nil || ok || got != test.want || len(f.sent) != 0 {
			t.Errorf("%s = %q, %t, %v, packets=%d", test.command, got, ok, err, len(f.sent))
		}
	}

	f := newAdminParityFixture(t, 0)
	got, ok, err := f.server.executeAdminCommandWithError("/kick_id 256")
	if err != nil || !ok || got != "OK. Kicking Player" || f.car.GUID != kickedGUIDMarker {
		t.Fatalf("byte-wrapped kick ID = %q, %t, %v, GUID=%q", got, ok, err, f.car.GUID)
	}
}

func TestAdminBlacklistModesAndReconnect(t *testing.T) {
	for mode := 0; mode <= 2; mode++ {
		f := newAdminParityFixture(t, mode)
		if _, ok, err := f.server.executeAdminCommandWithError("/kick_id 1"); err != nil || !ok {
			t.Fatalf("mode %d kick = %t, %v", mode, ok, err)
		}
		if got := f.server.isGuidBlacklisted("guid-b"); got != (mode != 0) {
			t.Errorf("mode %d blacklist lookup = %t", mode, got)
		}
		data, err := os.ReadFile(f.server.blacklistPath)
		if mode == 2 {
			if err != nil || string(data) != "guid-b\n" {
				t.Errorf("mode 2 blacklist file = %q, %v", data, err)
			}
		} else if err == nil && len(data) != 0 {
			t.Errorf("mode %d wrote blacklist file %q", mode, data)
		} else if err != nil && !os.IsNotExist(err) {
			t.Errorf("mode %d blacklist read = %v", mode, err)
		}

		client := &TCPClient{Send: func([]byte) error { return nil }}
		request, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{ClientVersion: protocol.ProtocolVersion, GUID: "guid-b"})
		if err != nil {
			t.Fatal(err)
		}
		err = f.server.HandleTCPMessage(client, request)
		if mode == 0 {
			if err != nil || client.Car == nil || client.Car.GUID != "guid-b" {
				t.Errorf("mode 0 reconnect = %v, car=%#v", err, client.Car)
			}
		} else if !errors.Is(err, ErrCarNotFound) {
			t.Errorf("mode %d reconnect error = %v, want ErrCarNotFound", mode, err)
		}
	}

	f := newAdminParityFixture(t, 0)
	if _, ok, err := f.server.executeAdminCommandWithError("/ban_id 1"); err != nil || !ok {
		t.Fatalf("ban = %t, %v", ok, err)
	}
	if !f.server.isGuidBlacklisted("guid-b") {
		t.Fatal("ban did not add the GUID to the blacklist")
	}
	data, err := os.ReadFile(f.server.blacklistPath)
	if err != nil || string(data) != "guid-b\n" {
		t.Fatalf("ban blacklist file = %q, %v", data, err)
	}
}

func TestAdminBoPUpdatesAndBroadcasts(t *testing.T) {
	f := newAdminParityFixture(t, 0)
	got, ok, err := f.server.executeAdminCommandWithError("/ballast 1 25.5")
	if err != nil || !ok || got != "OK, Ballast set to 25.5 Kg for Other" {
		t.Fatalf("ballast response = %q, %t, %v", got, ok, err)
	}
	if f.other.Ballast != 25.5 || len(f.sent) != 1 || f.sent[0][0] != protocol.MsgCarSettings {
		t.Fatalf("ballast state or packet = %f, %#v", f.other.Ballast, f.sent)
	}
	parsed, err := protocol.NewPacket(f.sent[0])
	if err != nil {
		t.Fatal(err)
	}
	settings, err := protocol.ReadCarSettingsMessage(parsed.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Entries) != 2 || settings.Entries[1].SessionID != 1 || settings.Entries[1].Ballast != 25.5 {
		t.Fatalf("ballast settings = %#v", settings.Entries)
	}

	f = newAdminParityFixture(t, 0)
	got, ok, err = f.server.executeAdminCommandWithError("/restrictor 1 80")
	if err != nil || !ok || got != "OK, Restrictor set to 80.0 for Other" {
		t.Fatalf("restrictor response = %q, %t, %v", got, ok, err)
	}
	if f.other.Restrictor != 80 || len(f.sent) != 1 || f.sent[0][0] != protocol.MsgCarSettings {
		t.Fatalf("restrictor state or packet = %f, %#v", f.other.Restrictor, f.sent)
	}

	f = newAdminParityFixture(t, 0)
	got, ok, err = f.server.executeAdminCommandWithError("/ballast 1 NaN")
	if err != nil || !ok || !math.IsNaN(float64(f.other.Ballast)) {
		t.Fatalf("NaN ballast = %q, %t, %v, value=%f", got, ok, err, f.other.Ballast)
	}
}

func TestAdminBoPValidation(t *testing.T) {
	for _, test := range []struct {
		command      string
		want         string
		disconnected bool
	}{
		{command: "/ballast", want: ballastSyntaxResponse},
		{command: "/ballast 1 nope", want: ballastSyntaxResponse},
		{command: "/ballast 2147483648 1", want: ballastSyntaxResponse},
		{command: "/ballast -2147483649 1", want: ballastSyntaxResponse},
		{command: "/ballast 1 1 extra", want: ballastSyntaxResponse},
		{command: "/ballast 1 -1", want: ballastNegativeResponse},
		{command: "/ballast 1 101", want: "ERROR: Ballasts cannot be higher than 100.000000Kg'"},
		{command: "/ballast 99 1", want: "ERROR: Cannot find car to add ballast"},
		{command: "/ballast 1 1", want: "ERROR: Cannot add ballast to disconnected car", disconnected: true},
		{command: "/restrictor", want: restrictorSyntaxResponse},
		{command: "/restrictor 1 nope", want: restrictorSyntaxResponse},
		{command: "/restrictor 2147483648 1", want: restrictorSyntaxResponse},
		{command: "/restrictor -2147483649 1", want: restrictorSyntaxResponse},
		{command: "/restrictor 1 -1", want: restrictorNegativeResponse},
		{command: "/restrictor 1 101", want: restrictorMaximumResponse},
		{command: "/restrictor 99 1", want: "ERROR: Cannot find car to add restrictor"},
		{command: "/restrictor 1 1", want: "ERROR: Cannot add restrictor to disconnected car", disconnected: true},
	} {
		f := newAdminParityFixture(t, 0)
		if test.disconnected {
			f.other.Connected = false
			f.other.Conn.HandshakeDone = false
		}
		got, ok, err := f.server.executeAdminCommandWithError(test.command)
		if err != nil || ok || got != test.want {
			t.Errorf("%s = %q, %t, %v; want %q, false, nil", test.command, got, ok, err, test.want)
		}
	}
}

func TestAdminBoPRequiresHandshake(t *testing.T) {
	f := newAdminParityFixture(t, 0)
	f.other.Conn.HandshakeDone = false
	got, ok, err := f.server.executeAdminCommandWithError("/ballast 1 25")
	if err != nil || ok || got != "ERROR: Cannot add ballast to disconnected car" {
		t.Fatalf("pre-handshake ballast = %q, %t, %v", got, ok, err)
	}
	if f.other.Ballast != 0 || len(f.sent) != 0 {
		t.Fatalf("pre-handshake ballast changed state or sent packets: %f, %#v", f.other.Ballast, f.sent)
	}

	f.other.Conn.HandshakeDone = true
	got, ok, err = f.server.executeAdminCommandWithError("/ballast 1 25")
	if err != nil || !ok || got != "OK, Ballast set to 25.0 Kg for Other" {
		t.Fatalf("post-handshake ballast = %q, %t, %v", got, ok, err)
	}
}

func TestAdminBallastUsesConfiguredMaximum(t *testing.T) {
	f := newAdminParityFixture(t, 0)
	f.server.mu.Lock()
	f.server.cfg.MaxBallastKG = 75.5
	f.server.mu.Unlock()
	got, ok, err := f.server.executeAdminCommandWithError("/ballast 1 75.5")
	if err != nil || !ok || got != "OK, Ballast set to 75.5 Kg for Other" {
		t.Fatalf("configured maximum ballast = %q, %t, %v", got, ok, err)
	}

	f = newAdminParityFixture(t, 0)
	f.server.mu.Lock()
	f.server.cfg.MaxBallastKG = 75.5
	f.server.mu.Unlock()
	got, ok, err = f.server.executeAdminCommandWithError("/ballast 1 75.6")
	if err != nil || ok || got != "ERROR: Ballasts cannot be higher than 75.500000Kg'" {
		t.Fatalf("excess ballast = %q, %t, %v", got, ok, err)
	}
}

func TestAdminPluginResponses(t *testing.T) {
	f := newAdminParityFixture(t, 0)
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 19601}
	for _, test := range []struct {
		command string
		want    string
	}{
		{command: "/unknown", want: "ADMIN COMMAND ERROR:Command:/unknown not recognized on call [/unknown]"},
		{command: "/kick_id 99", want: "ADMIN COMMAND ERROR:ERROR: Cannot find driver id 99 on call [/kick_id 99]"},
	} {
		responses, err := f.server.HandlePluginUDPPacket(addr, makeAdminPluginPacket(t, test.command))
		if err != nil || len(responses) != 1 {
			t.Fatalf("%s responses = %d, %v", test.command, len(responses), err)
		}
		if got := readAdminPluginError(t, responses[0]); got != test.want {
			t.Errorf("%s plugin error = %q, want %q", test.command, got, test.want)
		}
	}
	for _, command := range []string{"/help", "/next_session"} {
		responses, err := f.server.HandlePluginUDPPacket(addr, makeAdminPluginPacket(t, command))
		if err != nil || len(responses) != 0 {
			t.Errorf("%s plugin responses = %d, %v; want none", command, len(responses), err)
		}
	}
}
