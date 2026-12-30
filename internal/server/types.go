package server

import (
	"fmt"
	"io"
	"log"
	"net"
	"strings"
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
	LastPingTime      int64
	TimeOffset        int64
	TargetTimeOffset  int64
	PingCache         [50]int64
	PingCacheIndex    int
	PingStarted       bool
	P2PCount          uint16
	P2PControl        byte
	BestLap           uint32
	BestLapCuts       uint16
	BestLapFlag       byte
	HasLap            bool
	LastLapTimestamp  int64
	Checksums         [][16]byte
	ChecksumsReceived bool
	Damage            [5]float32
	MandatoryPit      byte
	TyreCompound      string
	IsEntryList       bool
	Booked            bool
}

// WeatherState is the current server weather used by the 0x78 message.
type WeatherState struct {
	Ambient       float32
	Road          float32
	Graphics      string
	WindSpeed     int16
	WindDirection int16
}

// SessionType is the public session number used by ACP and the lobby.
type SessionType int32

const (
	SessionBook     SessionType = 0
	SessionPractice SessionType = 1
	SessionQualify  SessionType = 2
	SessionRace     SessionType = 3
)

// OpenEntryListMode mirrors main.OpenEntryListMode in the original binary.
type OpenEntryListMode = config.OpenEntryListMode

const (
	OpenEntryListClosed         = config.OpenEntryListClosed
	OpenEntryListOpen           = config.OpenEntryListOpen
	OpenEntryListOpenAfterStart = config.OpenEntryListOpenAfterStart
)

// Session is the recovered session state. Time is in minutes, while StartTime,
// EndTime, and WaitTime are milliseconds on the server's monotonic millisecond
// clock. The clock starts at Server.startedAt, matching ks.startTime in the
// original binary.
type Session struct {
	Name            string
	Index           int
	Type            SessionType
	Time            int64
	Laps            uint32
	WaitTime        int64
	IsEntryListOpen OpenEntryListMode
	StartTime       int64
	EndTime         int64
	sessionOverFlag bool

	// These fields are used by the remake's session and admin wire codecs.
	DynamicGrip float32
	TimeDelta   int64
	Grid        []byte
}

// TCPClient is a connected TCP stream. Send receives an unpacketized ACP
// payload and is responsible for adding the TCP length prefix when necessary.
type TCPClient struct {
	GUID          string
	RemoteAddr    string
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
	mu                        sync.RWMutex
	cfg                       config.Config
	entries                   []config.Entry
	cars                      map[string]*Car
	clients                   map[*TCPClient]struct{}
	sessions                  []Session
	currentSession            int
	startedAt                 time.Time
	sessionStarted            time.Time
	lastRaceStart             time.Time
	realtimeInterval          uint16
	udpSender                 func(*net.UDPAddr, []byte) error
	pluginSender              func(*net.UDPAddr, []byte) error
	blacklist                 map[string]struct{}
	blacklistOrder            []string
	blacklistPath             string
	connectionInProcess       int
	logger                    *log.Logger
	randomSeed                uint32
	dynamicGrip               float32
	weather                   WeatherState
	drsZones                  []protocol.DRSZone
	initialStateSent          map[*TCPClient]struct{}
	currentVote               *voteState
	removedEntries            map[string]struct{}
	checksums                 []checksumDefinition
	carChecksums              map[string][]byte
	currentResult             *sessionResult
	previousResults           []*sessionResult
	jsonResult                *jsonResult
	resultsDir                string
	clock                     func() time.Time
	mustInvertGrid            bool
	isLastRaceInverted        bool
	stopRequested             bool
	stopFunc                  func()
	leaderLapCount            uint32
	targetLap                 uint32
	leaderHasCompletedLastLap bool
	hasSentRaceOverPacket     bool
	dynOverTime               int64
}

func New(cfg config.Config, entries []config.Entry) *Server {
	now := time.Now()
	s := &Server{
		cfg:              cfg,
		entries:          append([]config.Entry(nil), entries...),
		cars:             make(map[string]*Car),
		clients:          make(map[*TCPClient]struct{}),
		initialStateSent: make(map[*TCPClient]struct{}),
		removedEntries:   make(map[string]struct{}),
		blacklist:        make(map[string]struct{}),
		blacklistPath:    "blacklist.txt",
		logger:           log.New(io.Discard, "", 0),
		startedAt:        now,
		lastRaceStart:    now,
		resultsDir:       "results",
		clock:            time.Now,
	}
	s.sessions = makeSessions(cfg.Sessions)
	s.sessionStarted = now
	s.randomSeed = newRandomSeed()
	s.dynamicGrip = initialDynamicGrip(cfg, s.randomSeed)
	s.weather = makeWeatherState(cfg, s.randomSeed)
	s.drsZones = loadDRSZones(cfg)
	for _, entry := range entries {
		key := entry.GUID
		if key == "" {
			key = fmt.Sprintf("\x00entry-%d", entry.Index)
		}
		s.cars[key] = &Car{
			SessionID:   byte(entry.Index),
			GUID:        entry.GUID,
			Name:        entry.DriverName,
			Team:        entry.Team,
			Model:       entry.Model,
			Skin:        entry.Skin,
			Spectator:   entry.SpectatorMode,
			Ballast:     entry.Ballast,
			Restrictor:  entry.Restrictor,
			P2PCount:    0xFFFF,
			IsEntryList: true,
		}
	}
	if cfg.PickupModeEnabled && (cfg.MaxClients < 0 || cfg.MaxClients > len(entries)) {
		s.logInfo("entry list/car count mismatch: MAX_CLIENTS=%d cars=%d", cfg.MaxClients, len(s.cars))
		s.cfg.MaxClients = len(entries)
	}
	s.initChecksums(cfg, entries)
	s.loadBlacklist()
	s.resetSessionStateLocked(now)
	return s
}

