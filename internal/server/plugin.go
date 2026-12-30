package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"

	"acserver/internal/protocol"
)

var (
	ErrPluginNotConfigured = errors.New("server: UDP plugin is not configured")
	ErrPluginSource        = errors.New("server: UDP plugin source does not match configuration")
)

const PluginProtocolVersion byte = 0x04

type pluginMessage struct {
	addr    *net.UDPAddr
	payload []byte
}

// pluginRequestReader reproduces the original plugin decoder's treatment of
// malformed requests. Numeric reads ignore errors and leave their zero value,
// while trailing bytes are left unread. The original UDP receive path also
// accepts the fixed-size buffers used by the C# example.
type pluginRequestReader struct {
	reader *bytes.Reader
}

func newPluginRequestReader(data []byte) *pluginRequestReader {
	return &pluginRequestReader{reader: bytes.NewReader(data)}
}

func (r *pluginRequestReader) readByte() byte {
	var value byte
	_ = binary.Read(r.reader, binary.LittleEndian, &value)
	return value
}

func (r *pluginRequestReader) readUint16() uint16 {
	var value uint16
	_ = binary.Read(r.reader, binary.LittleEndian, &value)
	return value
}

func (r *pluginRequestReader) readInt16() int16 {
	var value int16
	_ = binary.Read(r.reader, binary.LittleEndian, &value)
	return value
}

func (r *pluginRequestReader) readUint32() uint32 {
	var value uint32
	_ = binary.Read(r.reader, binary.LittleEndian, &value)
	return value
}

func (r *pluginRequestReader) readStringW() string {
	length := r.readByte()
	runes := make([]rune, int(length))
	_ = binary.Read(r.reader, binary.LittleEndian, runes)
	return string(runes)
}

func (s *Server) pluginSourceAllowed(addr *net.UDPAddr) error {
	cfg := s.Config()
	if cfg.UDPPluginAddress == "" {
		return ErrPluginNotConfigured
	}
	expected, err := net.ResolveUDPAddr("udp", cfg.UDPPluginAddress)
	if err != nil {
		return fmt.Errorf("server: invalid UDP plugin address: %w", err)
	}
	if expected.Port != addr.Port || !expected.IP.Equal(addr.IP) {
		return ErrPluginSource
	}
	return nil
}

// HandlePluginUDPPacket handles the recovered plugin control messages.
func (s *Server) HandlePluginUDPPacket(addr *net.UDPAddr, data []byte) ([][]byte, error) {
	if err := s.pluginSourceAllowed(addr); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, nil
	}
	reader := newPluginRequestReader(data[1:])
	switch data[0] {
	case 0x38:
		response, err := protocol.MarshalUDPPacket(0x38, []byte{PluginProtocolVersion})
		if err != nil {
			return nil, err
		}
		return [][]byte{response}, nil
	case 0xC8:
		interval := reader.readUint16()
		s.mu.Lock()
		s.realtimeInterval = interval
		s.mu.Unlock()
		return nil, nil
	case 0xCC:
		index := reader.readInt16()
		responses, err := s.pluginSessionInfoResponses(index)
		if err != nil && (index < -1 || int(index) >= len(s.Sessions())) {
			return nil, fmt.Errorf("ERROR: ACSP_GET_SESSION_INFO out of bounds: %d", index)
		}
		return responses, err
	case 0xCF:
		s.NextSession()
		return nil, nil
	case 0xD0:
		s.RestartSession()
		return nil, nil
	case 0xCB:
		text := reader.readStringW()
		message, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0xFF, Text: text})
		if err != nil {
			return nil, err
		}
		s.broadcastTCP(message, nil)
		return nil, nil
	case 0xD1:
		text := reader.readStringW()
		return s.pluginAdminCommandResponses(text)
	case 0xC9:
		carID := reader.readByte()
		response, err := s.pluginCarInfoResponse(carID)
		if errors.Is(err, ErrCarNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return [][]byte{response}, nil
	case 0xCA:
		carID := reader.readByte()
		text := reader.readStringW()
		err := s.sendPluginChatToCar(carID, text)
		if errors.Is(err, ErrCarNotFound) {
			return nil, nil
		}
		return nil, err
	case 0xCD:
		index := reader.readByte()
		if int(index) >= len(s.Sessions()) {
			return nil, nil
		}
		name := reader.readStringW()
		sessionType := reader.readByte()
		laps := reader.readUint32()
		timeValue := reader.readUint32()
		waitSeconds := reader.readUint32()
		return s.setPluginSessionInfo(index, name, sessionType, laps, timeValue, waitSeconds)
	case 0xCE:
		carID := reader.readByte()
		return nil, s.kickPluginCar(carID)
	default:
		return nil, nil
	}
}

