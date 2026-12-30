package server

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"acserver/internal/protocol"
	"acserver/internal/testutil/acp"
)

// TestStrackerResultDifferential compares the result schema consumed by
// Stracker's JsonResults.racePositions. Timestamp and TotalTime are excluded
// because two independent server processes cannot have identical wall clocks.
func TestStrackerResultDifferential(t *testing.T) {
	originalBinary := os.Getenv("AC_ORIGINAL_BINARY")
	remakeBinary := os.Getenv("AC_REMAKE_BINARY")
	if originalBinary == "" || remakeBinary == "" {
		t.Skip("result differential test requires AC_ORIGINAL_BINARY and AC_REMAKE_BINARY")
	}
	original := runStrackerResultDifferential(t, originalBinary, filepath.Dir(originalBinary), false)
	remake := runStrackerResultDifferential(t, remakeBinary, filepath.Dir(originalBinary), false)
	original = normalizeStrackerResult(original)
	remake = normalizeStrackerResult(remake)
	if !reflect.DeepEqual(original, remake) {
		t.Errorf("result mismatch\noriginal: %#v\nremake: %#v", original, remake)
	}
}

func TestStrackerRaceResultDifferential(t *testing.T) {
	originalBinary := os.Getenv("AC_ORIGINAL_BINARY")
	remakeBinary := os.Getenv("AC_REMAKE_BINARY")
	if originalBinary == "" || remakeBinary == "" {
		t.Skip("race result differential test requires AC_ORIGINAL_BINARY and AC_REMAKE_BINARY")
	}
	original := runStrackerResultDifferential(t, originalBinary, filepath.Dir(originalBinary), true)
	remake := runStrackerResultDifferential(t, remakeBinary, filepath.Dir(originalBinary), true)
	original = normalizeStrackerResult(original)
	remake = normalizeStrackerResult(remake)
	if !reflect.DeepEqual(original, remake) {
		t.Errorf("race result mismatch\noriginal: %#v\nremake: %#v", original, remake)
	}
}

func runStrackerResultDifferential(t *testing.T, binary, assetRoot string, race bool) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	configPath, entryPath := pluginDifferentialFiles(t)
	if race {
		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(string(data), "LAPS=2", "LAPS=1", 1)
		text = strings.Replace(text, "WAIT_TIME=1", "WAIT_TIME=20", 1)
		if err := os.WriteFile(configPath, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	workDir := t.TempDir()
	for _, directory := range []string{"content", "system"} {
		source := filepath.Join(assetRoot, directory)
		if _, err := os.Stat(source); err != nil {
			continue
		}
		if err := os.Symlink(source, filepath.Join(workDir, directory)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(workDir, "results"), 0o755); err != nil {
		t.Fatal(err)
	}
	ports, err := acp.AllocatePluginPorts()
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: ports.PluginClient})
	if err != nil {
		t.Fatal(err)
	}
	defer plugin.Close()
	running, err := acp.StartServer(ctx, acp.ProcessSpec{
		Binary: binary, ConfigPath: configPath, EntryListPath: entryPath,
		EnablePlugin: true, WorkingDirectory: workDir,
	}, ports)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()
	_, _ = readPluginDifferentialPackets(plugin, 300*time.Millisecond)
	game, err := preparePluginGameClient(ctx, running, plugin, running.PluginLocalAddress)
	if err != nil {
		t.Fatal(err)
	}
	defer game.Close()
	if race {
		for i := 0; i < 2; i++ {
			if _, err := plugin.WriteToUDP([]byte{0xCF}, running.PluginLocalAddress); err != nil {
				t.Fatal(err)
			}
			time.Sleep(100 * time.Millisecond)
		}
		// The original enforces a 20-second minimum race wait. Both servers
		// are advanced to Race before the synthetic lap is sent.
		time.Sleep(21 * time.Second)
	}
	lap, err := protocol.MarshalLapCompletedClient(&protocol.LapCompletedClient{
		Timestamp: 1000, LapTime: 60000, Sectors: []uint32{10000, 20000, 30000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := game.SendTCP(lap); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := plugin.WriteToUDP([]byte{0xCF}, running.PluginLocalAddress); err != nil {
		t.Fatal(err)
	}

	var files []string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		files, err = filepath.Glob(filepath.Join(workDir, "results", "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(files) != 1 {
		t.Fatalf("result files = %v", files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func normalizeStrackerResult(result map[string]any) map[string]any {
	if laps, ok := result["Laps"].([]any); ok {
		for _, item := range laps {
			if lap, ok := item.(map[string]any); ok {
				delete(lap, "Timestamp")
			}
		}
	}
	if rows, ok := result["Result"].([]any); ok {
		for _, item := range rows {
			if row, ok := item.(map[string]any); ok {
				delete(row, "TotalTime")
			}
		}
	}
	return result
}
