package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

const (
	resultSessionPractice = 1
	resultSessionQualify  = 2
	resultSessionRace     = 3
)

// sessionCarResult is the per-car state kept by the original SessionResult.
type sessionCarResult struct {
	bestLap             uint32
	bestLapCuts         uint16
	lapCount            uint32
	totalTime           uint32
	lastLap             uint32
	hasCompletedLastLap bool
}

// sessionResult keeps the ranking separately from the per-car values. The
// original ranking contains car indexes; session IDs are the stable equivalent
// for the remake's map-backed car storage.
type sessionResult struct {
	// order is the live ranking used by the remake's map-backed results.
	// bestLapRank is the original server's name for the same slice. Keeping
	// both headers pointed at one backing array makes the recovered layout
	// explicit without maintaining two independent rankings.
	order       []byte
	bestLapRank []byte
	cars        map[byte]sessionCarResult
}

func newSessionResult(cars []carListCar) *sessionResult {
	return newSessionResultFrom(nil, cars)
}

// newSessionResultFrom reproduces NewSessionResult. A new result starts with
// fresh per-car values and the no-lap sentinel. Only the ranking is carried
// over, and only when the old ranking has the same number of entries.
func newSessionResultFrom(old *sessionResult, cars []carListCar) *sessionResult {
	result := &sessionResult{cars: make(map[byte]sessionCarResult)}
	for _, car := range cars {
		result.ensure(car)
	}
	result.bestLapRank = result.order
	if old != nil && len(old.order) == len(cars) {
		result.setOrder(old.order)
	}
	return result
}

func (r *sessionResult) setOrder(order []byte) {
	r.order = append([]byte(nil), order...)
	r.bestLapRank = r.order
}

func (r *sessionResult) ensure(car carListCar) {
	if r == nil {
		return
	}
	if r.cars == nil {
		r.cars = make(map[byte]sessionCarResult)
	}
	if _, exists := r.cars[car.sessionID]; exists {
		return
	}
	r.order = append(r.order, car.sessionID)
	r.bestLapRank = r.order
	r.cars[car.sessionID] = sessionCarResult{bestLap: noLapTime}
}

func (r *sessionResult) resetCar(sessionID byte) {
	if r == nil {
		return
	}
	state := r.cars[sessionID]
	state.bestLap = noLapTime
	state.bestLapCuts = 0
	state.lapCount = 0
	state.totalTime = 0
	state.lastLap = 0
	// HasCompletedLastLap and the ranking are intentionally retained by the
	// original ResetCarResults operation.
	r.cars[sessionID] = state
}

func (r *sessionResult) sort(sessionType byte, cars []carListCar) {
	if r == nil {
		return
	}
	connected := make(map[byte]bool, len(cars))
	for _, car := range cars {
		connected[car.sessionID] = car.connected
	}
	sorter := &sessionResultSorter{result: r, connected: connected, sessionType: sessionType}
	if !sort.IsSorted(sorter) {
		legacySort(sorter)
	}
}

// sortLegacy is retained for callers that used the old lead-change path. The
// original SessionResult.Sort has the same IsSorted followed by legacy sort
// behavior for every session type.
func (r *sessionResult) sortLegacy(sessionType byte, cars []carListCar) {
	r.sort(sessionType, cars)
}

type sessionResultSorter struct {
	result      *sessionResult
	connected   map[byte]bool
	sessionType byte
}

func (s *sessionResultSorter) Len() int {
	return len(s.result.order)
}

func (s *sessionResultSorter) Swap(i, j int) {
	s.result.order[i], s.result.order[j] = s.result.order[j], s.result.order[i]
	s.result.bestLapRank = s.result.order
}

func (s *sessionResultSorter) Less(i, j int) bool {
	left := s.result.order[i]
	right := s.result.order[j]
	leftState := s.result.cars[left]
	rightState := s.result.cars[right]
	if s.sessionType == resultSessionPractice || s.sessionType == resultSessionQualify {
		if leftState.bestLap != rightState.bestLap {
			return leftState.bestLap < rightState.bestLap
		}
		return s.connected[left] && !s.connected[right]
	}
	if leftState.lapCount != rightState.lapCount {
		return leftState.lapCount > rightState.lapCount
	}
	if leftState.totalTime != rightState.totalTime {
		return leftState.totalTime < rightState.totalTime
	}
	return false
}

