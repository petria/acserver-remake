package server

import (
	"io"
	"log"
	"net"
	"sync"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

// Car is the server-side state associated with one connected driver.
type Car struct {
	SessionID         byte
	GUID              string
	Name              string
	Team              string
	Nation            string
	Model             string
	Skin              string
	Spectator         bool
	Ballast           float32
	Restrictor        float32
	Connected         bool
	Conn              *TCPClient
	Ready             bool
	UDPAddr           string
	LastUpdate        protocol.CarUpdate
	PluginLastUpdate  time.Time
	LastSeen          time.Time
	Ping              int64
	TimeOffset        int64
	TargetTimeOffset  int64
	PingCache         [50]int64
	PingCacheIndex    int
	PingStarted       bool
	NextPing          time.Time
	P2PCount          uint16
	P2PControl        byte
	BestLap           uint32
	BestLapCuts       uint16
	BestLapFlag       byte
	HasLap            bool
	Checksums         [][16]byte
	ChecksumsReceived bool
}

// WeatherState is the current server weather used by the 0x78 message.
type WeatherState struct {
	Ambient       float32
	Road          float32
	Graphics      string
	WindSpeed     int16
	WindDirection int16
}

// Session is the wire-facing session state used by the recovered 0x4A codec.
type Session struct {
	Name        string
	Index       byte
	Type        byte
	Time        uint16
	Laps        uint16
	WaitTime    uint16
	DynamicGrip float32
	TimeDelta   int64
	Grid        []byte
}

// TCPClient is a connected TCP stream. Send receives an unpacketized ACP
// payload and is responsible for adding the TCP length prefix when necessary.
type TCPClient struct {
	GUID          string
	Car           *Car
	Pickup        bool
	Admin         bool
	HandshakeDone bool
	Send          func([]byte) error
	Close         func() error
	sendMu        sync.Mutex
}

// Server owns the mutable state shared by TCP, UDP, and HTTP handlers.
type Server struct {
	mu                  sync.RWMutex
	cfg                 config.Config
	entries             []config.Entry
	cars                map[string]*Car
	clients             map[*TCPClient]struct{}
	sessions            []Session
	currentSession      int
	startedAt           time.Time
	sessionStarted      time.Time
	realtimeInterval    uint16
	udpSender           func(*net.UDPAddr, []byte) error
	pluginSender        func(*net.UDPAddr, []byte) error
	pluginHelloPending  bool
	blacklist           map[string]struct{}
	blacklistOrder      []string
	blacklistPath       string
	connectionInProcess int
	logger              *log.Logger
	randomSeed          uint32
	dynamicGrip         float32
	weather             WeatherState
	drsZones            []protocol.DRSZone
	initialStateSent    map[*TCPClient]struct{}
}

func New(cfg config.Config, entries []config.Entry) *Server {
	now := time.Now()
	s := &Server{
		cfg:              cfg,
		entries:          append([]config.Entry(nil), entries...),
		cars:             make(map[string]*Car),
		clients:          make(map[*TCPClient]struct{}),
		initialStateSent: make(map[*TCPClient]struct{}),
		blacklist:        make(map[string]struct{}),
		blacklistPath:    "blacklist.txt",
		logger:           log.New(io.Discard, "", 0),
		startedAt:        now,
	}
	s.sessions = makeSessions(cfg.Sessions)
	s.sessionStarted = now
	s.randomSeed = newRandomSeed()
	s.dynamicGrip = initialDynamicGrip(cfg, s.randomSeed)
	s.weather = makeWeatherState(cfg, s.randomSeed)
	s.drsZones = loadDRSZones(cfg)
	for _, entry := range entries {
		if entry.GUID == "" {
			continue
		}
		s.cars[entry.GUID] = &Car{
			SessionID:  byte(entry.Index),
			GUID:       entry.GUID,
			Name:       entry.DriverName,
			Team:       entry.Team,
			Model:      entry.Model,
			Skin:       entry.Skin,
			Spectator:  entry.SpectatorMode,
			Ballast:    entry.Ballast,
			Restrictor: entry.Restrictor,
			P2PCount:   0xFFFF,
		}
	}
	s.loadBlacklist()
	return s
}

func makeSessions(configured map[string]config.SessionConfig) []Session {
	order := []string{"PRACTICE", "QUALIFY", "RACE"}
	seen := make(map[string]bool)
	for _, name := range order {
		if _, ok := configured[name]; ok {
			seen[name] = true
		}
	}
	extra := make([]string, 0)
	for name := range configured {
		if !seen[name] {
			extra = append(extra, name)
		}
	}
	sortStrings(extra)
	order = append(order, extra...)
	sessions := make([]Session, 0, len(order))
	for _, name := range order {
		cfg, ok := configured[name]
		if !ok {
			continue
		}
		sessions = append(sessions, Session{
			Name:     cfg.Name,
			Index:    byte(len(sessions)),
			Type:     byte(len(sessions)),
			Time:     uint16(clampInt(cfg.Time, 0, 65535)),
			Laps:     uint16(clampInt(cfg.Laps, 0, 65535)),
			WaitTime: uint16(pluginWaitTimeMilliseconds(cfg.WaitTime)),
		})
	}
	if len(sessions) == 0 {
		sessions = append(sessions, Session{Name: "Practice", Time: 600})
	}
	return sessions
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func (s *Server) SetLogger(logger *log.Logger) {
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	s.mu.Lock()
	s.logger = logger
	s.mu.Unlock()
}

func (s *Server) Config() config.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Server) Entries() []config.Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]config.Entry(nil), s.entries...)
}

