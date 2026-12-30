package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

type loopbackTestServer struct {
	tcpAddr string
	udpAddr *net.UDPAddr
	cancel  context.CancelFunc
	errCh   chan error
}

func startLoopbackTestServer(t *testing.T, s *Server) *loopbackTestServer {
	t.Helper()
	tcpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		_ = tcpListener.Close()
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 2)
	go func() { errCh <- s.ServeTCP(ctx, tcpListener) }()
	go func() { errCh <- s.ServeUDP(ctx, udpConn) }()
	network := &loopbackTestServer{
		tcpAddr: tcpListener.Addr().String(),
		udpAddr: udpConn.LocalAddr().(*net.UDPAddr),
		cancel:  cancel,
		errCh:   errCh,
	}
	t.Cleanup(func() {
		cancel()
		_ = tcpListener.Close()
		_ = udpConn.Close()
		for i := 0; i < 2; i++ {
			select {
			case err := <-errCh:
				if err != nil {
					t.Errorf("listener shutdown: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Error("listener did not stop")
			}
		}
	})
	return network
}

type loopbackACPClient struct {
	tcp  net.Conn
	udp  *net.UDPConn
	test *testing.T
}

func newLoopbackACPClient(t *testing.T, tcpAddr string) *loopbackACPClient {
	t.Helper()
	conn, err := net.DialTimeout("tcp", tcpAddr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	client := &loopbackACPClient{tcp: conn, udp: udpConn, test: t}
	t.Cleanup(func() {
		_ = conn.Close()
		_ = udpConn.Close()
	})
	return client
}

func (c *loopbackACPClient) sendTCP(payload []byte) {
	c.test.Helper()
	frame, err := protocol.MarshalTCPFrame(payload)
	if err != nil {
		c.test.Fatal(err)
	}
	if _, err := c.tcp.Write(frame); err != nil {
		c.test.Fatal(err)
	}
}

func (c *loopbackACPClient) readTCP() []byte {
	c.test.Helper()
	if err := c.tcp.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		c.test.Fatal(err)
	}
	payload, err := protocol.ReadTCPFrame(c.tcp)
	if err != nil {
		c.test.Fatal(err)
	}
	return payload
}

func (c *loopbackACPClient) sendUDP(payload []byte, addr *net.UDPAddr) {
	c.test.Helper()
	if _, err := c.udp.WriteToUDP(payload, addr); err != nil {
		c.test.Fatal(err)
	}
}

func (c *loopbackACPClient) readUDP() []byte {
	c.test.Helper()
	if err := c.udp.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		c.test.Fatal(err)
	}
	buffer := make([]byte, protocol.MaxPacketSize)
	n, _, err := c.udp.ReadFromUDP(buffer)
	if err != nil {
		c.test.Fatal(err)
	}
	return append([]byte(nil), buffer[:n]...)
}

func readLoopbackChat(t *testing.T, payload []byte) string {
	t.Helper()
	packet, err := protocol.NewPacket(payload)
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != protocol.MsgChat {
		t.Fatalf("chat packet ID = %x", packet.ID)
	}
	if _, err := packet.Reader.ReadByte(); err != nil {
		t.Fatal(err)
	}
	text, err := packet.Reader.ReadStringW()
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestLoopbackACPChatAndAdminRestart(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.AdminPassword = "test-admin"
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a", DriverName: "Player"}})
	network := startLoopbackTestServer(t, s)
	client := newLoopbackACPClient(t, network.tcpAddr)

	request, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{ClientVersion: protocol.ProtocolVersion, GUID: "guid-a"})
	if err != nil {
		t.Fatal(err)
	}
	client.sendTCP(request)
	if response := client.readTCP(); len(response) == 0 || response[0] != protocol.MsgHandshake {
		t.Fatalf("connection response = %x", response)
	}
	client.sendUDP([]byte{0x4E, 0}, network.udpAddr)
	if response := client.readUDP(); len(response) != 1 || response[0] != 0x4E {
		t.Fatalf("UDP association response = %x", response)
	}
	update, err := protocol.MarshalCarUpdate(&protocol.CarUpdate{PakSequenceID: 1})
	if err != nil {
		t.Fatal(err)
	}
	client.sendUDP(update, network.udpAddr)
	_ = client.readUDP()
	if err := client.tcp.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := protocol.ReadTCPFrame(client.tcp); err != nil {
			break
		}
	}

	chat, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	client.sendTCP(chat)
	if text := readLoopbackChat(t, client.readTCP()); text != "hello" {
		t.Fatalf("chat response = %q", text)
	}

	admin, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "/admin test-admin"})
	if err != nil {
		t.Fatal(err)
	}
	client.sendTCP(admin)
	if text := readLoopbackChat(t, client.readTCP()); text != adminLoginResponse {
		t.Fatalf("admin response = %q", text)
	}

	restart, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "/restart_session"})
	if err != nil {
		t.Fatal(err)
	}
	client.sendTCP(restart)
	if response := client.readTCP(); len(response) == 0 || response[0] != protocol.MsgNewSession {
		t.Fatalf("session response = %x", response)
	}
	if response := client.readTCP(); len(response) == 0 || response[0] != protocol.MsgWeather {
		t.Fatalf("weather response = %x", response)
	}
	if text := readLoopbackChat(t, client.readTCP()); text != restartSessionResponse {
		t.Fatalf("restart response = %q", text)
	}
}

