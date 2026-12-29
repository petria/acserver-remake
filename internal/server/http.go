package server

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"

	"acserver/internal/config"
)

// ServerInfo is the public, non-sensitive information returned by /INFO.
// Its field names and types follow the original server's JSONServerInfo.
type ServerInfo struct {
	IP           string    `json:"ip"`
	Port         int       `json:"port"`
	Cport        int       `json:"cport"`
	Name         string    `json:"name"`
	Clients      int       `json:"clients"`
	MaxClients   int       `json:"maxclients"`
	Track        string    `json:"track"`
	Cars         []string  `json:"cars"`
	TimeOfDay    float32   `json:"timeofday"`
	Session      int       `json:"session"`
	SessionTypes []int     `json:"sessiontypes"`
	Durations    []int     `json:"durations"`
	TimeLeft     int       `json:"timeleft"`
	Country      [2]string `json:"country"`
	Pass         bool      `json:"pass"`
	Timestamp    int       `json:"timestamp"`
	JSON         any       `json:"json"`
	L            bool      `json:"l"`
	Pickup       bool      `json:"pickup"`
	TCPPort      int       `json:"tport"`
	Timed        bool      `json:"timed"`
	Extra        bool      `json:"extra"`
	Pit          bool      `json:"pit"`
	Inverted     int       `json:"inverted"`
}

// JSONCar is the public car description returned by /JSON|GUID.
type JSONCar struct {
	Model           string
	Skin            string
	DriverName      string
	DriverTeam      string
	DriverNation    string
	IsConnected     bool
	IsRequestedGUID bool
	IsEntryList     bool
}

type jsonCarResponse struct {
	Cars []JSONCar
}

func makeServerInfo(s *Server) ServerInfo {
	cfg := s.Config()
	sessions := s.Sessions()
	sessionTypes := make([]int, 0, len(sessions))
	durations := make([]int, 0, len(sessions))
	timedRace := isTimedRace(cfg)
	for _, session := range sessions {
		sessionNumber := int(sessionWireType(session))
		sessionTypes = append(sessionTypes, sessionNumber)
		duration := int(session.Time)
		if sessionNumber == 3 && !timedRace {
			duration = int(session.Laps)
		}
		durations = append(durations, duration)
	}

	cars := make([]string, 0)
	if carList := lobbyCars(cfg); carList != "" {
		cars = configuredCars(cfg)
	}
	clients := len(makeJSONCars(s, ""))
	if cfg.PickupModeEnabled {
		clients = s.ConnectedCarCount()
	}
	currentSession := s.CurrentSession()
	return ServerInfo{
		IP:           "",
		Port:         cfg.UDPPort,
		Cport:        cfg.HTTPPort,
		Name:         cfg.Name,
		Clients:      clients,
		MaxClients:   cfg.MaxClients,
		Track:        lobbyTrackName(cfg),
		Cars:         cars,
		TimeOfDay:    cfg.SunAngle,
		Session:      int(currentSession.Index),
		SessionTypes: sessionTypes,
		Durations:    durations,
		TimeLeft:     s.infoTimeLeft(),
		Country:      [2]string{"na", "na"},
		Pass:         cfg.Password != "",
		Timestamp:    0,
		JSON:         nil,
		L:            false,
		Pickup:       cfg.PickupModeEnabled,
		TCPPort:      cfg.TCPPort,
		Timed:        timedRace,
		Extra:        cfg.HasExtraLap,
		Pit:          cfg.PitWindowEnd != 0,
		Inverted:     cfg.ReversedGridPositions,
	}
}