// jsonDriver, jsonCarDef, jsonResultLine, jsonLap and jsonResult mirror the
// field names emitted by the original encoding/json based result writer.
type jsonDriver struct {
	Name      string
	Team      string
	Nation    string
	Guid      string
	GuidsList []string
}

type jsonCarDef struct {
	CarId      uint32
	Driver     jsonDriver
	Model      string
	Skin       string
	BallastKG  float32
	Restrictor float32
}

type jsonResultLine struct {
	DriverName string
	DriverGuid string
	CarId      uint32
	CarModel   string
	BestLap    uint32
	TotalTime  uint32
	BallastKG  float32
	Restrictor float32
}

type jsonLap struct {
	DriverName string
	DriverGuid string
	CarId      uint32
	CarModel   string
	Timestamp  uint32
	LapTime    uint32
	Sectors    []uint32
	Cuts       uint32
	BallastKG  float32
	Tyre       string
	Restrictor float32
}

type jsonClientEvent struct {
	Type          string
	CarId         uint32
	Driver        jsonDriver
	OtherCarId    uint32
	OtherDriver   jsonDriver
	ImpactSpeed   float32
	WorldPosition protocol.Vec3f
	RelPosition   protocol.Vec3f
}

type jsonResult struct {
	TrackName    string
	TrackConfig  string
	Type         string
	DurationSecs uint32
	RaceLaps     uint32
	Cars         []jsonCarDef
	Result       []jsonResultLine
	Laps         []jsonLap
	Events       []jsonClientEvent
}

const (
	jsonEventCollisionCar = "COLLISION_WITH_CAR"
	jsonEventCollisionEnv = "COLLISION_WITH_ENV"
)

func jsonDriverFromCar(car carListCar) jsonDriver {
	return jsonDriver{
		Name:      car.name,
		Team:      car.team,
		Nation:    car.nation,
		Guid:      car.guid,
		GuidsList: []string{""},
	}
}

func sessionTypeName(session Session) string {
	if sessionType(session) == SessionBook {
		return "BOOK"
	}
	switch sessionWireType(session) {
	case resultSessionPractice:
		return "PRACTICE"
	case resultSessionQualify:
		return "QUALIFY"
	case resultSessionRace:
		return "RACE"
	default:
		return strings.ToUpper(session.Name)
	}
}

func newJSONResult(session Session, cfg config.Config) *jsonResult {
	return &jsonResult{
		TrackName:    cfg.Track,
		TrackConfig:  cfg.ConfigTrack,
		Type:         sessionTypeName(session),
		DurationSecs: uint32(int64(session.Time) / 1000),
		RaceLaps:     uint32(session.Laps),
	}
}

func (j *jsonResult) addLap(car carListCar, msg *protocol.LapCompletedClient, timestamp uint32) {
	if j == nil {
		return
	}
	j.Laps = append(j.Laps, jsonLap{
		DriverName: car.name,
		DriverGuid: car.guid,
		CarId:      uint32(car.sessionID),
		CarModel:   car.model,
		Timestamp:  timestamp,
		LapTime:    msg.LapTime,
		Sectors:    append([]uint32(nil), msg.Sectors...),
		Cuts:       uint32(msg.Cuts),
		BallastKG:  car.ballast,
		Tyre:       car.tyre,
		Restrictor: car.restrictor,
	})
}

func (j *jsonResult) onEndSession(cars []carListCar, result *sessionResult) {
	if j == nil {
		return
	}
	bySession := make(map[byte]carListCar, len(cars))
	j.Cars = nil
	for _, car := range cars {
		bySession[car.sessionID] = car
		j.Cars = append(j.Cars, jsonCarDef{
			CarId:      uint32(car.sessionID),
			Driver:     jsonDriverFromCar(car),
			Model:      car.model,
			Skin:       car.skin,
			BallastKG:  car.ballast,
			Restrictor: car.restrictor,
		})
	}
	j.Result = nil
	if result == nil {
		return
	}
	for _, sessionID := range result.order {
		car, ok := bySession[sessionID]
		if !ok {
			continue
		}
		state := result.cars[sessionID]
		j.Result = append(j.Result, jsonResultLine{
			DriverName: car.name,
			DriverGuid: car.guid,
			CarId:      uint32(sessionID),
			CarModel:   car.model,
			BestLap:    state.bestLap,
			TotalTime:  state.totalTime,
			BallastKG:  car.ballast,
			Restrictor: car.restrictor,
		})
	}
}

