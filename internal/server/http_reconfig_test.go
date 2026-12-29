package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func reconfigRequest(t *testing.T, handler http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	if target == "" {
		target = "/RECONFIG"
	}
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

func TestHTTPACAUTHExactGUIDAndFirstValue(t *testing.T) {
	handler := NewHTTPHandler(testServer())
	for _, test := range []struct {
		name   string
		target string
		body   string
	}{
		{name: "accepted", target: "/ACAUTH?GUID=ks1", body: "OK"},
		{name: "long GUID is denied", target: "/ACAUTH?GUID=ks1-example", body: httpDenyResponse},
		{name: "case is significant", target: "/ACAUTH?GUID=KS1", body: httpDenyResponse},
		{name: "first value wins", target: "/ACAUTH?GUID=ks1&GUID=other", body: "OK"},
		{name: "first value can deny", target: "/ACAUTH?GUID=other&GUID=ks1", body: httpDenyResponse},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := reconfigRequest(t, handler, http.MethodGet, test.target, "")
			if recorder.Code != http.StatusOK || recorder.Body.String() != test.body {
				t.Fatalf("response = %d %q, want 200 %q", recorder.Code, recorder.Body.String(), test.body)
			}
		})
	}
}

func TestHTTPACAUTHMissingGUIDRetainsOriginalPanic(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected the original missing-GUID panic")
		}
	}()
	reconfigRequest(t, NewHTTPHandler(testServer()), http.MethodGet, "/ACAUTH", "")
}

func TestHTTPReconfigOriginalResponses(t *testing.T) {
	handler := NewHTTPHandler(testServer())
	for _, test := range []struct {
		name   string
		method string
		target string
		body   string
		want   string
	}{
		{name: "missing value", method: http.MethodGet, target: "/RECONFIG", want: "ERROR: Malformed Json"},
		{name: "object", method: http.MethodGet, target: "/RECONFIG?json=%7B%7D", want: "OK"},
		{name: "null", method: http.MethodPost, body: "json=null", want: "OK"},
		{name: "empty value", method: http.MethodPost, body: "json=", want: "unexpected end of JSON input"},
		{name: "invalid JSON", method: http.MethodPost, body: "json=not-json", want: "invalid character 'o' in literal null (expecting 'u')"},
		{name: "wrong top-level type", method: http.MethodPost, body: "json=%5B%5D", want: "json: cannot unmarshal array into Go value of type main.IdleReconfigSettings"},
		{name: "repeated values", method: http.MethodPost, body: "json=%7B%7D&json=not-json", want: "ERROR: Malformed Json"},
		{name: "malformed form", method: http.MethodPost, body: "json=%zz", want: "ERROR: Malformed Json"},
		{name: "valid value survives malformed form", method: http.MethodPost, body: "json=%zz&json=%7B%7D", want: "OK"},
		{name: "wrong settings field", method: http.MethodPost, body: "json=%7B%22PracticeTimeMins%22%3A%22sixty%22%7D", want: "json: cannot unmarshal string into Go struct field IdleReconfigSettings.PracticeTimeMins of type int"},
		{name: "wrong car field", method: http.MethodPost, body: "json=%7B%22Cars%22%3A%5B%7B%22Ballast%22%3A%22heavy%22%7D%5D%7D", want: "json: cannot unmarshal string into Go struct field IdleReconfigCarEntry.Ballast of type int"},
		{name: "trailing value", method: http.MethodPost, body: "json=%7B%7D+%7B%7D", want: "invalid character '{' after top-level value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := reconfigRequest(t, handler, test.method, test.target, test.body)
			if recorder.Code != http.StatusOK || recorder.Body.String() != test.want {
				t.Fatalf("response = %d %q, want 200 %q", recorder.Code, recorder.Body.String(), test.want)
			}
		})
	}
}

func TestHTTPReconfigDoesNotApplySettings(t *testing.T) {
	s := testServer()
	before := s.Config()
	handler := NewHTTPHandler(s)
	body := "json=%7B%22Name%22%3A%22changed%22%2C%22TrackName%22%3A%22changed-track%22%2C%22PracticeTimeMins%22%3A60%2C%22Cars%22%3A%5B%7B%22Model%22%3A%22changed-car%22%7D%5D%7D"
	recorder := reconfigRequest(t, handler, http.MethodPost, "/RECONFIG", body)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "OK" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
	after := s.Config()
	if after.Name != before.Name || after.Track != before.Track || after.ConfigTrack != before.ConfigTrack || after.Cars != before.Cars {
		t.Fatalf("RECONFIG changed server configuration: before=%#v after=%#v", before, after)
	}
	if len(s.Sessions()) != len(before.Sessions) {
		t.Fatal("RECONFIG changed session configuration")
	}
}
