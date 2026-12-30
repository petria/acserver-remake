package server

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acserver/internal/protocol"
	"acserver/internal/testutil/acp"
)

type bookingProbeCase struct {
	name        string
	booking     bool
	plugin      bool
	action      string
	sessionName string
	sessionType byte
	wantID      byte
	wantTimeout bool
}

func bookingProbeValues(booking bool) map[string]map[string]string {
	values := map[string]map[string]string{
		"SERVER": {"PICKUP_MODE_ENABLED": "0"},
	}
	if booking {
		values["BOOK"] = map[string]string{"NAME": "Book", "TIME": "10", "IS_OPEN": "1"}
	}
	return values
}

func bookingProbeDrainPlugin(t *testing.T, conn *net.UDPConn) {
	t.Helper()
	deadline := time.Now().Add(250 * time.Millisecond)
	buffer := make([]byte, 64*1024)
	for {
		if err := conn.SetReadDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		_, _, err := conn.ReadFromUDP(buffer)
		if err == nil {
			continue
		}
		var networkError net.Error
		if errors.As(err, &networkError) && networkError.Timeout() {
			return
		}
		t.Fatalf("plugin read: %v", err)
	}
}

func bookingProbePluginSend(t *testing.T, conn *net.UDPConn, server *acp.RunningServer, packet []byte) {
	t.Helper()
	if _, err := conn.WriteToUDP(packet, server.PluginLocalAddress); err != nil {
		t.Fatalf("plugin write: %v", err)
	}
	bookingProbeDrainPlugin(t, conn)
}

func bookingProbeSetSession(t *testing.T, conn *net.UDPConn, server *acp.RunningServer, name string, sessionType byte) {
	t.Helper()
	writer := protocol.NewWriter()
	writer.WriteByte(0xCD)
	writer.WriteByte(0)
	if err := writer.WriteStringW(name); err != nil {
		t.Fatal(err)
	}
	writer.WriteByte(sessionType)
	writer.WriteUint32(0)
	writer.WriteUint32(10)
	writer.WriteUint32(0)
	bookingProbePluginSend(t, conn, server, writer.Bytes())
}

func bookingProbeConnect(t *testing.T, server *acp.RunningServer) (byte, bool) {
	t.Helper()
	client, err := acp.Dial(server.TCPAddress, server.UDPAddress)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	payload, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "booking-probe-guid",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SendTCP(payload); err != nil {
		t.Fatal(err)
	}
	response, err := client.ReadTCP(750 * time.Millisecond)
	if err != nil {
		var networkError net.Error
		if errors.As(err, &networkError) && networkError.Timeout() {
			return 0, true
		}
		t.Fatalf("connection response: %v", err)
	}
	if len(response) == 0 {
		t.Fatal("empty connection response")
	}
	return response[0], false
}

func bookingProbeRun(t *testing.T, ctx context.Context, binary, assetDirectory, configPath, entryPath string, testCase bookingProbeCase) (byte, bool) {
	t.Helper()
	runtimeDirectory, err := acp.PrepareRuntimeDirectory(assetDirectory)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(runtimeDirectory)

	var ports acp.Ports
	if testCase.plugin {
		ports, err = acp.AllocatePluginPorts()
	} else {
		ports, err = acp.AllocatePorts()
	}
	if err != nil {
		t.Fatal(err)
	}
	var pluginConn *net.UDPConn
	if testCase.plugin {
		pluginConn, err = net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: ports.PluginClient})
		if err != nil {
			t.Fatal(err)
		}
		defer pluginConn.Close()
	}

	server, err := acp.StartServer(ctx, acp.ProcessSpec{
		Binary:           binary,
		WorkingDirectory: runtimeDirectory,
		ConfigPath:       configPath,
		EntryListPath:    entryPath,
		EnablePlugin:     testCase.plugin,
		ConfigValues:     bookingProbeValues(testCase.booking),
	}, ports)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	if testCase.plugin {
		bookingProbeDrainPlugin(t, pluginConn)
		bookingProbePluginSend(t, pluginConn, server, []byte{0x38})
		switch testCase.action {
		case "next":
			bookingProbePluginSend(t, pluginConn, server, []byte{0xCF})
		case "set_type":
			bookingProbeSetSession(t, pluginConn, server, testCase.sessionName, testCase.sessionType)
		default:
			t.Fatalf("unknown booking probe action %q", testCase.action)
		}
	}
	return bookingProbeConnect(t, server)
}

func TestBookingConnectionDifferential(t *testing.T) {
	originalBinary := os.Getenv("AC_ORIGINAL_BINARY")
	remakeBinary := os.Getenv("AC_REMAKE_BINARY")
	configPath := os.Getenv("AC_TEST_CONFIG")
	entryListPath := os.Getenv("AC_TEST_ENTRY_LIST")
	if originalBinary == "" || remakeBinary == "" || configPath == "" || entryListPath == "" {
		t.Skip("booking differential test requires the original and remake binary and configuration environment variables")
	}

	entryData, err := os.ReadFile(entryListPath)
	if err != nil {
		t.Fatal(err)
	}
	entryText := strings.Replace(string(entryData), "GUID=", "GUID=booking-probe-guid", 1)
	if entryText == string(entryData) {
		t.Fatal("entry list has no GUID field to replace")
	}
	entryPath := filepath.Join(t.TempDir(), "entry_list.ini")
	if err := os.WriteFile(entryPath, []byte(entryText), 0o600); err != nil {
		t.Fatal(err)
	}

	testCases := []bookingProbeCase{
		{name: "book_waits", booking: true, wantTimeout: true},
		{name: "book_next_session", booking: true, plugin: true, action: "next", wantID: protocol.MsgHandshake},
		{name: "numeric_book_ignores_display_name", plugin: true, action: "set_type", sessionName: "Practice", sessionType: 0, wantTimeout: true},
		{name: "book_display_name_with_practice_type", plugin: true, action: "set_type", sessionName: "Book", sessionType: 1, wantID: protocol.MsgHandshake},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	assetDirectory := filepath.Dir(originalBinary)
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			originalID, originalTimeout := bookingProbeRun(t, ctx, originalBinary, assetDirectory, configPath, entryPath, testCase)
			remakeID, remakeTimeout := bookingProbeRun(t, ctx, remakeBinary, assetDirectory, configPath, entryPath, testCase)
			if originalID != remakeID || originalTimeout != remakeTimeout {
				t.Errorf("original response = (%02x, timeout=%t), remake response = (%02x, timeout=%t)", originalID, originalTimeout, remakeID, remakeTimeout)
			}
			if originalTimeout != testCase.wantTimeout || (!testCase.wantTimeout && originalID != testCase.wantID) {
				t.Errorf("original response = (%02x, timeout=%t), want ID=%02x timeout=%t", originalID, originalTimeout, testCase.wantID, testCase.wantTimeout)
			}
		})
	}
}
