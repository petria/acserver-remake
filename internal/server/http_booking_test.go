package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"acserver/internal/config"
)

func newBookingHTTPServer(maxClients int, password string) *Server {
	cfg := config.DefaultConfig()
	cfg.Name = "Booking Test"
	cfg.Track = "Test Track"
	cfg.Cars = "bmw_m3_e30"
	cfg.Password = password
	cfg.MaxClients = maxClients
	cfg.PickupModeEnabled = false
	cfg.Sessions = map[string]config.SessionConfig{
		"BOOK":     {Name: "BOOK", Time: 10},
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 10},
		"RACE":     {Name: "Race", Laps: 5},
	}
	s := New(cfg, []config.Entry{
		{Index: 0, Model: "bmw_m3_e30", Skin: "alpine_white_I", DriverName: "PlayerA", Team: "TeamA", GUID: "guid-a"},
		{Index: 1, Model: "bmw_m3_e30", Skin: "Brilliant_red", DriverName: "PlayerB", Team: "TeamB", GUID: "guid-b"},
	})
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.startedAt = now
	s.sessionStarted = now
	s.clock = func() time.Time { return now }
	for i := range s.sessions {
		s.sessions[i].StartTime = 0
	}
	return s
}

func bookingRequest(handler http.Handler, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func requireHTTPBody(t *testing.T, handler http.Handler, path, want string) {
	t.Helper()
	recorder := bookingRequest(handler, path)
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Fatalf("%s response = %d %q, want 200 %q", path, recorder.Code, recorder.Body.String(), want)
	}
}

func requireOKTime(t *testing.T, handler http.Handler, path string) {
	t.Helper()
	recorder := bookingRequest(handler, path)
	body := recorder.Body.String()
	if recorder.Code != http.StatusOK || !strings.HasPrefix(body, "OK,") {
		t.Fatalf("%s response = %d %q", path, recorder.Code, body)
	}
	seconds, err := strconv.Atoi(strings.TrimPrefix(body, "OK,"))
	if err != nil || seconds < 0 || seconds > 600 {
		t.Fatalf("%s time-left response = %q", path, body)
	}
}

func jsonCarsForRequest(t *testing.T, handler http.Handler, guid string) []JSONCar {
	t.Helper()
	recorder := bookingRequest(handler, "/JSON%7C"+guid)
	if recorder.Code != http.StatusOK {
		t.Fatalf("JSON status = %d", recorder.Code)
	}
	var response jsonCarResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response.Cars
}