func (j *jsonResult) addCollisionEvent(car, other carListCar, event *protocol.ClientEvent) {
	if j == nil || event == nil {
		return
	}
	item := jsonClientEvent{
		Type:          jsonEventCollisionEnv,
		CarId:         uint32(car.sessionID),
		Driver:        jsonDriverFromCar(car),
		ImpactSpeed:   event.ImpactSpeed,
		WorldPosition: event.WorldPosition,
		RelPosition:   event.RelPosition,
	}
	if event.Type == protocol.ClientEventCollisionCar {
		item.Type = jsonEventCollisionCar
		item.OtherCarId = uint32(other.sessionID)
		item.OtherDriver = jsonDriverFromCar(other)
	}
	j.Events = append(j.Events, item)
}

func (s *Server) currentTime() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// millisecondsAt returns the original ks.GetTimeMillis value. The original
// subtracts ks.startTime from time.Now and divides nanoseconds by 1e6.
func (s *Server) millisecondsAt(now time.Time) int64 {
	if s.startedAt.IsZero() {
		return 0
	}
	return now.Sub(s.startedAt).Milliseconds()
}

func (s *Server) timeAtMilliseconds(value int64) time.Time {
	if s.startedAt.IsZero() {
		return time.Time{}
	}
	return s.startedAt.Add(time.Duration(value) * time.Millisecond)
}

func (s *Server) sessionStartTimeLocked() time.Time {
	if len(s.sessions) == 0 {
		return s.sessionStarted
	}
	session := s.sessions[s.currentSession]
	if session.StartTime == 0 && !s.sessionStarted.IsZero() {
		return s.sessionStarted
	}
	return s.timeAtMilliseconds(session.StartTime)
}

