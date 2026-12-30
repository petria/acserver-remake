package server

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"acserver/internal/protocol"
	"acserver/internal/testutil/acp"
)

func TestStrackerMultiClientRestartDifferential(t *testing.T) {
	originalBinary := os.Getenv("AC_ORIGINAL_BINARY")
	remakeBinary := os.Getenv("AC_REMAKE_BINARY")
	if originalBinary == "" || remakeBinary == "" {
		t.Skip("session differential test requires AC_ORIGINAL_BINARY and AC_REMAKE_BINARY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	configPath, entryPath := pluginDifferentialFiles(t)
	original, originalPlugin, err := startPluginDifferentialServer(ctx, originalBinary, configPath, entryPath)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	defer originalPlugin.Close()
	remake, remakePlugin, err := startPluginDifferentialServer(ctx, remakeBinary, configPath, entryPath)
	if err != nil {
		t.Fatal(err)
	}
	defer remake.Close()
	defer remakePlugin.Close()

	originalGames := make([]*acp.Client, 2)
	remakeGames := make([]*acp.Client, 2)
	for i := 0; i < 2; i++ {
		originalGames[i], err = preparePluginGameClientAt(ctx, original, originalPlugin, original.PluginLocalAddress, i)
		if err != nil {
			t.Fatalf("prepare original client %d: %v", i, err)
		}
		defer originalGames[i].Close()
		remakeGames[i], err = preparePluginGameClientAt(ctx, remake, remakePlugin, remake.PluginLocalAddress, i)
		if err != nil {
			t.Fatalf("prepare remake client %d: %v", i, err)
		}
		defer remakeGames[i].Close()
	}
	for _, client := range append(originalGames, remakeGames...) {
		_ = readStrackerTCPForDuration(client, 100*time.Millisecond)
	}
	_, _ = readPluginDifferentialPackets(originalPlugin, 200*time.Millisecond)
	_, _ = readPluginDifferentialPackets(remakePlugin, 200*time.Millisecond)

	lap, err := protocol.MarshalLapCompletedClient(&protocol.LapCompletedClient{Timestamp: 1000, LapTime: 60000})
	if err != nil {
		t.Fatal(err)
	}
	if err := originalGames[0].SendTCP(lap); err != nil {
		t.Fatal(err)
	}
	if err := remakeGames[0].SendTCP(lap); err != nil {
		t.Fatal(err)
	}
	for _, client := range append(originalGames, remakeGames...) {
		_ = readStrackerTCPForDuration(client, 100*time.Millisecond)
	}
	_, _ = readPluginDifferentialPackets(originalPlugin, 100*time.Millisecond)
	_, _ = readPluginDifferentialPackets(remakePlugin, 100*time.Millisecond)

	command := pluginSDKPacket(0xD1, pluginSDKStringW("/restart_session"))
	if _, err := originalPlugin.WriteToUDP(command, original.PluginLocalAddress); err != nil {
		t.Fatal(err)
	}
	if _, err := remakePlugin.WriteToUDP(command, remake.PluginLocalAddress); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		originalPackets := readStrackerTCPForDuration(originalGames[i], 400*time.Millisecond)
		remakePackets := readStrackerTCPForDuration(remakeGames[i], 400*time.Millisecond)
		if !reflect.DeepEqual(strackerTCPIDs(originalPackets), strackerTCPIDs(remakePackets)) {
			t.Errorf("client %d restart TCP IDs original=%v remake=%v", i, strackerTCPIDs(originalPackets), strackerTCPIDs(remakePackets))
		}
	}
	originalNotifications, err := readPluginDifferentialPackets(originalPlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	remakeNotifications, err := readPluginDifferentialPackets(remakePlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "multi-client restart new session", pluginPacketsWithID(originalNotifications, 0x32), pluginPacketsWithID(remakeNotifications, 0x32))
	if len(pluginPacketsWithID(originalNotifications, protocol.MsgEndSession)) != 0 || len(pluginPacketsWithID(remakeNotifications, protocol.MsgEndSession)) != 0 {
		t.Error("restart emitted an end-session notification")
	}
}

func readStrackerTCPForDuration(client *acp.Client, duration time.Duration) [][]byte {
	deadline := time.Now().Add(duration)
	var packets [][]byte
	for time.Now().Before(deadline) {
		packet, err := client.ReadTCP(time.Until(deadline))
		if err != nil {
			return packets
		}
		packets = append(packets, packet)
	}
	return packets
}

func strackerTCPIDs(packets [][]byte) []byte {
	ids := make([]byte, 0, len(packets))
	for _, packet := range packets {
		if len(packet) > 0 && (packet[0] == protocol.MsgNewSession || packet[0] == protocol.MsgWeather || packet[0] == protocol.MsgChat) {
			ids = append(ids, packet[0])
		}
	}
	return ids
}
