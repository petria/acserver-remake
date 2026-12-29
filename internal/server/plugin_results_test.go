package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acserver/internal/protocol"
)

func TestLapCompletedIsRelayedToPlugin(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	if len(*pluginPackets) != 1 {
		t.Fatalf("plugin lap packets = %d, want 1", len(*pluginPackets))
	}
	packet, err := protocol.NewPacket((*pluginPackets)[0])
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != protocol.MsgLapCompleted {
		t.Fatalf("plugin lap ID = %x", packet.ID)
	}
	lap, err := protocol.ReadLapCompletedServer(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
	if lap.SessionID != 0 || lap.LapTime != 60000 || len(lap.Entries) != 2 {
		t.Fatalf("plugin lap = %#v", lap)
	}
}

func TestNextSessionSendsEndSessionBeforeNewSession(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	*pluginPackets = nil

	fixture.server.NextSession()
	if len(*pluginPackets) != 2 {
		t.Fatalf("transition plugin packets = %d, want 2", len(*pluginPackets))
	}
	if (*pluginPackets)[0][0] != protocol.MsgEndSession || (*pluginPackets)[1][0] != 0x32 {
		t.Fatalf("transition packet order = %x %x", (*pluginPackets)[0][0], (*pluginPackets)[1][0])
	}
	packet, err := protocol.NewPacket((*pluginPackets)[0])
	if err != nil {
		t.Fatal(err)
	}
	filename, err := protocol.ReadEndSession(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
	if filepath.IsAbs(filename) || strings.Contains(filename, "\\") {
		t.Fatalf("EndSession filename is not relative with forward slashes: %q", filename)
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workingDirectory, filename)); err != nil {
		t.Fatalf("EndSession filename does not resolve to saved result %q: %v", filename, err)
	}
}

func TestSetSessionIndexSendsEndSession(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	*pluginPackets = nil
	if err := fixture.server.SetSessionIndex(1); err != nil {
		t.Fatal(err)
	}
	if len(*pluginPackets) != 2 || (*pluginPackets)[0][0] != protocol.MsgEndSession || (*pluginPackets)[1][0] != 0x32 {
		t.Fatalf("SetSessionIndex plugin packets = %#v", *pluginPackets)
	}
}

func TestSessionTransitionSuppressesEndSessionOnWriteFailure(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	fixture.server.resultsDir = filepath.Join(t.TempDir(), "missing")
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	*pluginPackets = nil

	fixture.server.NextSession()
	if len(*pluginPackets) != 1 || (*pluginPackets)[0][0] != 0x32 {
		t.Fatalf("failed write plugin packets = %#v", *pluginPackets)
	}
}

func TestZeroLapSessionDoesNotSendEndSession(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	*pluginPackets = nil
	fixture.server.NextSession()
	if len(*pluginPackets) != 1 || (*pluginPackets)[0][0] != 0x32 {
		t.Fatalf("zero-lap transition plugin packets = %#v", *pluginPackets)
	}
}