func (s *Server) Sessions() []Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Session(nil), s.sessions...)
}

func (s *Server) CurrentSession() Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessions[s.currentSession]
}

func (s *Server) CarByGUID(guid string) *Car {
	return s.findCarByDriverGUID(guid)
}

func (s *Server) Cars() []*Car {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cars := make([]*Car, 0, len(s.cars))
	for _, car := range s.cars {
		cars = append(cars, car)
	}
	return cars
}

// ConnectedCarCount returns the number of cars with an active connection.
func (s *Server) ConnectedCarCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, car := range s.cars {
		if car.Connected {
			count++
		}
	}
	return count
}

func (s *Server) RegisterClient(client *TCPClient) {
	s.mu.Lock()
	s.clients[client] = struct{}{}
	if client.Car != nil {
		client.Car.Conn = client
	}
	s.mu.Unlock()
}

func (s *Server) UnregisterClient(client *TCPClient) {
	s.mu.Lock()
	delete(s.clients, client)
	delete(s.initialStateSent, client)
	wasConnected := false
	if client.Car != nil {
		if client.Car.Conn == client {
			client.Car.Conn = nil
		}
		wasConnected = client.Car.Connected
		client.Car.Connected = false
		client.Car.PingStarted = false
		client.Car.NextPing = time.Time{}
	}
	s.mu.Unlock()
	if wasConnected {
		s.sendPluginConnection(pluginConnectionClose, client.Car)
	}
}

func (s *Server) SetUDPSender(sender func(*net.UDPAddr, []byte) error) {
	s.mu.Lock()
	s.udpSender = sender
	s.mu.Unlock()
}

func (s *Server) SetPluginSender(sender func(*net.UDPAddr, []byte) error) {
	s.mu.Lock()
	s.pluginSender = sender
	s.mu.Unlock()
}

func (s *Server) TimeLeft() uint32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	session := s.sessions[s.currentSession]
	if session.Time == 0 {
		return 0
	}
	remaining := time.Duration(session.Time)*time.Minute - time.Since(s.sessionStarted)
	if remaining <= 0 {
		return 0
	}
	return uint32(remaining / time.Second)
}
