package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"acserver/internal/protocol"
	"acserver/internal/testutil/acp"
)

const pluginDifferentialConfig = `[SERVER]
NAME=UDP Differential
CARS=bmw_m3_e30
CONFIG_TRACK=
TRACK=magione
SUN_ANGLE=48
PASSWORD=
ADMIN_PASSWORD=test-admin
UDP_PORT=0
TCP_PORT=0
HTTP_PORT=0
PICKUP_MODE_ENABLED=1
LOOP_MODE=1
SLEEP_TIME=1
CLIENT_SEND_INTERVAL_HZ=18
RACE_OVER_TIME=180
MAX_CLIENTS=2
REGISTER_TO_LOBBY=0
UDP_PLUGIN_LOCAL_PORT=0
UDP_PLUGIN_ADDRESS=
BLACKLIST_MODE=1

[PRACTICE]
NAME=Practice
TIME=10
IS_OPEN=1

[QUALIFY]
NAME=Qualify
TIME=10
IS_OPEN=1

[RACE]
NAME=Race
LAPS=2
WAIT_TIME=1
IS_OPEN=1

[DYNAMIC_TRACK]
SESSION_START=0
RANDOMNESS=0
SESSION_TRANSFER=0
LAP_GAIN=0

[WEATHER_0]
GRAPHICS=3_clear
BASE_TEMPERATURE_AMBIENT=18
BASE_TEMPERATURE_ROAD=6
VARIATION_AMBIENT=0
VARIATION_ROAD=0
`

const pluginDifferentialEntries = `[CAR_0]
MODEL=bmw_m3_e30
SKIN=alpine_white_I
SPECTATOR_MODE=0
DRIVERNAME=
TEAM=
GUID=
BALLAST=0
RESTRICTOR=0

[CAR_1]
MODEL=bmw_m3_e30
SKIN=Brilliant_red
SPECTATOR_MODE=0
DRIVERNAME=
TEAM=
GUID=
BALLAST=0
RESTRICTOR=0
`

func pluginSDKPacket(id byte, parts ...[]byte) []byte {
	packet := []byte{id}
	for _, part := range parts {
		packet = append(packet, part...)
	}
	return packet
}

func pluginSDKStringW(value string) []byte {
	writer := protocol.NewWriter()
	if err := writer.WriteStringW(value); err != nil {
		panic(err)
	}
	return writer.Bytes()
}

func pluginSDKUint16(value uint16) []byte {
	writer := protocol.NewWriter()
	writer.WriteUint16(value)
	return writer.Bytes()
}

func pluginSDKInt16(value int16) []byte {
	writer := protocol.NewWriter()
	writer.WriteInt16(value)
	return writer.Bytes()
}

func pluginSDKUint32(value uint32) []byte {
	writer := protocol.NewWriter()
	writer.WriteUint32(value)
	return writer.Bytes()
}

func pluginSDKPadded(packet []byte, size int) []byte {
	if len(packet) >= size {
		return append([]byte(nil), packet...)
	}
	padded := make([]byte, size)
	copy(padded, packet)
	return padded
}

func pluginSessionSnapshot(data []byte) (string, error) {
	packet, err := protocol.NewPacket(data)
	if err != nil {
		return "", err
	}
	reader := packet.Reader
	version, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	index, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	current, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	count, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	serverName, err := reader.ReadStringW()
	if err != nil {
		return "", err
	}
	track, err := reader.ReadString()
	if err != nil {
		return "", err
	}
	trackConfig, err := reader.ReadString()
	if err != nil {
		return "", err
	}
	name, err := reader.ReadString()
	if err != nil {
		return "", err
	}
	sessionType, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	sessionTime, err := reader.ReadUint16()
	if err != nil {
		return "", err
	}
	laps, err := reader.ReadUint16()
	if err != nil {
		return "", err
	}
	waitTime, err := reader.ReadUint16()
	if err != nil {
		return "", err
	}
	ambient, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	road, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	weather, err := reader.ReadString()
	if err != nil {
		return "", err
	}
	if _, err := reader.ReadInt32(); err != nil {
		return "", err
	}
	if err := packet.Finish(); err != nil {
		return "", err
	}
	return fmt.Sprintf("%02x/%d/%d/%d/%d/%q/%q/%q/%q/%d/%d/%d/%d/%d/%d/%q", data[0], version, index, current, count, serverName, track, trackConfig, name, sessionType, sessionTime, laps, waitTime, ambient, road, weather), nil
}