func (s *Server) RealtimeInterval() uint16 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.realtimeInterval
}

func (s *Server) runPluginUpdates(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.stepPluginUpdates(s.currentTime())
		}
	}
}

func (s *Server) stepPluginUpdates(now time.Time) {
	s.mu.Lock()
	if s.pluginSender == nil {
		s.mu.Unlock()
		return
	}
	nowMilliseconds := s.millisecondsAt(now)
	interval := int64(s.realtimeInterval)
	if interval == 0 || nowMilliseconds-s.lastPluginPositionUpdate <= interval {
		s.mu.Unlock()
		return
	}
	snapshots := make([]Car, 0, len(s.cars))
	for _, key := range s.sortedCarKeysLocked() {
		car := s.cars[key]
		if car == nil || car.Conn == nil || !car.Conn.HandshakeDone {
			continue
		}
		snapshots = append(snapshots, *car)
	}
	s.lastPluginPositionUpdate = nowMilliseconds
	s.mu.Unlock()
	for i := range snapshots {
		s.sendPluginCarUpdateSnapshot(snapshots[i])
	}
}

// StallSessionSwitch reports whether a new player connection is still being
// established, which prevents session changes during that handshake.
func (s *Server) StallSessionSwitch() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.connectionInProcess > 0
}

// SetStopFunc installs the process-level stop hook used when the original
// server would exit after the final non-looping session. Tests can observe the
// request without terminating the test process.
func (s *Server) SetStopFunc(stop func()) {
	s.mu.Lock()
	s.stopFunc = stop
	s.mu.Unlock()
}

// StopRequested reports whether a non-looping session transition requested a
// stop. The main package connects this request to its context cancellation.
func (s *Server) StopRequested() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stopRequested
}

func (s *Server) NextSession() {
	if s.StallSessionSwitch() {
		return
	}
	now := s.currentTime()
	s.mu.Lock()
	s.currentSunAngle = s.cfg.SunAngle
	s.lastSunAngleUpdate = 0
	locked := true
	defer func() {
		if locked {
			s.mu.Unlock()
		}
	}()
	if len(s.sessions) == 0 {
		s.mu.Unlock()
		locked = false
		return
	}

	// NextSession clears these before finalizing the old result in the
	// original server. RestartSession deliberately has different ordering.
	s.currentVote = nil
	s.hasSentRaceOverPacket = false
	s.dynOverTime = 0
	s.targetLap = 0
	s.leaderLapCount = 0
	s.leaderHasCompletedLastLap = false
	resultPath, saveErr := s.finalizeSessionLocked()
	oldResult := s.currentResult
	oldIndex := s.currentSession
	oldType := sessionType(s.sessions[oldIndex])
	s.mustInvertGrid = false
	nextIndex := oldIndex

	if oldIndex == len(s.sessions)-1 {
		if !s.cfg.LoopMode && (oldType != SessionRace || s.cfg.ReversedGridPositions == 0 || s.isLastRaceInverted) {
			s.stopRequested = true
			stop := s.stopFunc
			s.mu.Unlock()
			locked = false
			if stop != nil {
				stop()
			}
			return
		}
		if oldType == SessionRace && s.cfg.ReversedGridPositions != 0 {
			if len(s.sessions) <= 1 {
				// The original single-session path sets only MustInvertGrid.
				s.mustInvertGrid = true
			} else if !s.isLastRaceInverted {
				s.mustInvertGrid = true
				s.isLastRaceInverted = true
				nextIndex--
			}
		}
	}

	nextIndex++
	if nextIndex >= len(s.sessions) {
		nextIndex = 0
	}
	s.currentSession = nextIndex
	if sessionType(s.sessions[nextIndex]) != SessionRace {
		s.isLastRaceInverted = false
	}

	// The grid is captured from the old result before NewSessionResult is
	// installed. This is why an inverted race can broadcast a different grid
	// even though the new result has already been reset by the time clients
	// receive subsequent updates.
	s.resetSessionTimingLocked(now)
	s.dynamicTrackOnNewSessionLocked(nextIndex)
	s.updateWeatherLocked()
	s.dynamicGrip = s.currentDynamicGripLocked()
	grid := s.gridFromResultLocked()
	s.sessions[nextIndex].Grid = grid

	var resultForNew *sessionResult
	if nextIndex != 0 {
		s.previousResults = append(s.previousResults, oldResult)
		resultForNew = oldResult
	}
	s.resetSessionResultLocked(resultForNew)
	s.mu.Unlock()
	locked = false
	if saveErr != nil {
		s.logError("save session result", saveErr)
	} else {
		s.sendPluginEndSession(resultPath)
	}
	s.broadcastCurrentSession()
	s.sendPluginNewSession()
}

