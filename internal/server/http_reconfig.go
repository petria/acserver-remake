package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const httpDenyResponse = "DENY|Sorry, you are too stupid to join here"

// IdleReconfigCarEntry and IdleReconfigSettings describe the JSON accepted by
// the original /RECONFIG endpoint. The endpoint validates this value but does
// not apply it to the running server.
type IdleReconfigCarEntry struct {
	Model      string
	Skin       string
	Ballast    int
	Restrictor int
}

type IdleReconfigSettings struct {
	Name             string
	TrackName        string
	TrackConfig      string
	PracticeTimeMins int
	QualifyTimeMins  int
	RaceLaps         int
	Cars             []IdleReconfigCarEntry
}

var idleReconfigCarFieldError = regexp.MustCompile(`IdleReconfigSettings\.Cars\.[0-9]+\.([A-Za-z0-9_]+)`)

func serveHTTPACAUTH(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// The original indexes the first GUID without checking whether the query
	// key exists. Keep that request-level behavior; net/http recovers the panic
	// and closes only this connection.
	guid := r.URL.Query()["GUID"][0]
	if guid == "ks1" {
		_, _ = fmt.Fprint(w, "OK")
		return
	}
	_, _ = fmt.Fprint(w, httpDenyResponse)
}

func serveHTTPReconfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// ParseForm errors are intentionally ignored by the original handler. It
	// examines whatever values were parsed before the error.
	_ = r.ParseForm()
	values := r.Form["json"]
	if len(values) != 1 {
		_, _ = fmt.Fprint(w, "ERROR: Malformed Json")
		return
	}

	var settings IdleReconfigSettings
	if err := json.Unmarshal([]byte(values[0]), &settings); err != nil {
		// The reference binary was built from package main. encoding/json
		// includes the Go package name in top-level type errors, so retain the
		// wire-visible text while keeping this implementation in package server.
		message := strings.ReplaceAll(err.Error(), "server.IdleReconfigSettings", "main.IdleReconfigSettings")
		message = strings.ReplaceAll(message, "server.IdleReconfigCarEntry", "main.IdleReconfigCarEntry")
		message = idleReconfigCarFieldError.ReplaceAllString(message, "IdleReconfigCarEntry.$1")
		_, _ = fmt.Fprint(w, message)
		return
	}
	_, _ = fmt.Fprint(w, "OK")
}