func pluginPacketSnapshot(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("empty plugin packet")
	}
	if data[0] == pluginNewSession || data[0] == pluginSessionInfo {
		return pluginSessionSnapshot(data)
	}
	return hex.EncodeToString(data), nil
}

func readPluginDifferentialPackets(conn *net.UDPConn, duration time.Duration) ([][]byte, error) {
	deadline := time.Now().Add(duration)
	var packets [][]byte
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return packets, nil
		}
		if err := conn.SetReadDeadline(deadline); err != nil {
			return nil, err
		}
		buffer := make([]byte, 64*1024)
		n, _, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if networkError, ok := err.(net.Error); ok && networkError.Timeout() {
				return packets, nil
			}
			return nil, err
		}
		packets = append(packets, append([]byte(nil), buffer[:n]...))
	}
}

type pluginDifferentialReadResult struct {
	packets [][]byte
	err     error
}

func readPluginDifferentialPair(first, second *net.UDPConn, duration time.Duration) ([][]byte, [][]byte, error) {
	firstResult := make(chan pluginDifferentialReadResult, 1)
	secondResult := make(chan pluginDifferentialReadResult, 1)
	go func() {
		packets, err := readPluginDifferentialPackets(first, duration)
		firstResult <- pluginDifferentialReadResult{packets: packets, err: err}
	}()
	go func() {
		packets, err := readPluginDifferentialPackets(second, duration)
		secondResult <- pluginDifferentialReadResult{packets: packets, err: err}
	}()
	firstRead := <-firstResult
	secondRead := <-secondResult
	if firstRead.err != nil {
		return nil, nil, firstRead.err
	}
	if secondRead.err != nil {
		return nil, nil, secondRead.err
	}
	return firstRead.packets, secondRead.packets, nil
}

func pluginDifferentialSnapshots(packets [][]byte) ([]string, error) {
	snapshots := make([]string, 0, len(packets))
	for _, packet := range packets {
		snapshot, err := pluginPacketSnapshot(packet)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, nil
}

func comparePluginDifferentialPackets(t *testing.T, name string, original, remake [][]byte) {
	t.Helper()
	originalSnapshots, err := pluginDifferentialSnapshots(original)
	if err != nil {
		t.Fatalf("%s original snapshot: %v", name, err)
	}
	remakeSnapshots, err := pluginDifferentialSnapshots(remake)
	if err != nil {
		t.Fatalf("%s remake snapshot: %v", name, err)
	}
	if fmt.Sprint(originalSnapshots) != fmt.Sprint(remakeSnapshots) {
		t.Errorf("%s mismatch\noriginal: %s\nremake:  %s", name, fmt.Sprint(originalSnapshots), fmt.Sprint(remakeSnapshots))
	}
}

func comparePluginRealtimeDifferentialPackets(t *testing.T, name string, original, remake [][]byte) {
	t.Helper()
	originalSnapshots, err := pluginDifferentialSnapshots(original)
	if err != nil {
		t.Fatalf("%s original snapshot: %v", name, err)
	}
	remakeSnapshots, err := pluginDifferentialSnapshots(remake)
	if err != nil {
		t.Fatalf("%s remake snapshot: %v", name, err)
	}
	if len(originalSnapshots) == 0 || len(remakeSnapshots) == 0 {
		t.Errorf("%s missing realtime packets: original=%d remake=%d", name, len(originalSnapshots), len(remakeSnapshots))
		return
	}
	for i := 0; i < len(originalSnapshots) && i < len(remakeSnapshots); i++ {
		if originalSnapshots[i] != remakeSnapshots[i] {
			t.Errorf("%s payload mismatch at %d\noriginal: %s\nremake:  %s", name, i, originalSnapshots[i], remakeSnapshots[i])
		}
	}
	difference := len(originalSnapshots) - len(remakeSnapshots)
	if difference < 0 {
		difference = -difference
	}
	if difference > 2 {
		t.Errorf("%s cadence mismatch: original=%d remake=%d", name, len(originalSnapshots), len(remakeSnapshots))
	}
}

func exchangePluginDifferential(conn *net.UDPConn, address *net.UDPAddr, payload []byte) ([][]byte, error) {
	if _, err := conn.WriteToUDP(payload, address); err != nil {
		return nil, err
	}
	return readPluginDifferentialPackets(conn, 350*time.Millisecond)
}

func readPluginGameTCPUntil(client *acp.Client, id byte) ([]byte, error) {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := client.ReadTCP(time.Until(deadline))
		if err != nil {
			return nil, err
		}
		if len(payload) > 0 && payload[0] == id {
			return payload, nil
		}
	}
	return nil, fmt.Errorf("TCP packet 0x%02X was not received", id)
}