func (s *Server) RestartSession() {
	if s.StallSessionSwitch() {
		return
	}
	now := s.currentTime()
	s.mu.Lock()
	s.currentSunAngle = s.cfg.SunAngle
	s.lastSunAngleUpdate = 0
	locked := true
	defer func() {
		if locked {
			s.mu.Unlock()
		}
	}()
	previous := s.currentResult
	if len(s.previousResults) > 0 {
		previous = s.previousResults[len(s.previousResults)-1]
	}
	s.resetSessionTimingLocked(now)
	s.dynamicTrack.TotalLapCount = 0
	s.dynamicGrip = s.currentDynamicGripLocked()
	s.resetSessionResultLocked(previous)
	s.sessions[s.currentSession].Grid = s.gridFromResultLocked()
	s.mu.Unlock()
	locked = false
	s.broadcastCurrentSession()
	s.sendPluginNewSession()
}

// PrepareInitialSession clears the session start before the executable opens
// its listeners. The original can accept a connection during this interval;
// its handshake then uses the server clock with a zero session start.
func (s *Server) PrepareInitialSession() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionStarted = time.Time{}
	for index := range s.sessions {
		s.sessions[index].StartTime = 0
		s.sessions[index].EndTime = 0
	}
}

// StartInitialSession performs the original NextSession initialization after
// the listeners exist. It deliberately does not advance the configured session
// index; the original initial NextSession selects index zero from -1.
func (s *Server) StartInitialSession() {
	now := s.currentTime()
	s.mu.Lock()
	if len(s.sessions) == 0 {
		s.mu.Unlock()
		return
	}
	s.currentSunAngle = s.cfg.SunAngle
	s.lastSunAngleUpdate = 0
	s.resetSessionTimingLocked(now)
	s.dynamicTrackOnNewSessionLocked(s.currentSession)
	s.updateWeatherLocked()
	s.dynamicGrip = s.currentDynamicGripLocked()
	s.resetSessionResultLocked(nil)
	s.mu.Unlock()
	s.broadcastCurrentSession()
	s.sendPluginNewSession()
}

func (s *Server) SetSessionIndex(index int16) error {
	now := s.currentTime()
	s.mu.Lock()
	locked := true
	defer func() {
		if locked {
			s.mu.Unlock()
		}
	}()
	if index == -1 {
		s.mu.Unlock()
		locked = false
		return nil
	}
	if index < 0 || int(index) >= len(s.sessions) {
		s.mu.Unlock()
		locked = false
		return fmt.Errorf("server: session index %d is out of range", index)
	}
	var resultPath string
	var saveErr error
	grid := s.gridFromResultLocked()
	if int(index) != s.currentSession {
		resultPath, saveErr = s.finalizeSessionLocked()
	}
	s.currentSession = int(index)
	s.sessions[s.currentSession].Grid = grid
	s.resetSessionStateLocked(now)
	s.mu.Unlock()
	locked = false
	if saveErr != nil {
		s.logError("save session result", saveErr)
	} else {
		s.sendPluginEndSession(resultPath)
	}
	s.broadcastCurrentSession()
	s.sendPluginNewSession()
	return nil
}