func makeJSONCars(s *Server, requestedGUID string) []JSONCar {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cars := make([]JSONCar, 0, len(s.entries)+len(s.cars))
	carsByGUID := make(map[string]*Car, len(s.cars))
	for _, car := range s.cars {
		if car.GUID != "" {
			carsByGUID[car.GUID] = car
		}
	}
	seen := make(map[*Car]struct{})
	jsonCarFromEntry := func(entry config.Entry) JSONCar {
		return JSONCar{
			Model:           entry.Model,
			Skin:            entry.Skin,
			DriverName:      entry.DriverName,
			DriverTeam:      entry.Team,
			IsRequestedGUID: entry.GUID == requestedGUID,
			IsEntryList:     true,
		}
	}
	jsonCarFromCar := func(car *Car) JSONCar {
		return JSONCar{
			Model:           car.Model,
			Skin:            car.Skin,
			DriverName:      car.Name,
			DriverTeam:      car.Team,
			DriverNation:    car.Nation,
			IsConnected:     car.Connected,
			IsRequestedGUID: car.GUID == requestedGUID,
			IsEntryList:     car.IsEntryList && !car.Booked,
		}
	}
	for _, entry := range s.entries {
		if entry.GUID != "" {
			if _, removed := s.removedEntries[entry.GUID]; removed {
				continue
			}
		}
		item := jsonCarFromEntry(entry)
		if entry.GUID != "" {
			if car := carsByGUID[entry.GUID]; car != nil {
				item = jsonCarFromCar(car)
				item.IsEntryList = !car.Booked
				item.IsRequestedGUID = entry.GUID == requestedGUID
				seen[car] = struct{}{}
			}
		}
		cars = append(cars, item)
	}
	for _, car := range s.cars {
		if car.GUID == "" {
			continue
		}
		if _, ok := seen[car]; ok {
			continue
		}
		cars = append(cars, jsonCarFromCar(car))
	}
	if maxClients := s.cfg.MaxClients; maxClients >= 0 && len(cars) > maxClients {
		cars = cars[:maxClients]
	}
	return cars
}

func serveJSONCars(w http.ResponseWriter, s *Server, requestedGUID string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	data, err := json.Marshal(jsonCarResponse{Cars: makeJSONCars(s, requestedGUID)})
	if err == nil {
		_, _ = w.Write(data)
	}
}

// NewHTTPHandler exposes the recovered HTTP surface.
func NewHTTPHandler(s *Server) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if isHTTPRoute(r.URL.Path, "/SUB") {
			serveHTTPSubscribe(w, r, s)
			return
		}
		if isHTTPRoute(r.URL.Path, "/UNSUB") {
			serveHTTPUnsubscribe(w, r, s)
			return
		}
		if isHTTPRoute(r.URL.Path, "/CANJOIN") {
			serveHTTPCanJoin(w, r, s)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/JSON|") {
			serveJSONCars(w, s, strings.TrimPrefix(r.URL.Path, "/JSON|"))
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		cfg := s.Config()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, "<html><body><h1>%s</h1><p>Track: %s</p></body></html>", html.EscapeString(cfg.Name), html.EscapeString(cfg.Track))
	})
	mux.HandleFunc("/INFO", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		data, err := json.Marshal(makeServerInfo(s))
		if err == nil {
			_, _ = w.Write(data)
		}
	})
	mux.HandleFunc("/JSON", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	})
	mux.HandleFunc("/ENTRY", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintln(w, "<html><body><table><tr><th>Car</th><th>Driver</th><th>Team</th></tr>")
		for _, entry := range s.Entries() {
			_, _ = fmt.Fprintf(w, "<tr><td>%s</td><td>%s</td><td>%s</td></tr>", html.EscapeString(entry.Model), html.EscapeString(entry.DriverName), html.EscapeString(entry.Team))
		}
		_, _ = fmt.Fprintln(w, "</table></body></html>")
	})
	mux.HandleFunc("/ACAUTH", func(w http.ResponseWriter, r *http.Request) {
		serveHTTPACAUTH(w, r)
	})
	mux.HandleFunc("/RECONFIG", func(w http.ResponseWriter, r *http.Request) {
		serveHTTPReconfig(w, r)
	})
	return mux
}