func readPluginGameUDPUntil(client *acp.Client, id byte) ([]byte, error) {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := client.ReadUDP(time.Until(deadline))
		if err != nil {
			return nil, err
		}
		if len(payload) > 0 && payload[0] == id {
			return payload, nil
		}
	}
	return nil, fmt.Errorf("UDP packet 0x%02X was not received", id)
}

func answerPluginGamePing(client *acp.Client) error {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := client.ReadUDP(time.Until(deadline))
		if err != nil {
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil || packet.ID != protocol.MsgPing {
			continue
		}
		ping, err := protocol.ReadPingMessage(packet.Reader)
		if err != nil {
			return err
		}
		response, err := protocol.MarshalTimeSyncMessage(&protocol.TimeSyncMessage{ServerTime: ping.Time, ClientTime: 123456})
		if err != nil {
			return err
		}
		return client.SendUDP(response)
	}
	return fmt.Errorf("ping was not received")
}

func preparePluginGameClient(ctx context.Context, running *acp.RunningServer, pluginConn *net.UDPConn, pluginAddress *net.UDPAddr) (*acp.Client, error) {
	return preparePluginGameClientAt(ctx, running, pluginConn, pluginAddress, 0)
}

func preparePluginGameClientAt(ctx context.Context, running *acp.RunningServer, pluginConn *net.UDPConn, pluginAddress *net.UDPAddr, index int) (*acp.Client, error) {
	client, err := acp.DialContext(ctx, running.TCPAddress, running.UDPAddress)
	if err != nil {
		return nil, err
	}
	request, err := protocol.MarshalConnectionRequest(acp.DefaultConnectionRequest(index))
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	if err := client.SendTCP(request); err != nil {
		_ = client.Close()
		return nil, err
	}
	response, err := client.ReadTCP(2 * time.Second)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	if len(response) == 0 || (response[0] != protocol.MsgHandshake && response[0] != protocol.MsgConnectionAccepted) {
		_ = client.Close()
		return nil, fmt.Errorf("unexpected connection response %x", response)
	}
	for start := 0; start < 256; start += 10 {
		if err := client.SendTCP([]byte{0x3F, byte(start)}); err != nil {
			_ = client.Close()
			return nil, err
		}
		response, err := readPluginGameTCPUntil(client, 0x40)
		if err != nil {
			_ = client.Close()
			return nil, err
		}
		if len(response) < 3 {
			_ = client.Close()
			return nil, fmt.Errorf("invalid car list response")
		}
		if int(response[2]) < 10 {
			break
		}
	}
	p2p, err := protocol.MarshalP2PMessage(&protocol.P2PMessage{Count: 0xFFFF})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	if err := client.SendTCP(p2p); err != nil {
		_ = client.Close()
		return nil, err
	}
	if _, err := readPluginGameTCPUntil(client, protocol.MsgP2P); err != nil {
		_ = client.Close()
		return nil, err
	}
	zeroP2P, err := protocol.MarshalP2PMessage(&protocol.P2PMessage{})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	tyre, err := protocol.MarshalTyreCompoundMessage(&protocol.TyreCompoundMessage{Compound: "SV"})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	if err := client.SendTCPBatch(tyre, zeroP2P); err != nil {
		_ = client.Close()
		return nil, err
	}
	if err := client.SendUDP([]byte{0x4E, byte(index)}); err != nil {
		_ = client.Close()
		return nil, err
	}
	if _, err := readPluginGameUDPUntil(client, 0x4E); err != nil {
		_ = client.Close()
		return nil, err
	}
	if _, err := pluginConn.WriteToUDP(pluginSDKPacket(0xC8, pluginSDKUint16(50)), pluginAddress); err != nil {
		_ = client.Close()
		return nil, err
	}
	update := acp.DefaultCarUpdate(byte(index))
	updatePacket, err := protocol.MarshalCarUpdate(&update)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	if err := client.SendUDP(updatePacket); err != nil {
		_ = client.Close()
		return nil, err
	}
	if err := answerPluginGamePing(client); err != nil {
		_ = client.Close()
		return nil, err
	}
	return client, nil
}

