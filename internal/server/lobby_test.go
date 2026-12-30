package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"acserver/internal/config"
)

func TestLobbyClientRegistrationRequest(t *testing.T) {
	var path string
	var query string
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		query = r.URL.RawQuery
		_, _ = w.Write([]byte("OK"))
	}))
	defer httpServer.Close()

	cfg := config.DefaultConfig()
	cfg.Name = "12345aabbcc"
	cfg.Cars = "bmw_m3_e30;ferrari_458"
	cfg.ConfigTrack = "layout"
	cfg.Track = "magione"
	cfg.SunAngle = 48.9
	cfg.UDPPort = 9601
	cfg.TCPPort = 9602
	cfg.MaxClients = 12
	cfg.Password = "secret"
	cfg.PickupModeEnabled = true
	cfg.AutoclutchAllowed = true
	cfg.ABSAllowed = 1
	cfg.TCAllowed = 0
	cfg.StabilityAllowed = true
	cfg.LegalTyres = "SV"
	cfg.HasExtraLap = true
	cfg.ReversedGridPositions = 6
	cfg.PitWindowEnd = 120
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 20},
		"RACE":     {Name: "Race", Laps: 5},
	}
	client := NewLobbyClient(httpServer.URL, cfg)
	client.FixedSetup = true
	if err := client.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if path != "/register" {
		t.Fatalf("path = %q", path)
	}
	expected := "name=12345aabbcc&port=9601&tcp_port=9602&max_clients=12&track=magione-layout&cars=bmw_m3_e30%2Cferrari_458&timeofday=48&sessions=1,2,3&durations=600,1200,5&password=1&version=202&pickup=1&autoclutch=1&abs=1&tc=0&stability=1&legal_tyres=SV&fixed_setup=1&timed=0&extra=1&pit=1&inverted=1"
	if query != expected {
		t.Fatalf("query = %q\nwant   = %q", query, expected)
	}
	if strings.Contains(query, "secret") {
		t.Fatal("password was included in the lobby query")
	}
}

func TestLobbyClientPingRequest(t *testing.T) {
	var path string
	var query string
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		query = r.URL.RawQuery
		_, _ = w.Write([]byte("OK"))
	}))
	defer httpServer.Close()

	cfg := config.DefaultConfig()
	cfg.UDPPort = 9601
	cfg.TCPPort = 9602
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
	}
	s := New(cfg, []config.Entry{{Index: 0, GUID: "guid-a"}})
	car := s.CarByGUID("guid-a")
	car.Connected = true
	s.RegisterClient(&TCPClient{Car: car, HandshakeDone: true})
	client := NewLobbyClientForServer(httpServer.URL, s)
	if err := client.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if path != "/ping" {
		t.Fatalf("path = %q", path)
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"port": "9601", "tcp_port": "9602", "clients": "1", "pickup": "0"} {
		if got := values.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	timeLeft, err := strconv.Atoi(values.Get("timeleft"))
	if err != nil || timeLeft < 599 || timeLeft > 600 {
		t.Fatalf("timeleft = %q, want a value near 600 seconds", values.Get("timeleft"))
	}
}

func TestLobbyClientPasswordFlag(t *testing.T) {
	for _, test := range []struct {
		name     string
		password string
		want     string
	}{
		{name: "set", password: "secret", want: "1"},
		{name: "empty", password: "", want: "0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var query string
			httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.RawQuery
				_, _ = w.Write([]byte("OK"))
			}))
			defer httpServer.Close()
			cfg := config.DefaultConfig()
			cfg.Password = test.password
			client := NewLobbyClient(httpServer.URL, cfg)
			if err := client.Register(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(query, "password="+test.want) {
				t.Fatalf("query = %q, want password=%s", query, test.want)
			}
			if test.password != "" && strings.Contains(query, test.password) {
				t.Fatal("password was included in the lobby query")
			}
		})
	}
}

func TestLobbyClientTimedRaceDuration(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 20},
		"RACE":     {Name: "Race", Time: 30, Laps: 5},
	}
	sessions, durations := lobbySessionLists(cfg, makeSessions(cfg.Sessions))
	if sessions != "1,2,3" || durations != "600,1200,1800" {
		t.Fatalf("sessions = %q, durations = %q", sessions, durations)
	}
}

func TestLobbyClientPingNotRegistered(t *testing.T) {
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ERROR,SERVER NOT REGISTERED"))
	}))
	defer httpServer.Close()
	client := NewLobbyClient(httpServer.URL, config.DefaultConfig())
	if err := client.Ping(context.Background()); !errors.Is(err, ErrLobbyNotRegistered) {
		t.Fatalf("error = %v", err)
	}
}