func TestLoopbackAdminLoginRequiresConnectionRequest(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.AdminPassword = "secret"
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a", DriverName: "Player"}})
	network := startLoopbackTestServer(t, s)
	client := newLoopbackACPClient(t, network.tcpAddr)

	login, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "/admin secret"})
	if err != nil {
		t.Fatal(err)
	}
	client.sendTCP(login)
	if err := client.tcp.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	for {
		payload, err := protocol.ReadTCPFrame(client.tcp)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				break
			}
			t.Fatalf("read before connection request: %v", err)
		}
		if text := readLoopbackChat(t, payload); text == adminLoginResponse {
			t.Fatal("admin login succeeded before a connection request")
		}
	}

	request, err := protocol.MarshalConnectionRequest(&protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "guid-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	client.sendTCP(request)
	if response := client.readTCP(); len(response) == 0 {
		t.Fatal("empty connection response")
	}

	restart, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0, Text: "/restart_session"})
	if err != nil {
		t.Fatal(err)
	}
	client.sendTCP(restart)
	if text := readLoopbackChat(t, client.readTCP()); text != notAdminResponse {
		t.Fatalf("command after early login attempt = %q, want %q", text, notAdminResponse)
	}

	client.sendTCP(login)
	if text := readLoopbackChat(t, client.readTCP()); text != adminLoginResponse {
		t.Fatalf("admin login after connection request = %q, want %q", text, adminLoginResponse)
	}
	client.sendTCP(restart)
	if response := client.readTCP(); len(response) == 0 || response[0] != protocol.MsgNewSession {
		t.Fatalf("admin command response = %x, want new session packet", response)
	}
}

func TestLoopbackPluginUDP(t *testing.T) {
	source, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	pluginConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.UDPPluginAddress = source.LocalAddr().String()
	s := New(cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- s.ServePluginUDP(ctx, pluginConn) }()
	defer func() {
		cancel()
		_ = pluginConn.Close()
		select {
		case err := <-errCh:
			if err != nil {
				t.Errorf("plugin shutdown: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("plugin listener did not stop")
		}
	}()

	if _, err := source.WriteToUDP([]byte{0x38}, pluginConn.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	if err := source.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 32)
	n, _, err := source.ReadFromUDP(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || buffer[0] != 0x38 || buffer[1] != PluginProtocolVersion {
		t.Fatalf("plugin response = %x", buffer[:n])
	}
}

func TestRunLobbyRegistersAndRecovers(t *testing.T) {
	var registrations atomic.Int32
	var pings atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register":
			registrations.Add(1)
			_, _ = w.Write([]byte("OK"))
		case "/ping":
			if pings.Add(1) == 1 {
				_, _ = w.Write([]byte("ERROR,SERVER NOT REGISTERED"))
				return
			}
			_, _ = w.Write([]byte("OK"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewLobbyClient(server.URL, config.DefaultConfig())
	client.HTTPClient = server.Client()
	s := New(config.DefaultConfig(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.RunLobby(ctx, client, 5*time.Millisecond)
		close(done)
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("lobby runner did not stop")
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for registrations.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if registrations.Load() < 2 || pings.Load() == 0 {
		t.Fatalf("lobby registrations/pings = %d/%d", registrations.Load(), pings.Load())
	}
}