func (s *Server) setPluginSessionInfo(index byte, name string, sessionType byte, laps, timeValue, waitSeconds uint32) ([][]byte, error) {
	s.mu.Lock()
	if int(index) >= len(s.sessions) {
		s.mu.Unlock()
		return nil, fmt.Errorf("server: session index %d is out of range", index)
	}
	session := &s.sessions[index]
	session.Name = name
	session.Type = SessionType(sessionType)
	session.Laps = laps
	session.Time = int64(timeValue)
	session.WaitTime = int64(waitSeconds * 1000)
	s.mu.Unlock()
	packet, err := s.pluginSessionPacket(pluginSessionInfo, int(index))
	if err != nil {
		return nil, err
	}
	return [][]byte{packet}, nil
}

func pluginUint16(value uint32) uint16 {
	if value > 65535 {
		return 65535
	}
	return uint16(value)
}

// ServePluginUDP listens for plugin datagrams when a plugin address is configured.
func (s *Server) ServePluginUDP(ctx context.Context, conn *net.UDPConn) error {
	s.SetPluginSender(func(addr *net.UDPAddr, packet []byte) error {
		_, err := conn.WriteToUDP(packet, addr)
		return err
	})
	defer s.SetPluginSender(nil)
	s.sendPluginInitialState()
	if s.isCentralLoop() {
		return s.servePluginQueued(ctx, conn)
	}
	return s.servePluginDirect(ctx, conn)
}

func (s *Server) servePluginDirect(ctx context.Context, conn *net.UDPConn) error {
	updateContext, cancelUpdates := context.WithCancel(ctx)
	updatesDone := make(chan struct{})
	go func() {
		defer close(updatesDone)
		s.runPluginUpdates(updateContext)
	}()
	defer func() {
		cancelUpdates()
		<-updatesDone
	}()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	buffer := make([]byte, protocol.MaxPacketSize)
	for {
		n, addr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		if err := s.pluginSourceAllowed(addr); err != nil {
			s.logError("plugin source", err)
			continue
		}
		responses, err := s.HandlePluginUDPPacket(addr, buffer[:n])
		if err != nil {
			s.logError("plugin message", err)
			s.sendPluginErrorResponse(conn, addr, err)
			continue
		}
		for _, response := range responses {
			if _, err := conn.WriteToUDP(response, addr); err != nil {
				s.logError("plugin response", err)
			}
		}
	}
}

func (s *Server) servePluginQueued(ctx context.Context, conn *net.UDPConn) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	buffer := make([]byte, protocol.MaxPacketSize)
	for {
		n, addr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.enqueuePluginMessage(addr, buffer[:n])
	}
}

func (s *Server) enqueuePluginMessage(addr *net.UDPAddr, payload []byte) {
	s.mu.RLock()
	events := s.pluginEvents
	done := s.pluginQueueDone
	central := s.centralLoop
	s.mu.RUnlock()
	if !central || events == nil {
		return
	}
	message := pluginMessage{addr: cloneUDPAddr(addr), payload: append([]byte(nil), payload...)}
	select {
	case events <- message:
	case <-done:
	}
}

func (s *Server) sendPluginErrorResponseTo(sender func(*net.UDPAddr, []byte) error, addr *net.UDPAddr, cause error) {
	if sender == nil || addr == nil || cause == nil {
		return
	}
	if err := s.pluginSourceAllowed(addr); err != nil {
		return
	}
	packet, err := protocol.MarshalProtocolError(cause.Error())
	if err != nil {
		s.logError("plugin protocol error", err)
		return
	}
	if err := sender(addr, packet); err != nil {
		s.logError("plugin error response", err)
	}
}

// sendPluginErrorResponse answers a request-scoped plugin failure. The source
// check is repeated because configuration can change between the first
// validation and this response.
func (s *Server) sendPluginErrorResponse(conn *net.UDPConn, addr *net.UDPAddr, cause error) {
	if conn == nil || addr == nil || cause == nil {
		return
	}
	if err := s.pluginSourceAllowed(addr); err != nil {
		return
	}
	packet, err := protocol.MarshalProtocolError(cause.Error())
	if err != nil {
		s.logError("plugin protocol error", err)
		return
	}
	if _, err := conn.WriteToUDP(packet, addr); err != nil {
		s.logError("plugin error response", err)
	}
}