func pluginPacketsWithID(packets [][]byte, id byte) [][]byte {
	filtered := make([][]byte, 0)
	for _, packet := range packets {
		if len(packet) > 0 && packet[0] == id {
			filtered = append(filtered, packet)
		}
	}
	return filtered
}

func startPluginDifferentialServer(ctx context.Context, binary, configPath, entryPath string) (*acp.RunningServer, *net.UDPConn, error) {
	ports, err := acp.AllocatePluginPorts()
	if err != nil {
		return nil, nil, err
	}
	pluginConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: ports.PluginClient})
	if err != nil {
		return nil, nil, err
	}
	running, err := acp.StartServer(ctx, acp.ProcessSpec{
		Binary:        binary,
		ConfigPath:    configPath,
		EntryListPath: entryPath,
		EnablePlugin:  true,
	}, ports)
	if err != nil {
		_ = pluginConn.Close()
		return nil, nil, err
	}
	return running, pluginConn, nil
}

func pluginDifferentialFiles(t *testing.T) (string, string) {
	t.Helper()
	directory := t.TempDir()
	configPath := filepath.Join(directory, "server_cfg.ini")
	entryPath := filepath.Join(directory, "entry_list.ini")
	if err := os.WriteFile(configPath, []byte(pluginDifferentialConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entryPath, []byte(pluginDifferentialEntries), 0o600); err != nil {
		t.Fatal(err)
	}
	return configPath, entryPath
}

func TestPluginDifferential(t *testing.T) {
	originalBinary := os.Getenv("AC_ORIGINAL_BINARY")
	remakeBinary := os.Getenv("AC_REMAKE_BINARY")
	if originalBinary == "" || remakeBinary == "" {
		t.Skip("plugin differential test requires AC_ORIGINAL_BINARY and AC_REMAKE_BINARY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	configPath, entryPath := pluginDifferentialFiles(t)

	original, originalPlugin, err := startPluginDifferentialServer(ctx, originalBinary, configPath, entryPath)
	if err != nil {
		t.Fatalf("start original: %v", err)
	}
	defer func() {
		_ = original.Close()
		_ = originalPlugin.Close()
	}()
	remake, remakePlugin, err := startPluginDifferentialServer(ctx, remakeBinary, configPath, entryPath)
	if err != nil {
		t.Fatalf("start remake: %v", err)
	}
	defer func() {
		_ = remake.Close()
		_ = remakePlugin.Close()
	}()

	originalInitial, err := readPluginDifferentialPackets(originalPlugin, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	remakeInitial, err := readPluginDifferentialPackets(remakePlugin, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "startup", originalInitial, remakeInitial)

	setOther := pluginSDKPacket(0xCD, []byte{1}, pluginSDKStringW("Other"), []byte{2}, pluginSDKUint32(4), pluginSDKUint32(30), pluginSDKUint32(4))
	cases := []struct {
		name    string
		payload []byte
	}{
		{name: "empty current booking", payload: pluginSDKPacket(0xCD, []byte{0}, pluginSDKStringW(""), []byte{0}, pluginSDKUint32(0), pluginSDKUint32(0), pluginSDKUint32(0))},
		{name: "version", payload: pluginSDKPacket(0x38)},
		{name: "interval exact", payload: pluginSDKPacket(0xC8, pluginSDKUint16(200))},
		{name: "interval padded", payload: pluginSDKPadded(pluginSDKPacket(0xC8, pluginSDKUint16(200)), 100)},
		{name: "interval truncated", payload: pluginSDKPacket(0xC8, []byte{1})},
		{name: "session current exact", payload: pluginSDKPacket(0xCC, pluginSDKInt16(-1))},
		{name: "session current padded", payload: pluginSDKPadded(pluginSDKPacket(0xCC, pluginSDKInt16(-1)), 100)},
		{name: "session current truncated", payload: pluginSDKPacket(0xCC, []byte{0})},
		{name: "session invalid", payload: pluginSDKPacket(0xCC, pluginSDKInt16(99))},
		{name: "car exact", payload: pluginSDKPacket(0xC9, []byte{0})},
		{name: "car padded", payload: pluginSDKPadded(pluginSDKPacket(0xC9, []byte{0}), 100)},
		{name: "car invalid", payload: pluginSDKPacket(0xC9, []byte{230})},
		{name: "private chat disconnected", payload: pluginSDKPadded(pluginSDKPacket(0xCA, []byte{0}, pluginSDKStringW("hello")), 255)},
		{name: "broadcast chat padded", payload: pluginSDKPadded(pluginSDKPacket(0xCB, pluginSDKStringW("hello")), 255)},
		{name: "set other exact", payload: setOther},
		{name: "set other padded", payload: pluginSDKPadded(setOther, 1000)},
		{name: "set invalid", payload: pluginSDKPacket(0xCD, []byte{99}, pluginSDKStringW("Bad"), []byte{1}, pluginSDKUint32(1), pluginSDKUint32(1), pluginSDKUint32(1))},
		{name: "kick invalid padded", payload: pluginSDKPadded(pluginSDKPacket(0xCE, []byte{230}), 255)},
		{name: "admin unknown padded", payload: pluginSDKPadded(pluginSDKPacket(0xD1, pluginSDKStringW("/unknown")), 255)},
		{name: "unknown id", payload: pluginSDKPacket(0xFF)},
		{name: "next padded", payload: pluginSDKPadded(pluginSDKPacket(0xCF), 100)},
		{name: "restart padded", payload: pluginSDKPadded(pluginSDKPacket(0xD0), 100)},
	}
	for _, test := range cases {
		originalPackets, err := exchangePluginDifferential(originalPlugin, original.PluginLocalAddress, test.payload)
		if err != nil {
			t.Fatalf("%s original exchange: %v", test.name, err)
		}
		remakePackets, err := exchangePluginDifferential(remakePlugin, remake.PluginLocalAddress, test.payload)
		if err != nil {
			t.Fatalf("%s remake exchange: %v", test.name, err)
		}
		comparePluginDifferentialPackets(t, test.name, originalPackets, remakePackets)
	}
}

func TestPluginConnectedDifferential(t *testing.T) {
	originalBinary := os.Getenv("AC_ORIGINAL_BINARY")
	remakeBinary := os.Getenv("AC_REMAKE_BINARY")
	if originalBinary == "" || remakeBinary == "" {
		t.Skip("connected plugin differential test requires AC_ORIGINAL_BINARY and AC_REMAKE_BINARY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	configPath, entryPath := pluginDifferentialFiles(t)
	original, originalPlugin, err := startPluginDifferentialServer(ctx, originalBinary, configPath, entryPath)
	if err != nil {
		t.Fatalf("start original: %v", err)
	}
	defer func() {
		_ = original.Close()
		_ = originalPlugin.Close()
	}()
	remake, remakePlugin, err := startPluginDifferentialServer(ctx, remakeBinary, configPath, entryPath)
	if err != nil {
		t.Fatalf("start remake: %v", err)
	}
	defer func() {
		_ = remake.Close()
		_ = remakePlugin.Close()
	}()
	originalInitial, err := readPluginDifferentialPackets(originalPlugin, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	remakeInitial, err := readPluginDifferentialPackets(remakePlugin, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "connected startup", originalInitial, remakeInitial)

	originalGame, err := preparePluginGameClient(ctx, original, originalPlugin, original.PluginLocalAddress)
	if err != nil {
		t.Fatalf("prepare original game client: %v", err)
	}
	defer originalGame.Close()
	remakeGame, err := preparePluginGameClient(ctx, remake, remakePlugin, remake.PluginLocalAddress)
	if err != nil {
		t.Fatalf("prepare remake game client: %v", err)
	}
	defer remakeGame.Close()

	if _, _, err := readPluginDifferentialPair(originalPlugin, remakePlugin, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	originalNotifications, remakeNotifications, err := readPluginDifferentialPair(originalPlugin, remakePlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []byte{pluginNewConnection, pluginClientLoaded} {
		comparePluginDifferentialPackets(t, fmt.Sprintf("connected notifications %02x", id), pluginPacketsWithID(originalNotifications, id), pluginPacketsWithID(remakeNotifications, id))
	}
	comparePluginRealtimeDifferentialPackets(t, "connected realtime notifications", pluginPacketsWithID(originalNotifications, pluginCarUpdate), pluginPacketsWithID(remakeNotifications, pluginCarUpdate))

	originalCarInfo, err := exchangePluginDifferential(originalPlugin, original.PluginLocalAddress, pluginSDKPacket(0xC9, []byte{0}))
	if err != nil {
		t.Fatal(err)
	}
	remakeCarInfo, err := exchangePluginDifferential(remakePlugin, remake.PluginLocalAddress, pluginSDKPacket(0xC9, []byte{0}))
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "connected car info", pluginPacketsWithID(originalCarInfo, pluginCarInfo), pluginPacketsWithID(remakeCarInfo, pluginCarInfo))

	privateChat := pluginSDKPacket(0xCA, []byte{0}, pluginSDKStringW("plugin private"))
	if _, err := originalPlugin.WriteToUDP(privateChat, original.PluginLocalAddress); err != nil {
		t.Fatal(err)
	}
	if _, err := remakePlugin.WriteToUDP(privateChat, remake.PluginLocalAddress); err != nil {
		t.Fatal(err)
	}
	originalChat, err := readPluginGameTCPUntil(originalGame, protocol.MsgChat)
	if err != nil {
		t.Fatal(err)
	}
	remakeChat, err := readPluginGameTCPUntil(remakeGame, protocol.MsgChat)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(originalChat, remakeChat) {
		t.Errorf("private chat mismatch\noriginal: %x\nremake:  %x", originalChat, remakeChat)
	}

	broadcastChat := pluginSDKPacket(0xCB, pluginSDKStringW("plugin broadcast"))
	if _, err := originalPlugin.WriteToUDP(broadcastChat, original.PluginLocalAddress); err != nil {
		t.Fatal(err)
	}
	if _, err := remakePlugin.WriteToUDP(broadcastChat, remake.PluginLocalAddress); err != nil {
		t.Fatal(err)
	}
	originalChat, err = readPluginGameTCPUntil(originalGame, protocol.MsgChat)
	if err != nil {
		t.Fatal(err)
	}
	remakeChat, err = readPluginGameTCPUntil(remakeGame, protocol.MsgChat)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(originalChat, remakeChat) {
		t.Errorf("broadcast chat mismatch\noriginal: %x\nremake:  %x", originalChat, remakeChat)
	}

	_, _ = readPluginDifferentialPackets(originalPlugin, 50*time.Millisecond)
	_, _ = readPluginDifferentialPackets(remakePlugin, 50*time.Millisecond)
	gameChat, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "game chat"})
	if err != nil {
		t.Fatal(err)
	}
	if err := originalGame.SendTCP(gameChat); err != nil {
		t.Fatal(err)
	}
	if err := remakeGame.SendTCP(gameChat); err != nil {
		t.Fatal(err)
	}
	originalChatPackets, err := readPluginDifferentialPackets(originalPlugin, 350*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	remakeChatPackets, err := readPluginDifferentialPackets(remakePlugin, 350*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "game chat notification", pluginPacketsWithID(originalChatPackets, pluginChat), pluginPacketsWithID(remakeChatPackets, pluginChat))

	time.Sleep(100 * time.Millisecond)
	if _, _, err := readPluginDifferentialPair(originalPlugin, remakePlugin, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	update := acp.DefaultCarUpdate(1)
	updatePacket, err := protocol.MarshalCarUpdate(&update)
	if err != nil {
		t.Fatal(err)
	}
	if err := originalGame.SendUDP(updatePacket); err != nil {
		t.Fatal(err)
	}
	if err := remakeGame.SendUDP(updatePacket); err != nil {
		t.Fatal(err)
	}
	originalUpdates, remakeUpdates, err := readPluginDifferentialPair(originalPlugin, remakePlugin, 350*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginRealtimeDifferentialPackets(t, "realtime update", pluginPacketsWithID(originalUpdates, pluginCarUpdate), pluginPacketsWithID(remakeUpdates, pluginCarUpdate))

	_, _ = readPluginDifferentialPackets(originalPlugin, 50*time.Millisecond)
	_, _ = readPluginDifferentialPackets(remakePlugin, 50*time.Millisecond)
	lapPacket, err := protocol.MarshalLapCompletedClient(&protocol.LapCompletedClient{Timestamp: 1000, LapTime: 60000, Sectors: []uint32{10000, 20000, 30000}})
	if err != nil {
		t.Fatal(err)
	}
	if err := originalGame.SendTCP(lapPacket); err != nil {
		t.Fatal(err)
	}
	if err := remakeGame.SendTCP(lapPacket); err != nil {
		t.Fatal(err)
	}
	originalLaps, err := readPluginDifferentialPackets(originalPlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	remakeLaps, err := readPluginDifferentialPackets(remakePlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "lap notification", pluginPacketsWithID(originalLaps, protocol.MsgLapCompleted), pluginPacketsWithID(remakeLaps, protocol.MsgLapCompleted))

	_, _ = readPluginDifferentialPackets(originalPlugin, 50*time.Millisecond)
	_, _ = readPluginDifferentialPackets(remakePlugin, 50*time.Millisecond)
	collisionPacket, err := protocol.MarshalClientEvents([]protocol.ClientEvent{
		{Type: protocol.ClientEventCollisionCar, OtherCarID: 1, ImpactSpeed: 14.5, WorldPosition: protocol.Vec3f{X: 1, Y: 2, Z: 3}, RelPosition: protocol.Vec3f{X: 4, Y: 5, Z: 6}},
		{Type: protocol.ClientEventCollisionEnv, ImpactSpeed: 2.5, WorldPosition: protocol.Vec3f{X: -1, Y: -2, Z: -3}, RelPosition: protocol.Vec3f{X: 7, Y: 8, Z: 9}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := originalGame.SendTCP(collisionPacket); err != nil {
		t.Fatal(err)
	}
	if err := remakeGame.SendTCP(collisionPacket); err != nil {
		t.Fatal(err)
	}
	originalCollisions, err := readPluginDifferentialPackets(originalPlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	remakeCollisions, err := readPluginDifferentialPackets(remakePlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "collision notifications", pluginPacketsWithID(originalCollisions, protocol.MsgClientEvent), pluginPacketsWithID(remakeCollisions, protocol.MsgClientEvent))

	_, _ = readPluginDifferentialPackets(originalPlugin, 50*time.Millisecond)
	_, _ = readPluginDifferentialPackets(remakePlugin, 50*time.Millisecond)
	if err := originalGame.SendTCP([]byte{0x43}); err != nil {
		t.Fatal(err)
	}
	if err := remakeGame.SendTCP([]byte{0x43}); err != nil {
		t.Fatal(err)
	}
	originalExplicitClose, err := readPluginDifferentialPackets(originalPlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	remakeExplicitClose, err := readPluginDifferentialPackets(remakePlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "explicit connection closed", pluginPacketsWithID(originalExplicitClose, pluginConnectionClose), pluginPacketsWithID(remakeExplicitClose, pluginConnectionClose))

	_, _ = readPluginDifferentialPackets(originalPlugin, 50*time.Millisecond)
	_, _ = readPluginDifferentialPackets(remakePlugin, 50*time.Millisecond)
	if err := originalGame.Close(); err != nil {
		t.Fatal(err)
	}
	if err := remakeGame.Close(); err != nil {
		t.Fatal(err)
	}
	originalClosed, err := readPluginDifferentialPackets(originalPlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	remakeClosed, err := readPluginDifferentialPackets(remakePlugin, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	comparePluginDifferentialPackets(t, "connection closed", pluginPacketsWithID(originalClosed, pluginConnectionClose), pluginPacketsWithID(remakeClosed, pluginConnectionClose))
}
