package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"acserver/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("body read failed") }
func (failingBody) Close() error             { return nil }

func TestLobbyClientStateAndRequestErrors(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Password = "secret"
	cfg.Track = " track "
	cfg.ConfigTrack = " config "
	cfg.Cars = " car_a;car_b "
	client := NewLobbyClient("", cfg)
	if client.BaseURL != DefaultLobbyBaseURL || !client.passwordSet() {
		t.Fatalf("lobby client defaults = %#v", client)
	}
	if client.hasFixedSetup() {
		t.Fatal("unexpected fixed setup")
	}
	client.FixedSetup = true
	if !client.hasFixedSetup() {
		t.Fatal("standalone fixed setup was not preserved")
	}
	if got := client.endpoint("register"); got != DefaultLobbyBaseURL+"/register?" {
		t.Fatalf("lobby endpoint = %q", got)
	}
	if got := lobbyTrackName(cfg); got != "track-config" {
		t.Fatalf("lobby track = %q", got)
	}
	if got := lobbyCars(cfg); got != " car_a,car_b " {
		t.Fatalf("lobby cars = %q", got)
	}
	cfg.Cars = "car_a,car_b"
	if got := configuredCars(cfg); len(got) != 1 || got[0] != "car_a,car_b" {
		t.Fatalf("comma-separated CARS must remain one model: %#v", got)
	}
	if lobbyBool(true) != "1" || lobbyBool(false) != "0" || lobbyBoolInt(true) != 1 || lobbyBoolInt(false) != 0 {
		t.Fatal("lobby boolean conversion failed")
	}

	server := New(cfg, []config.Entry{{FixedSetup: "setup.ini"}})
	serverClient := NewLobbyClientForServer("", server)
	if !serverClient.hasFixedSetup() || !serverClient.passwordSet() || len(serverClient.sessions()) == 0 {
		t.Fatal("server-backed lobby state was not derived")
	}
	if serverClient.clientCount() != 0 || serverClient.timeLeft() == 0 {
		t.Fatal("server-backed lobby counters were not derived")
	}

	var nilClient *LobbyClient
	if err := nilClient.request(context.Background(), "register", ""); err == nil {
		t.Fatal("expected nil lobby client error")
	}
	if err := (&LobbyClient{}).request(context.Background(), "register", ""); err == nil {
		t.Fatal("expected unconfigured lobby client error")
	}
	badEndpoint := NewLobbyClient("http://[::1", cfg)
	badEndpoint.HTTPClient = &http.Client{}
	if err := badEndpoint.request(context.Background(), "register", ""); err == nil {
		t.Fatal("expected invalid lobby endpoint error")
	}

	statusServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusInternalServerError)
	}))
	defer statusServer.Close()
	statusClient := NewLobbyClient(statusServer.URL, cfg)
	statusClient.HTTPClient = statusServer.Client()
	if err := statusClient.request(context.Background(), "register", ""); err == nil {
		t.Fatal("expected lobby HTTP status error")
	}

	responseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ping" {
			_, _ = w.Write([]byte("ERROR,SERVER NOT REGISTERED"))
			return
		}
		_, _ = w.Write([]byte("FAIL"))
	}))
	defer responseServer.Close()
	responseClient := NewLobbyClient(responseServer.URL, cfg)
	responseClient.HTTPClient = responseServer.Client()
	if err := responseClient.request(context.Background(), "register", ""); err == nil {
		t.Fatal("expected unexpected lobby response error")
	}
	if err := responseClient.Ping(context.Background()); !errors.Is(err, ErrLobbyNotRegistered) {
		t.Fatalf("lobby not-registered error = %v", err)
	}

	readErrorClient := &LobbyClient{
		BaseURL: "http://example.invalid",
		HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Status: "200 OK", Body: failingBody{}, Header: make(http.Header)}, nil
		})},
	}
	if err := readErrorClient.request(context.Background(), "register", ""); err == nil {
		t.Fatal("expected lobby body read error")
	}
	networkErrorClient := &LobbyClient{
		BaseURL: "http://example.invalid",
		HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("network failed")
		})},
	}
	if err := networkErrorClient.request(context.Background(), "register", ""); err == nil {
		t.Fatal("expected lobby network error")
	}
	s := New(config.DefaultConfig(), nil)
	s.RunLobby(context.Background(), nil, 0)
}

func TestHTTPRootAndReconfigErrors(t *testing.T) {
	handler := NewHTTPHandler(testServer())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "Test Server") {
		t.Fatalf("root response = %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing route status = %d", recorder.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/RECONFIG", strings.NewReader("json=%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "ERROR: Malformed Json" {
		t.Fatalf("malformed form = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestJSONCarsAdditionalPaths(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxClients = -1
	s := New(cfg, []config.Entry{{Index: 0, GUID: "entry", Model: "entry-car"}})
	s.cars["extra"] = &Car{GUID: "extra", Model: "extra-car", Connected: true}
	cars := makeJSONCars(s, "extra")
	if len(cars) != 2 || cars[1].Model != "extra-car" || cars[1].IsEntryList || !cars[1].IsRequestedGUID || !cars[1].IsConnected {
		t.Fatalf("JSON cars = %#v", cars)
	}
	s.cfg.MaxClients = 0
	if cars := makeJSONCars(s, "extra"); len(cars) != 0 {
		t.Fatalf("zero-client JSON cars = %#v", cars)
	}
}
