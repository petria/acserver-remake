package server

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func authenticationTestServer(t *testing.T, authAddress string, pickup bool) (*Server, *TCPClient, []byte, *[][]byte) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = pickup
	cfg.MaxClients = 2
	cfg.AuthPluginAddress = authAddress
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
	}
	s := New(cfg, []config.Entry{
		{Index: 0, Model: "car_a", Skin: "skin_a"},
		{Index: 1, Model: "car_a", Skin: "skin_b"},
	})
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	req := &protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          "synthetic-guid",
		Name:          "Synthetic Player",
		Team:          "Synthetic Team",
		Nation:        "TST",
		RequestedCar:  "car_a",
		Password:      "synthetic-password",
		Pickup:        pickup,
	}
	if !pickup {
		req.GUID = "entry-guid"
		s.cars["entry-guid"] = &Car{SessionID: 0, GUID: "entry-guid", Model: "car_a", Name: "Entry Player"}
	}
	payload, err := protocol.MarshalConnectionRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	return s, client, payload, &sent
}

func TestPickupAuthenticationCallbackAllowsConnection(t *testing.T) {
	var requestURI string
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestURI = r.RequestURI
		if got := r.URL.Query().Get("GUID"); got != "synthetic-guid" {
			t.Errorf("GUID query = %q", got)
		}
		if got := r.URL.Query().Get("PSW"); got != "synthetic-password" {
			t.Errorf("PSW query = %q", got)
		}
		if got := r.URL.Query().Get("track"); got != "synthetic-track" {
			t.Errorf("track query = %q", got)
		}
		_, _ = w.Write([]byte("OK"))
	}))
	defer auth.Close()

	address := strings.TrimPrefix(auth.URL, "http://") + "/acauth?track=synthetic-track&"
	s, client, payload, sent := authenticationTestServer(t, address, true)
	if err := s.HandleTCPMessage(client, payload); err != nil {
		t.Fatal(err)
	}
	if client.Car == nil {
		t.Fatal("authorized pickup connection has no car")
	}
	if !strings.Contains(requestURI, "&GUID=synthetic-guid&PSW=synthetic-password") {
		t.Fatalf("authentication request URI = %q", requestURI)
	}
	if len(*sent) != 1 || (*sent)[0][0] != protocol.MsgHandshake {
		t.Fatalf("authorized response packets = %#v", *sent)
	}
}

func TestPickupAuthenticationDenialSendsRecoveredPacket(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("DENY|synthetic denial"))
	}))
	defer auth.Close()

	address := strings.TrimPrefix(auth.URL, "http://") + "/acauth?track=synthetic-track"
	s, client, payload, sent := authenticationTestServer(t, address, true)
	err := s.HandleTCPMessage(client, payload)
	if !errors.Is(err, ErrAuthenticationDenied) {
		t.Fatalf("denial error = %v", err)
	}
	packets := *sent
	if len(packets) != 1 {
		t.Fatalf("denial packets = %#v", packets)
	}
	packet, err := protocol.NewPacket(packets[0])
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != protocol.MsgAuthDenied {
		t.Fatalf("denial packet ID = %#x", packet.ID)
	}
	reason, err := protocol.ReadAuthDenied(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if reason != "synthetic denial" {
		t.Fatalf("denial reason = %q", reason)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
	if client.Car != nil {
		t.Fatal("denied pickup connection was assigned a car")
	}
}

func TestEntryListConnectionDoesNotCallPickupAuthentication(t *testing.T) {
	calls := 0
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte("OK"))
	}))
	defer auth.Close()

	s, client, payload, _ := authenticationTestServer(t, strings.TrimPrefix(auth.URL, "http://")+"/acauth?", false)
	if err := s.HandleTCPMessage(client, payload); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("entry-list connection made %d authentication calls", calls)
	}
}

