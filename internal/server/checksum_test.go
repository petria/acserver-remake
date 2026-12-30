package server

import (
	"bytes"
	"crypto/md5"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

type checksumPacketCapture struct {
	packets [][]byte
}

func (c *checksumPacketCapture) send(packet []byte) error {
	c.packets = append(c.packets, append([]byte(nil), packet...))
	return nil
}

type checksumFixture struct {
	server          *Server
	car             *Car
	sender          *TCPClient
	receiver        *TCPClient
	senderPackets   *checksumPacketCapture
	receiverPackets *checksumPacketCapture
	fileSums        [3][16]byte
	carSum          [16]byte
}

func newChecksumFixture(t *testing.T) *checksumFixture {
	t.Helper()
	s := New(config.DefaultConfig(), nil)
	fixture := &checksumFixture{
		server:          s,
		car:             &Car{SessionID: 7, GUID: "guid-a", Model: "car_a", Name: "Player"},
		senderPackets:   &checksumPacketCapture{},
		receiverPackets: &checksumPacketCapture{},
	}
	s.checksums = nil
	for i := range fixture.fileSums {
		fixture.fileSums[i][0] = byte(i + 1)
		s.checksums = append(s.checksums, checksumDefinition{Path: string(rune('a' + i)), MD5: fixture.fileSums[i]})
	}
	fixture.carSum[0] = 4
	s.carChecksums = map[string][]byte{"car_a": append([]byte(nil), fixture.carSum[:]...)}
	receiverCar := &Car{SessionID: 8, GUID: "guid-b", Model: "car_b", Name: "Other"}
	s.cars[fixture.car.GUID] = fixture.car
	s.cars[receiverCar.GUID] = receiverCar
	fixture.sender = &TCPClient{Car: fixture.car, HandshakeDone: true, Send: fixture.senderPackets.send}
	fixture.receiver = &TCPClient{Car: receiverCar, HandshakeDone: true, Send: fixture.receiverPackets.send}
	s.RegisterClient(fixture.sender)
	s.RegisterClient(fixture.receiver)
	return fixture
}

func (f *checksumFixture) payload() []byte {
	payload := []byte{0x44}
	for _, sum := range f.fileSums {
		payload = append(payload, sum[:]...)
	}
	return append(payload, f.carSum[:]...)
}

func requireChecksumChat(t *testing.T, packet []byte) {
	t.Helper()
	parsed, err := protocol.NewPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ID != protocol.MsgChat {
		t.Fatalf("packet ID = %x, want chat", parsed.ID)
	}
	message, err := protocol.ReadChatMessage(parsed.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if message.SessionID != 0xFF || message.Text != "Player checksum mismatch. Kicked" {
		t.Fatalf("chat = %#v", message)
	}
}

func TestChecksumAcceptsExpectedHashes(t *testing.T) {
	fixture := newChecksumFixture(t)
	if err := fixture.server.HandleTCPMessage(fixture.sender, fixture.payload()); err != nil {
		t.Fatal(err)
	}
	if !fixture.car.ChecksumsReceived || len(fixture.car.Checksums) != 4 {
		t.Fatalf("checksum state = %#v", fixture.car)
	}
	if len(fixture.senderPackets.packets) != 0 || len(fixture.receiverPackets.packets) != 0 {
		t.Fatalf("valid checksum sent packets: sender=%d receiver=%d", len(fixture.senderPackets.packets), len(fixture.receiverPackets.packets))
	}
}

func TestChecksumMismatchAtEveryPosition(t *testing.T) {
	for position := 0; position < 4; position++ {
		t.Run(string(rune('0'+position)), func(t *testing.T) {
			fixture := newChecksumFixture(t)
			payload := fixture.payload()
			payload[1+position*16] ^= 0xFF
			if err := fixture.server.HandleTCPMessage(fixture.sender, payload); err != nil {
				t.Fatal(err)
			}
			if len(fixture.senderPackets.packets) != 2 {
				t.Fatalf("sender packets = %d, want chat and kick", len(fixture.senderPackets.packets))
			}
			requireChecksumChat(t, fixture.senderPackets.packets[0])
			if !bytes.Equal(fixture.senderPackets.packets[1], []byte{protocol.MsgKick, 7, 3}) {
				t.Fatalf("kick = %x", fixture.senderPackets.packets[1])
			}
			if len(fixture.receiverPackets.packets) != 1 {
				t.Fatalf("receiver packets = %d, want one chat", len(fixture.receiverPackets.packets))
			}
			requireChecksumChat(t, fixture.receiverPackets.packets[0])
		})
	}
}

func TestChecksumRepeatsWarningAndKickForEveryMismatch(t *testing.T) {
	fixture := newChecksumFixture(t)
	payload := fixture.payload()
	for i := 0; i < 4; i++ {
		payload[1+i*16] ^= 0xFF
	}
	if err := fixture.server.HandleTCPMessage(fixture.sender, payload); err != nil {
		t.Fatal(err)
	}
	if len(fixture.senderPackets.packets) != 8 || len(fixture.receiverPackets.packets) != 4 {
		t.Fatalf("packets = sender %d receiver %d, want 8 and 4", len(fixture.senderPackets.packets), len(fixture.receiverPackets.packets))
	}
	for i := 0; i < 4; i++ {
		requireChecksumChat(t, fixture.senderPackets.packets[i*2])
		if !bytes.Equal(fixture.senderPackets.packets[i*2+1], []byte{protocol.MsgKick, 7, 3}) {
			t.Fatalf("kick %d = %x", i, fixture.senderPackets.packets[i*2+1])
		}
		requireChecksumChat(t, fixture.receiverPackets.packets[i])
	}
}

func TestChecksumRejectsWrongLengthsWithoutResponse(t *testing.T) {
	for _, count := range []int{0, 1, 2, 3, 5} {
		t.Run(string(rune('0'+count)), func(t *testing.T) {
			fixture := newChecksumFixture(t)
			payload := make([]byte, 1+count*16)
			payload[0] = 0x44
			if err := fixture.server.HandleTCPMessage(fixture.sender, payload); err == nil {
				t.Fatal("expected wrong-length error")
			}
			if fixture.car.ChecksumsReceived {
				t.Fatal("wrong-length payload was marked received")
			}
			if len(fixture.senderPackets.packets) != 0 || len(fixture.receiverPackets.packets) != 0 {
				t.Fatal("wrong-length payload produced a network response")
			}
		})
	}
}

func TestChecksumMismatchWithoutConnectionDoesNotKick(t *testing.T) {
	fixture := newChecksumFixture(t)
	fixture.car.Conn = nil
	payload := fixture.payload()
	payload[1] ^= 0xFF
	if err := fixture.server.HandleTCPMessage(fixture.sender, payload); err != nil {
		t.Fatal(err)
	}
	if len(fixture.senderPackets.packets) != 0 || len(fixture.receiverPackets.packets) != 1 {
		t.Fatalf("packets = sender %d receiver %d, want no sender packet and one receiver chat", len(fixture.senderPackets.packets), len(fixture.receiverPackets.packets))
	}
	requireChecksumChat(t, fixture.receiverPackets.packets[0])
}

func TestChecksumSendFailureDoesNotStopValidation(t *testing.T) {
	fixture := newChecksumFixture(t)
	fixture.sender.Send = func([]byte) error { return errors.New("disconnected") }
	payload := fixture.payload()
	payload[1] ^= 0xFF
	payload[1+3*16] ^= 0xFF
	if err := fixture.server.HandleTCPMessage(fixture.sender, payload); err != nil {
		t.Fatal(err)
	}
	if len(fixture.receiverPackets.packets) != 2 {
		t.Fatalf("receiver chat packets = %d, want 2", len(fixture.receiverPackets.packets))
	}
}

func writeChecksumTestFile(t *testing.T, root, logicalPath, contents string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(logicalPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func changeChecksumTestDirectory(t *testing.T, directory string) {
	t.Helper()
	oldDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(directory); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldDirectory) })
}

func TestChecksumInitializationDiscoversFiles(t *testing.T) {
	root := t.TempDir()
	changeChecksumTestDirectory(t, root)
	writeChecksumTestFile(t, root, "system/data/surfaces.ini", "system")
	writeChecksumTestFile(t, root, "content/tracks/test/data/surfaces.ini", "track")
	writeChecksumTestFile(t, root, "content/tracks/test/track.kn5", "kn5")
	writeChecksumTestFile(t, root, "content/tracks/test/models.ini", "models")
	writeChecksumTestFile(t, root, "content/cars/car_a/data.acd", "acd")
	cfg := config.DefaultConfig()
	cfg.Track = "test"
	cfg.Cars = `["car_a"]`
	s := New(cfg, nil)
	wantPaths := []string{
		"system/data/surfaces.ini",
		"content/tracks/test/data/surfaces.ini",
		"content/tracks/test/track.kn5",
		"content/tracks/test/models.ini",
	}
	if len(s.checksums) != len(wantPaths) {
		t.Fatalf("checksum definitions = %#v", s.checksums)
	}
	for i, path := range wantPaths {
		if s.checksums[i].Path != path {
			t.Fatalf("path %d = %q, want %q", i, s.checksums[i].Path, path)
		}
		contents, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		want := md5.Sum(contents)
		if s.checksums[i].MD5 != want {
			t.Fatalf("MD5 %d = %x, want %x", i, s.checksums[i].MD5, want)
		}
	}
	wantCar := md5.Sum([]byte("acd"))
	if !bytes.Equal(s.carChecksums["car_a"], wantCar[:]) {
		t.Fatalf("car checksum = %x, want %x", s.carChecksums["car_a"], wantCar)
	}
}

func TestChecksumFolderUsesLowercaseNames(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("A"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "b.txt"), []byte("B"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := md5Folder(folder)
	if err != nil {
		t.Fatal(err)
	}
	want := md5.Sum([]byte("AB"))
	if sum != want {
		t.Fatalf("folder MD5 = %x, want %x", sum, want)
	}
	if err := os.Rename(filepath.Join(folder, "b.txt"), filepath.Join(folder, "B.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := md5Folder(folder); err == nil {
		t.Fatal("expected uppercase-only filename to fail the original lowercase read")
	}
}

func TestChecksumMissingAssetsDisableFileChecks(t *testing.T) {
	root := t.TempDir()
	changeChecksumTestDirectory(t, root)
	cfg := config.DefaultConfig()
	cfg.Track = "missing"
	cfg.Cars = "missing_car"
	s := New(cfg, nil)
	if len(s.checksums) != 0 || len(s.carChecksums) != 0 {
		t.Fatalf("missing asset state = %#v %#v", s.checksums, s.carChecksums)
	}
	car := &Car{SessionID: 2, Model: "missing_car", Name: "Player"}
	capture := &checksumPacketCapture{}
	client := &TCPClient{Car: car, Send: capture.send}
	s.RegisterClient(client)
	payload := append([]byte{0x44}, make([]byte, 16)...)
	if err := s.HandleTCPMessage(client, payload); err != nil {
		t.Fatal(err)
	}
	if len(capture.packets) != 0 {
		t.Fatalf("missing car checksum produced packets = %x", capture.packets)
	}
	tooLong := append([]byte{0x44}, make([]byte, 4*16)...)
	if err := s.HandleTCPMessage(client, tooLong); err == nil {
		t.Fatal("expected wrong-length error with no file checksums")
	}
}