func (s *Server) logInfoLocked(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

// resetSessionTimingLocked resets the timing and per-car flags for the current
// session without replacing CurrentSessionResult. The original broadcasts the
// grid before installing the next result, so this separation is significant.
func (s *Server) resetSessionTimingLocked(now time.Time) {
	if len(s.sessions) == 0 {
		return
	}
	session := &s.sessions[s.currentSession]
	session.StartTime = s.millisecondsAt(now)
	session.EndTime = 0
	session.sessionOverFlag = false
	if sessionType(*session) == SessionRace {
		if session.WaitTime < 20000 {
			session.WaitTime = 20000
		}
		session.StartTime += session.WaitTime
	}
	s.sessionStarted = s.timeAtMilliseconds(session.StartTime)
	for _, car := range s.cars {
		car.Ready = false
		car.BestLap = 0
		car.BestLapCuts = 0
		car.BestLapFlag = 0
		car.HasLap = false
		car.LastLapTimestamp = 0
	}
}

// resetSessionResultLocked installs a fresh result and JSON state. When old is
// supplied, only its ranking is considered for preservation, matching
// NewSessionResult(oldSessionResult).
func (s *Server) resetSessionResultLocked(old *sessionResult) {
	if len(s.sessions) == 0 {
		return
	}
	session := s.sessions[s.currentSession]
	s.currentResult = newSessionResultFrom(old, s.carListCarsLocked())
	s.jsonResult = newJSONResult(session, s.cfg)
	s.leaderLapCount = 0
	s.targetLap = 0
	s.leaderHasCompletedLastLap = false
	s.hasSentRaceOverPacket = false
	s.dynOverTime = 0
}

// resetSessionStateLocked starts a fresh result and JSON state for the current
// session. It is used by callers that do not need the original broadcast
// ordering. Transition code uses the two helpers above explicitly.
func (s *Server) resetSessionStateLocked(now time.Time, old ...*sessionResult) {
	if len(s.sessions) == 0 {
		return
	}
	s.resetSessionTimingLocked(now)
	var previous *sessionResult
	if len(old) > 0 {
		previous = old[0]
	}
	s.resetSessionResultLocked(previous)
}

func (s *Server) ensureSessionResultLocked() []carListCar {
	cars := s.carListCarsLocked()
	if s.currentResult == nil {
		s.currentResult = newSessionResult(cars)
	}
	for _, car := range cars {
		s.currentResult.ensure(car)
	}
	if s.jsonResult == nil && len(s.sessions) > 0 {
		s.jsonResult = newJSONResult(s.sessions[s.currentSession], s.cfg)
	}
	return cars
}

func (s *Server) syncCarResultLocked(car *Car, state sessionCarResult) {
	if car == nil {
		return
	}
	car.BestLap = state.bestLap
	car.BestLapCuts = state.bestLapCuts
	car.BestLapFlag = boolByte(state.hasCompletedLastLap)
	car.HasLap = state.lapCount > 0
}

func (s *Server) resetCarResultLocked(car *Car) {
	if car == nil {
		return
	}
	s.ensureSessionResultLocked()
	s.currentResult.resetCar(car.SessionID)
	state := s.currentResult.cars[car.SessionID]
	s.syncCarResultLocked(car, state)
	if len(s.sessions) > 0 {
		s.currentResult.sort(sessionWireType(s.sessions[s.currentSession]), s.carListCarsLocked())
	}
}

func carListCarBySessionID(cars []carListCar, sessionID byte) (carListCar, bool) {
	for _, car := range cars {
		if car.sessionID == sessionID {
			return car, true
		}
	}
	return carListCar{}, false
}

func (s *Server) handleLapCompletedMessage(client *TCPClient, msg *protocol.LapCompletedClient) error {
	if client == nil || client.Car == nil || msg == nil {
		return ErrNotConnected
	}
	now := s.currentTime()
	s.mu.Lock()
	car := client.Car
	cars := s.ensureSessionResultLocked()
	s.currentResult.ensure(carFromCar(car))
	state := s.currentResult.cars[car.SessionID]

	if car.LastLapTimestamp != 0 && int64(msg.Timestamp) <= car.LastLapTimestamp {
		s.logInfoLocked("WARNING: LAPTIME DISCARDED BECAUSE TIMESTAMP=%d LASTIMESTAMP=%d CAR=%s", msg.Timestamp, car.LastLapTimestamp, car.Name)
		s.mu.Unlock()
		return nil
	}
	car.LastLapTimestamp = int64(msg.Timestamp)

	if state.hasCompletedLastLap {
		s.mu.Unlock()
		return nil
	}

	start := s.sessionStartTimeLocked()
	if !start.IsZero() && now.Before(start) {
		s.logInfoLocked("LAP REFUSED BECAUSE THE SESSION HAS NOT STARTED YET")
		s.mu.Unlock()
		return nil
	}

	broadcast := s.applyLapCompletedLocked(car, msg, now, cars)
	s.syncCarResultLocked(car, s.currentResult.cars[car.SessionID])
	if !broadcast {
		s.mu.Unlock()
		return nil
	}

	carSnapshot, ok := carListCarBySessionID(cars, car.SessionID)
	if !ok {
		carSnapshot = carFromCar(car)
	}
	var timestamp uint32
	if !s.startedAt.IsZero() {
		elapsed := now.Sub(s.startedAt).Milliseconds()
		if elapsed > 0 {
			timestamp = uint32(elapsed)
		}
	}
	s.jsonResult.addLap(carSnapshot, msg, timestamp)
	packet, err := s.marshalLapCompletedLocked(car.SessionID, msg, cars)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	s.broadcastCompletedTCP(packet)
	s.sendPluginLapCompleted(packet)
	return nil
}

// applyLapCompletedLocked ports SessionResult.OnLapCompleted. Its boolean
// result tells the caller whether the lap should be broadcast and added to the
// JSON result. The caller holds s.mu.
func (s *Server) applyLapCompletedLocked(car *Car, msg *protocol.LapCompletedClient, now time.Time, cars []carListCar) bool {
	state := s.currentResult.cars[car.SessionID]
	session := &s.sessions[s.currentSession]
	sessionType := sessionWireType(*session)
	timedRace := sessionType == resultSessionRace && isTimedRace(s.cfg)

	// The original timed-race guard runs before cut-lap handling. Timed
	// races normally have Laps set to zero, which makes this guard inert.
	if timedRace && state.lapCount < uint32(session.Laps) {
		return false
	}

	if msg.Cuts > 0 && (sessionType == resultSessionPractice || sessionType == resultSessionQualify) {
		if session.EndTime != 0 {
			state.hasCompletedLastLap = true
			s.currentResult.cars[car.SessionID] = state
			return false
		}
		// A cut lap before the end time is still shown to clients and saved
		// in JSON, but it does not change the normal result counters.
		s.currentResult.cars[car.SessionID] = state
		return true
	}

	previousLeaderLapCount := s.leaderLapCount
	state.lastLap = msg.LapTime
	if state.bestLap == 0 || msg.LapTime < state.bestLap {
		state.bestLap = msg.LapTime
		state.bestLapCuts = uint16(msg.Cuts)
	}
	state.lapCount++
	s.dynamicTrack.TotalLapCount++
	var elapsed int64
	start := s.sessionStartTimeLocked()
	if !start.IsZero() {
		lapNow := s.currentTime()
		elapsed = lapNow.Sub(start).Milliseconds()
	}
	state.totalTime = uint32(elapsed - car.Ping/2)
	if state.lapCount > previousLeaderLapCount {
		s.leaderLapCount = state.lapCount
	}
	s.currentResult.cars[car.SessionID] = state
	s.currentResult.sort(sessionType, cars)

	s.applySessionCompletionLocked(&state, session, previousLeaderLapCount, s.millisecondsAt(now))
	s.currentResult.cars[car.SessionID] = state
	return true
}

// applySessionCompletionLocked implements the session-specific completion
// transitions following a normal lap result update.
func (s *Server) applySessionCompletionLocked(state *sessionCarResult, session *Session, previousLeaderLapCount uint32, nowMilliseconds int64) {
	sessionType := sessionWireType(*session)
	timedRace := sessionType == resultSessionRace && isTimedRace(s.cfg)

	if session.sessionOverFlag {
		if !timedRace {
			state.hasCompletedLastLap = true
		} else if !s.cfg.HasExtraLap {
			if state.lapCount > previousLeaderLapCount {
				s.leaderHasCompletedLastLap = true
				state.hasCompletedLastLap = true
			} else {
				state.hasCompletedLastLap = s.leaderHasCompletedLastLap
			}
		} else if state.lapCount > previousLeaderLapCount {
			if s.targetLap == 0 {
				s.targetLap = state.lapCount + 1
			} else if state.lapCount >= s.targetLap {
				s.leaderHasCompletedLastLap = true
				state.hasCompletedLastLap = true
			}
		} else {
			state.hasCompletedLastLap = s.leaderHasCompletedLastLap
		}
	}

	if sessionType == resultSessionRace {
		if timedRace {
			if s.leaderHasCompletedLastLap && session.EndTime == 0 {
				session.EndTime = nowMilliseconds
			}
		} else if session.EndTime != 0 || (state.lapCount == uint32(session.Laps) && !state.hasCompletedLastLap) {
			state.hasCompletedLastLap = true
			if session.EndTime == 0 {
				session.EndTime = nowMilliseconds
			}
		}
	} else if session.EndTime != 0 {
		state.hasCompletedLastLap = true
	}
}

func (s *Server) marshalLapCompletedLocked(sender byte, msg *protocol.LapCompletedClient, cars []carListCar) ([]byte, error) {
	entries := s.leaderboardEntriesLocked(cars)
	grip := s.dynamicGripValueLocked()
	if grip < 0 {
		grip = 0
	}
	if grip > 1 {
		grip = 1
	}
	return protocol.MarshalLapCompletedServer(&protocol.LapCompletedServer{
		SessionID:     sender,
		LapTime:       msg.LapTime,
		Cuts:          msg.Cuts,
		Count:         byte(len(cars)),
		Entries:       entries,
		TrailingFloat: grip,
	})
}

// leaderboardEntriesLocked builds the ranked 0x49 entries shared by lap
// broadcasts and the initial state burst. The original ranking is a list of
// car indexes; session IDs are the stable equivalent in the remake.
func (s *Server) leaderboardEntriesLocked(cars []carListCar) []protocol.LapResultEntry {
	if s.currentResult == nil {
		return nil
	}
	bySession := make(map[byte]carListCar, len(cars))
	for _, car := range cars {
		bySession[car.sessionID] = car
	}
	var sessionType byte
	if len(s.sessions) > 0 {
		sessionType = sessionWireType(s.sessions[s.currentSession])
	}
	entries := make([]protocol.LapResultEntry, 0, len(s.currentResult.order))
	for _, sessionID := range s.currentResult.order {
		if _, ok := bySession[sessionID]; !ok {
			continue
		}
		state := s.currentResult.cars[sessionID]
		value := state.totalTime
		if sessionType == resultSessionPractice || sessionType == resultSessionQualify {
			value = state.bestLap
		}
		entries = append(entries, protocol.LapResultEntry{
			SessionID: sessionID,
			EntryU32:  value,
			EntryU16:  uint16(state.lapCount),
			EntryFlag: boolByte(state.hasCompletedLastLap),
		})
	}
	return entries
}

// raceOverPacketLocked returns the packet sent after the last connected car
// completes a lap-based race. The original sends it from its main session
// step, after the final 0x49 update, and only once per session.
func (s *Server) raceOverPacketLocked(cars []carListCar) ([]byte, error) {
	if len(s.sessions) == 0 {
		return nil, nil
	}
	session := s.sessions[s.currentSession]
	switch sessionType(session) {
	case SessionPractice, SessionQualify, SessionRace:
	default:
		return nil, nil
	}
	if s.currentResult == nil {
		return nil, nil
	}
	entries := make([]protocol.RaceOverEntry, 0, len(cars))
	for _, entry := range s.leaderboardEntriesLocked(cars) {
		entries = append(entries, protocol.RaceOverEntry{
			SessionID: entry.SessionID,
			EntryU32:  entry.EntryU32,
			EntryU16:  entry.EntryU16,
		})
	}
	packet, err := protocol.MarshalRaceOverServer(&protocol.RaceOverServer{
		Entries:      entries,
		TrailingFlag: boolByte(s.cfg.PickupModeEnabled || sessionType(session) != SessionRace),
	})
	if err != nil {
		return nil, err
	}
	return packet, nil
}

func (s *Server) broadcastCompletedTCP(packet []byte) {
	s.mu.RLock()
	clients := make([]*TCPClient, 0, len(s.clients))
	for client := range s.clients {
		if client.HandshakeDone {
			clients = append(clients, client)
		}
	}
	s.mu.RUnlock()
	for _, client := range clients {
		_ = sendTCP(client, packet)
	}
}

// finalizeSessionLocked sorts and materializes the result before saving it.
// The caller must hold s.mu and must not advance currentSession until this
// function returns.
func (s *Server) finalizeSessionLocked() (string, error) {
	if len(s.sessions) == 0 {
		return "", nil
	}
	cars := s.ensureSessionResultLocked()
	session := s.sessions[s.currentSession]
	s.currentResult.sort(sessionWireType(session), cars)
	s.jsonResult.onEndSession(cars, s.currentResult)
	if len(s.jsonResult.Laps) == 0 {
		s.logInfoLocked("Session has 0 laps, will not save json")
		return "", nil
	}
	filename := fmt.Sprintf("%s_%s.json", s.currentTime().Format("2006_01_02_15_04"), s.jsonResult.Type)
	path := filepath.Join(s.resultsDir, filename)
	s.logInfoLocked("Saving session json file: %s", path)
	data, err := json.MarshalIndent(s.jsonResult, "", "\t")
	if err != nil {
		return path, err
	}
	file, err := os.Create(path)
	if err != nil {
		return path, err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return path, err
	}
	if err := file.Close(); err != nil {
		return path, err
	}
	return path, nil
}
