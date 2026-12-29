package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"acserver/internal/config"
)

func testServer() *Server {
	cfg := config.DefaultConfig()
	cfg.Name = "Test Server"
	cfg.Track = "Test Track"
	cfg.Cars = "car_a"
	cfg.Password = "do-not-expose"
	cfg.PickupModeEnabled = true
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 10},
		"RACE":     {Name: "Race", Laps: 5},
	}
	return New(cfg, []config.Entry{{Index: 0, Model: "car_a", DriverName: "Driver <One>", GUID: "guid-a"}})
}

func TestHTTPInfoAndEntry(t *testing.T) {
	s := testServer()
	handler := NewHTTPHandler(s)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/INFO", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("INFO status = %d", recorder.Code)
	}
	if strings.HasSuffix(recorder.Body.String(), "\n") {
		t.Fatal("INFO response has a trailing newline")
	}
	var info ServerInfo
	if err := json.Unmarshal(recorder.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Name != "Test Server" || len(info.Cars) != 1 || info.Cars[0] != "car_a" {
		t.Fatalf("INFO = %#v", info)
	}
	if info.Port != 9600 || info.Cport != 8081 || info.TCPPort != 9600 {
		t.Fatalf("INFO ports = %#v", info)
	}
	if len(info.SessionTypes) != 3 || info.SessionTypes[0] != 1 || info.SessionTypes[1] != 2 || info.SessionTypes[2] != 3 {
		t.Fatalf("INFO session types = %#v", info.SessionTypes)
	}
	if len(info.Durations) != 3 || info.Durations[0] != 10 || info.Durations[1] != 10 || info.Durations[2] != 5 {
		t.Fatalf("INFO durations = %#v", info.Durations)
	}
	if !info.Pass || !info.Pickup {
		t.Fatalf("INFO flags = %#v", info)
	}
	if strings.Contains(recorder.Body.String(), "do-not-expose") {
		t.Fatal("INFO exposed a password")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ip", "port", "cport", "name", "clients", "maxclients", "track", "cars", "timeofday", "session", "sessiontypes", "durations", "timeleft", "country", "pass", "timestamp", "json", "l", "pickup", "tport", "timed", "extra", "pit", "inverted"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("INFO missing key %q", key)
		}
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ENTRY", nil))
	if !strings.Contains(recorder.Body.String(), "Driver &lt;One&gt;") {
		t.Fatalf("ENTRY did not escape HTML: %s", recorder.Body.String())
	}
}

func TestHTTPAuthAndReconfig(t *testing.T) {
	handler := NewHTTPHandler(testServer())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ACAUTH?GUID=ks1", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "OK" {
		t.Fatalf("ACAUTH response = %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ACAUTH?GUID=other", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != httpDenyResponse {
		t.Fatalf("ACAUTH denial = %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/RECONFIG", strings.NewReader("json=%7B%7D"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "OK" {
		t.Fatalf("RECONFIG status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/RECONFIG", strings.NewReader("json=not-json"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "invalid character 'o' in literal null (expecting 'u')" {
		t.Fatalf("malformed RECONFIG = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestHTTPRoutesRejectPickupMode(t *testing.T) {
	handler := NewHTTPHandler(testServer())
	for _, route := range []string{
		"/SUB|car_a|Skin|Name|Team|guid-new|",
		"/UNSUB|guid-a",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, route, nil))
		if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != "FAILED_PICKUP" {
			t.Fatalf("%s response = %d %q", route, recorder.Code, recorder.Body.String())
		}
	}
}

func TestHTTPJSONCars(t *testing.T) {
	handler := NewHTTPHandler(testServer())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/JSON%7Cguid-a", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("JSON status = %d", recorder.Code)
	}
	if strings.HasSuffix(recorder.Body.String(), "\n") {
		t.Fatal("JSON response has a trailing newline")
	}
	var response jsonCarResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Cars) != 1 {
		t.Fatalf("JSON cars = %#v", response.Cars)
	}
	car := response.Cars[0]
	if car.Model != "car_a" || car.DriverName != "Driver <One>" || !car.IsRequestedGUID || !car.IsEntryList || car.IsConnected {
		t.Fatalf("JSON car = %#v", car)
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/JSON%7Cunknown", nil))
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Cars[0].IsRequestedGUID {
		t.Fatal("unknown GUID marked as requested")
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/JSON", nil))
	if recorder.Code != http.StatusOK || recorder.Body.Len() != 0 {
		t.Fatalf("plain JSON response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestHTTPJSONCarsHonorsMaxClients(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxClients = 1
	cfg.Cars = "car_a;car_b"
	s := New(cfg, []config.Entry{
		{Index: 0, Model: "car_a", GUID: "guid-a"},
		{Index: 1, Model: "car_b", GUID: "guid-b"},
	})
	recorder := httptest.NewRecorder()
	NewHTTPHandler(s).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/JSON%7Cguid-a", nil))
	var response jsonCarResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Cars) != 1 || response.Cars[0].Model != "car_a" {
		t.Fatalf("JSON cars = %#v", response.Cars)
	}
}