func TestPickupAuthenticationPreservesOriginalQueryEncoding(t *testing.T) {
	var requestURI string
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestURI = r.RequestURI
		_, _ = w.Write([]byte("OK"))
	}))
	defer auth.Close()

	cfg := config.DefaultConfig()
	cfg.AuthPluginAddress = strings.TrimPrefix(auth.URL, "http://") + "/acauth?track=synthetic-track&"
	s := New(cfg, nil)
	allowed, reason, err := s.authenticatePickup(&protocol.ConnectionRequest{
		Pickup: true, GUID: "probe&guid", Password: "p&ss",
	})
	if err != nil || !allowed {
		t.Fatalf("authentication = %t, %q, %v", allowed, reason, err)
	}
	if !strings.Contains(requestURI, "&GUID=probe&guid&PSW=p&ss") {
		t.Fatalf("authentication request URI = %q", requestURI)
	}
}

func TestPickupAuthenticationOnlyExplicitDenyRejects(t *testing.T) {
	for _, test := range []struct {
		name       string
		status     int
		body       string
		wantAllow  bool
		wantReason string
	}{
		{name: "arbitrary response", status: http.StatusOK, body: "GARBAGE", wantAllow: true},
		{name: "HTTP error with denial", status: http.StatusInternalServerError, body: "DENY|http denial", wantReason: "http denial"},
	} {
		t.Run(test.name, func(t *testing.T) {
			auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer auth.Close()
			cfg := config.DefaultConfig()
			cfg.AuthPluginAddress = strings.TrimPrefix(auth.URL, "http://") + "/acauth?"
			s := New(cfg, nil)
			allowed, reason, err := s.authenticatePickup(&protocol.ConnectionRequest{Pickup: true, GUID: "synthetic-guid"})
			if err != nil {
				t.Fatal(err)
			}
			if allowed != test.wantAllow || reason != test.wantReason {
				t.Fatalf("authentication = %t, %q; want %t, %q", allowed, reason, test.wantAllow, test.wantReason)
			}
		})
	}
}

func TestPickupAuthenticationTransportErrorRetainsOriginalFailOpenBehavior(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	address := strings.TrimPrefix(auth.URL, "http://") + "/acauth?"
	auth.Close()
	cfg := config.DefaultConfig()
	cfg.AuthPluginAddress = address
	s := New(cfg, nil)
	allowed, reason, err := s.authenticatePickup(&protocol.ConnectionRequest{Pickup: true, GUID: "synthetic-guid"})
	if err != nil || !allowed || reason != "" {
		t.Fatalf("authentication after transport error = %t, %q, %v", allowed, reason, err)
	}
}

func TestServeTCPConnClosesAfterAuthenticationDenial(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("DENY|network denial"))
	}))
	defer auth.Close()
	cfg := config.DefaultConfig()
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 1
	cfg.AuthPluginAddress = strings.TrimPrefix(auth.URL, "http://") + "/acauth?"
	cfg.Sessions = map[string]config.SessionConfig{"PRACTICE": {Name: "Practice", Time: 10}}
	s := New(cfg, []config.Entry{{Index: 0, Model: "car_a"}})
	serverConn, clientConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		s.serveTCPConn(serverConn)
		close(done)
	}()
	req := &protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion, GUID: "synthetic-guid", Name: "Synthetic Player",
		Team: "Synthetic Team", Nation: "TST", RequestedCar: "car_a", Password: "synthetic-password", Pickup: true,
	}
	payload, err := protocol.MarshalConnectionRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := protocol.MarshalTCPFrame(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := clientConn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := clientConn.Write(frame); err != nil {
		t.Fatal(err)
	}
	response, err := protocol.ReadTCPFrame(clientConn)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := protocol.NewPacket(response)
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != protocol.MsgAuthDenied {
		t.Fatalf("response ID = %#x", packet.ID)
	}
	reason, err := protocol.ReadAuthDenied(packet.Reader)
	if err != nil || reason != "network denial" {
		t.Fatalf("denial reason = %q, %v", reason, err)
	}
	if _, err := protocol.ReadTCPFrame(clientConn); err == nil {
		t.Fatal("connection remained open after authentication denial")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("TCP handler did not exit after authentication denial")
	}
	_ = clientConn.Close()
}