func TestHTTPBookingSubscriptionLifecycle(t *testing.T) {
	s := newBookingHTTPServer(3, "")
	handler := NewHTTPHandler(s)

	recorder := bookingRequest(handler, "/INFO")
	var info ServerInfo
	if err := json.Unmarshal(recorder.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if len(info.SessionTypes) != 4 || info.SessionTypes[0] != 0 || info.SessionTypes[1] != 1 || info.SessionTypes[2] != 2 || info.SessionTypes[3] != 3 {
		t.Fatalf("booking session types = %#v", info.SessionTypes)
	}
	if info.Clients != 2 {
		t.Fatalf("booking clients = %d, want 2", info.Clients)
	}
	requireHTTPBody(t, handler, "/CANJOIN|guid-a", "NO")
	requireOKTime(t, handler, "/SUB|bmw_m3_e30|SkinValue|NameValue|TeamValue|guid-new|")

	cars := jsonCarsForRequest(t, handler, "guid-new")
	if len(cars) != 3 {
		t.Fatalf("cars after subscribe = %#v", cars)
	}
	var booked *JSONCar
	for i := range cars {
		if cars[i].IsRequestedGUID {
			booked = &cars[i]
		}
	}
	if booked == nil || booked.Model != "bmw_m3_e30" || booked.Skin != "SkinValue" || booked.DriverName != "NameValue" || booked.DriverTeam != "TeamValue" || booked.IsEntryList || booked.IsConnected {
		t.Fatalf("booked car = %#v", booked)
	}
	requireHTTPBody(t, handler, "/CANJOIN|guid-new", "NO")
	requireHTTPBody(t, handler, "/UNSUB|guid-new", "OK")
	requireHTTPBody(t, handler, "/UNSUB|guid-new", "UNKNOWN GUID")
	if cars := jsonCarsForRequest(t, handler, "guid-new"); len(cars) != 2 {
		t.Fatalf("cars after unsubscribe = %#v", cars)
	}

	requireOKTime(t, handler, "/SUB%7Cbmw_m3_e30%7CEncodedSkin%7CEncodedName%7CEncodedTeam%7Cguid-encoded%7C")
	requireHTTPBody(t, handler, "/UNSUB|guid-encoded", "OK")
}

func TestHTTPBookingErrorsAndPassword(t *testing.T) {
	s := newBookingHTTPServer(3, "secret")
	handler := NewHTTPHandler(s)
	requireHTTPBody(t, handler, "/SUB", "SYNTAX_ERROR")
	requireHTTPBody(t, handler, "/SUB?guid", "SYNTAX_ERROR")
	requireHTTPBody(t, handler, "/SUB|bmw_m3_e30|Skin|Name|Team|guid-x||extra", "SYNTAX_ERROR")
	requireHTTPBody(t, handler, "/SUB|not_a_car|Skin|Name|Team|guid-x|secret", "ILLEGAL CAR,600")
	requireHTTPBody(t, handler, "/SUB|bmw_m3_e30|Skin|Name|Team|guid-x|wrong", "INCORRECT PASSWORD")
	requireHTTPBody(t, handler, "/SUB|bmw_m3_e30|Skin|Name|Team|guid-x", "INCORRECT PASSWORD")
	requireOKTime(t, handler, "/SUB|bmw_m3_e30|Skin|Name|Team|guid-x|secret")
	requireHTTPBody(t, handler, "/UNSUB|guid-x", "OK")
	requireHTTPBody(t, handler, "/UNSUB|guid-unknown|extra", "SYNTAX_ERROR")
	requireHTTPBody(t, handler, "/UNSUB", "SYNTAX_ERROR")
}

func TestHTTPBookingCapacityAndEntryRemoval(t *testing.T) {
	s := newBookingHTTPServer(1, "")
	// Leave one entry so the first booking fills the server.
	s.entries = s.entries[:1]
	s.cars = map[string]*Car{"guid-a": s.cars["guid-a"]}
	handler := NewHTTPHandler(s)
	requireHTTPBody(t, handler, "/SUB|bmw_m3_e30|Skin|Name|Team|guid-full|", "SERVER FULL")
	requireHTTPBody(t, handler, "/UNSUB|guid-a", "OK")
	if cars := jsonCarsForRequest(t, handler, "guid-a"); len(cars) != 0 {
		t.Fatalf("entry-list car remained after unsubscribe = %#v", cars)
	}
	recorder := bookingRequest(handler, "/INFO")
	var info ServerInfo
	if err := json.Unmarshal(recorder.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Clients != 0 {
		t.Fatalf("clients after entry removal = %d", info.Clients)
	}
	requireOKTime(t, handler, "/SUB|bmw_m3_e30|Skin|Name|Team|guid-full|")
	cars := jsonCarsForRequest(t, handler, "guid-full")
	if len(cars) != 1 || cars[0].IsEntryList {
		t.Fatalf("re-booked car = %#v", cars)
	}
}

func TestHTTPFixedAndPickupRoutes(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Cars = "bmw_m3_e30"
	cfg.MaxClients = 3
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 10},
		"RACE":     {Name: "Race", Laps: 5},
	}
	s := New(cfg, []config.Entry{{Index: 0, Model: "bmw_m3_e30", GUID: "guid-a"}})
	handler := NewHTTPHandler(s)
	requireHTTPBody(t, handler, "/CANJOIN|guid-a", "YES")
	requireHTTPBody(t, handler, "/CANJOIN|guid-unknown", "NO")
	requireHTTPBody(t, handler, "/CANJOIN|guid-a|extra", "")
	requireHTTPBody(t, handler, "/CANJOIN?guid-a", "")
	requireHTTPBody(t, handler, "/SUB|bmw_m3_e30|Skin|Name|Team|guid-x|", "CLOSED")
	requireHTTPBody(t, handler, "/UNSUB|guid-a", "CLOSED")

	cfg.PickupModeEnabled = true
	pickup := NewHTTPHandler(New(cfg, []config.Entry{{Index: 0, Model: "bmw_m3_e30", GUID: "guid-a"}}))
	requireHTTPBody(t, pickup, "/CANJOIN|guid-a", "YES")
	requireHTTPBody(t, pickup, "/SUB|bmw_m3_e30|Skin|Name|Team|guid-x|", "FAILED_PICKUP")
	requireHTTPBody(t, pickup, "/UNSUB|guid-a", "FAILED_PICKUP")
}