func makeSessions(configured map[string]config.SessionConfig) []Session {
	order := []string{"PRACTICE", "QUALIFY", "RACE"}
	if _, hasBooking := configured["BOOK"]; hasBooking {
		order = []string{"BOOK", "PRACTICE", "QUALIFY", "RACE"}
	}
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
		if (name == "PRACTICE" || name == "QUALIFY") && cfg.Time == 0 {
			// The original omits zero-time Practice and Qualify sections.
			// Race is different: TIME=0 is the normal lap-based race form.
			continue
		}
		sessionType := sessionTypeForName(name)
		isOpen := cfg.IsOpen
		if !cfg.IsOpenSet && (name == "PRACTICE" || name == "QUALIFY") {
			isOpen = OpenEntryListOpen
		}
		sessions = append(sessions, Session{
			Name:            cfg.Name,
			Index:           len(sessions),
			Type:            sessionType,
			Time:            int64(clampInt(cfg.Time, 0, 65535)),
			Laps:            uint32(clampInt(cfg.Laps, 0, 65535)),
			WaitTime:        int64(pluginWaitTimeMilliseconds(cfg.WaitTime)),
			IsEntryListOpen: isOpen,
		})
	}
	if len(sessions) == 0 {
		sessions = append(sessions, Session{Name: "Practice", Type: SessionPractice, Time: 600, IsEntryListOpen: OpenEntryListOpen})
	}
	return sessions
}

func sessionTypeForName(name string) SessionType {
	switch strings.ToUpper(name) {
	case "BOOK":
		return SessionBook
	case "PRACTICE":
		return SessionPractice
	case "QUALIFY":
		return SessionQualify
	case "RACE":
		return SessionRace
	default:
		return SessionBook
	}
}

// sessionType returns the numeric public type. The display name is not a
// fallback: UDP plugins can rename a session while changing its numeric type.
func sessionType(session Session) SessionType {
	return session.Type
}

// sessionWireType returns the public ACP/lobby session number.
func sessionWireType(session Session) byte {
	return byte(sessionType(session))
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
	return s.connectedCarCountLocked()
}

func (s *Server) connectedCarCountLocked() int {
	count := 0
	for _, car := range s.cars {
		if car != nil && car.Conn != nil && car.Conn.HandshakeDone {
			count++
		}
	}
	return count
}

func (s *Server) connectedCarsLocked() []*Car {
	cars := make([]*Car, 0)
	for _, car := range s.cars {
		if car != nil && car.Conn != nil && car.Conn.HandshakeDone {
			cars = append(cars, car)
		}
	}
	return cars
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
	if client.Car != nil {
		if client.Car.Conn != client {
			s.mu.Unlock()
			return
		}
		client.Car.Conn = nil
		client.Car.Connected = false
		client.Car.PingStarted = false
		client.Car.LastPingTime = 0
	}
	s.mu.Unlock()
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
	return s.timeLeftLocked()
}

func (s *Server) infoTimeLeft() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.infoTimeLeftLocked()
}

func (s *Server) timeLeftLocked() uint32 {
	session := s.sessions[s.currentSession]
	switch sessionType(session) {
	case SessionBook, SessionPractice, SessionQualify:
	default:
		return 0
	}
	now := s.millisecondsAt(s.currentTime())
	start := session.StartTime
	if start == 0 && !s.sessionStarted.IsZero() {
		start = s.millisecondsAt(s.sessionStarted)
	}
	remaining := session.Time*60000 - (now - start)
	return uint32(remaining)
}

// infoTimeLeftLocked is the separate /INFO calculation. Unlike Session.TimeLeft,
// it is expressed in seconds and includes a Race wait through StartTime.
func (s *Server) infoTimeLeftLocked() int {
	if len(s.sessions) == 0 {
		return 0
	}
	session := s.sessions[s.currentSession]
	now := s.millisecondsAt(s.currentTime())
	start := session.StartTime
	if start == 0 && !s.sessionStarted.IsZero() {
		start = s.millisecondsAt(s.sessionStarted)
	}
	return int((session.Time*60000 - (now - start)) / 1000)
}

func (s *Server) timeLeftSecondsLocked() uint32 {
	return s.timeLeftLocked() / 1000
}
