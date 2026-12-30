package server

import (
	"errors"
	"fmt"
	"net"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

var (
	ErrUnknownMessage       = errors.New("server: unknown message")
	ErrPartialMessage       = errors.New("server: message layout is only partially recovered")
	ErrNotConnected         = errors.New("server: TCP client is not connected")
	ErrCarNotFound          = errors.New("server: car not found")
	ErrServerFull           = errors.New("server: maximum clients reached")
	ErrHandshakeIncomplete  = errors.New("server: complete 0x3E handshake is not recovered")
	ErrAuthenticationDenied = errors.New("server: authentication denied")
	ErrConnectionRejected   = errors.New("server: connection rejected")
	ErrNoSession            = errors.New("server: no active session")
)

type connectionRejectionError struct {
	cause error
}

func (e *connectionRejectionError) Error() string {
	return fmt.Sprintf("%v: %v", ErrConnectionRejected, e.cause)
}

func (e *connectionRejectionError) Unwrap() error {
	return e.cause
}

func (e *connectionRejectionError) Is(target error) bool {
	return target == ErrConnectionRejected
}

func rejectConnection(client *TCPClient, id byte, cause error) error {
	packet, err := protocol.MarshalConnectionRejection(id)
	if err != nil {
		return err
	}
	if err := sendTCP(client, packet); err != nil {
		return err
	}
	return &connectionRejectionError{cause: cause}
}

func sendTCP(client *TCPClient, packet []byte) error {
	if client == nil || client.Send == nil {
		return nil
	}
	client.sendMu.Lock()
	defer client.sendMu.Unlock()
	return client.Send(packet)
}

func (s *Server) broadcastTCP(packet []byte, except *TCPClient) {
	s.mu.RLock()
	clients := make([]*TCPClient, 0, len(s.cars))
	for _, key := range s.sortedCarKeysLocked() {
		car := s.cars[key]
		if car == nil || car.Conn == nil || car.Conn == except || !car.Conn.HandshakeDone {
			continue
		}
		clients = append(clients, car.Conn)
	}
	s.mu.RUnlock()
	for _, client := range clients {
		_ = sendTCP(client, packet)
	}
}

func (s *Server) broadcastUDP(packet []byte, except string) {
	s.mu.RLock()
	sender := s.udpSender
	addresses := make([]string, 0, len(s.cars))
	for _, car := range s.cars {
		if car.UDPAddr != "" && car.UDPAddr != except {
			addresses = append(addresses, car.UDPAddr)
		}
	}
	s.mu.RUnlock()
	if sender == nil {
		return
	}
	for _, address := range addresses {
		udpAddr, err := net.ResolveUDPAddr("udp", address)
		if err == nil {
			_ = sender(udpAddr, packet)
		}
	}
}

// broadcastCarUpdates relays physics updates using the server-to-client 0x46
// layout. Timestamp adjustment and ping are specific to each recipient.
func (s *Server) broadcastCarUpdates(sender *Car, except string) {
	if sender == nil {
		return
	}
	type recipient struct {
		address    string
		timeOffset int64
	}
	s.mu.RLock()
	update := sender.LastUpdate
	sessionID := sender.SessionID
	ping := sender.Ping
	senderOffset := sender.TimeOffset
	udpSend := s.udpSender
	recipients := make([]recipient, 0, len(s.cars))
	for _, car := range s.cars {
		if car == nil || car.UDPAddr == "" || car.UDPAddr == except {
			continue
		}
		recipients = append(recipients, recipient{address: car.UDPAddr, timeOffset: car.TimeOffset})
	}
	s.mu.RUnlock()
	if udpSend == nil {
		return
	}
	for _, recipient := range recipients {
		packet, err := protocol.MarshalCarUpdateRelay(&protocol.CarUpdateRelay{
			SessionID:        sessionID,
			PakSequenceID:    update.PakSequenceID,
			Timestamp:        uint32(int64(update.RemoteTimestamp) + senderOffset - recipient.timeOffset),
			Ping:             uint16(ping),
			Pos:              update.Pos,
			Rotation:         update.Rotation,
			Velocity:         update.Velocity,
			TyreAngularSpeed: update.TyreAngularSpeed,
			SteerAngle:       update.SteerAngle,
			WheelAngle:       update.WheelAngle,
			EngineRPM:        update.EngineRPM,
			Gear:             update.Gear,
			StatusBytes:      update.StatusBytes,
			PerformanceDelta: update.PerformanceDelta,
			Gas:              update.Gas,
		})
		if err != nil {
			continue
		}
		address, err := net.ResolveUDPAddr("udp", recipient.address)
		if err != nil {
			continue
		}
		_ = udpSend(address, packet)
	}
}

func (s *Server) findCarByUDPAddr(address string) *Car {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, car := range s.cars {
		if car.UDPAddr == address {
			return car
		}
	}
	return nil
}

func (s *Server) findSingleUnassignedCar() *Car {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var found *Car
	for _, car := range s.cars {
		if car.UDPAddr != "" {
			continue
		}
		if found != nil {
			return nil
		}
		found = car
	}
	return found
}

func (s *Server) findCarBySessionID(id byte) *Car {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, car := range s.cars {
		if car.SessionID == id {
			return car
		}
	}
	return nil
}

func (s *Server) clientForCar(car *Car) *TCPClient {
	if car == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if car.Conn != nil {
		return car.Conn
	}
	for client := range s.clients {
		if client.Car == car {
			return client
		}
	}
	return nil
}

func (s *Server) nextSessionID() (byte, error) {
	used := make(map[byte]bool)
	for _, car := range s.cars {
		used[car.SessionID] = true
	}
	for id := 0; id < 256; id++ {
		if !used[byte(id)] {
			return byte(id), nil
		}
	}
	return 0, ErrServerFull
}

// HandleTCPMessage handles one payload after TCP framing has been removed.
func (s *Server) HandleTCPMessage(client *TCPClient, payload []byte) error {
	packet, err := protocol.NewPacket(payload)
	if err != nil {
		return err
	}
	if packet.ID == protocol.MsgConnectionRequest {
		return s.handleConnectionRequest(client, packet)
	}
	if packet.ID == protocol.MsgChat {
		msg, err := protocol.ReadChatMessage(packet.Reader)
		if err != nil {
			if client == nil || client.Car == nil {
				return ErrNotConnected
			}
			return err
		}
		if err := packet.Finish(); err != nil {
			if client == nil || client.Car == nil {
				return ErrNotConnected
			}
			return err
		}
		return s.handleChatMessage(client, msg, payload)
	}
	if client.Car == nil {
		return ErrNotConnected
	}
	switch packet.ID {
	case 0x3F:
		start, err := packet.Reader.ReadByte()
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		return s.sendCarList(client, start)
	case protocol.MsgSectorSplit:
		msg, err := protocol.ReadSectorSplitClient(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		response, err := protocol.MarshalSectorSplitServer(&protocol.SectorSplitServer{
			SessionID:  client.Car.SessionID,
			SplitIndex: msg.SplitIndex,
			SplitTime:  msg.SplitTime,
			Cuts:       msg.Cuts,
		})
		if err != nil {
			return err
		}
		s.broadcastHandshakeTCP(response, client)
		return nil
	case protocol.MsgDamage:
		msg, err := protocol.ReadDamageMessage(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		return s.handleDamageMessage(client, msg)
	case protocol.MsgLapCompleted:
		msg, err := protocol.ReadLapCompletedClient(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		return s.handleLapCompletedMessage(client, msg)
	case protocol.MsgP2P:
		msg, err := protocol.ReadP2PMessage(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		return s.handleP2PMessage(client, msg)
	case 0x44:
		return s.handleChecksumMessage(client, packet)
	case protocol.MsgMandatoryPit:
		msg, err := protocol.ReadMandatoryPitMessage(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		return s.handleMandatoryPitMessage(client, msg)
	case protocol.MsgTyreCompound:
		msg, err := protocol.ReadTyreCompoundMessage(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		return s.handleTyreCompoundMessage(client, msg)
	case protocol.MsgVoteNextSession, protocol.MsgVoteRestartSession, protocol.MsgVoteKick:
		msg, err := protocol.ReadVoteMessage(packet.Reader, packet.ID)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		return s.setVote(client, msg)
	case protocol.MsgCarReady:
		client.Car.Ready = true
		return packet.Finish()
	case protocol.MsgClientEvent:
		events, err := protocol.ReadClientEvents(packet.Reader)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrPartialMessage, err)
		}
		if err := packet.Finish(); err != nil {
			return fmt.Errorf("%w: %v", ErrPartialMessage, err)
		}
		return s.handleClientEvents(client, events)
	case 0x43:
		if err := packet.Finish(); err != nil {
			return err
		}
		s.mu.Lock()
		wasConnected := client.Car.Connected
		sessionID := client.Car.SessionID
		client.Car.Connected = false
		s.mu.Unlock()
		if wasConnected {
			s.sendPluginConnection(pluginConnectionClose, client.Car)
			s.broadcastHandshakeTCP([]byte{protocol.MsgCarDisconnected, sessionID}, client)
		}
		return nil
	case 0x3B:
		return ErrPartialMessage
	default:
		return fmt.Errorf("%w: 0x%02X", ErrUnknownMessage, packet.ID)
	}
}

func (s *Server) handleConnectionRequest(client *TCPClient, packet *protocol.Packet) error {
	req, err := protocol.ReadConnectionRequest(packet.Reader, s.cfg.PickupModeEnabled)
	if err != nil {
		return err
	}
	s.logInfo("connection request version=0x%04X pickup=%t", req.ClientVersion, req.Pickup)
	if err := packet.Finish(); err != nil {
		return err
	}
	if req.ClientVersion != protocol.ProtocolVersion {
		w := protocol.NewWriter()
		w.WriteByte(protocol.MsgVersionMismatch)
		w.WriteUint16(protocol.ProtocolVersion)
		return sendTCP(client, w.Bytes())
	}
	if s.isGuidBlacklisted(req.GUID) {
		return rejectConnection(client, protocol.MsgConnectionBlacklisted, ErrCarNotFound)
	}
	if err := s.authorizeConnectionRequest(client, req); err != nil {
		return err
	}
	if !req.Pickup && currentSessionIsBooking(s) {
		// The original leaves the TCP stream open without sending a response
		// while BOOK is collecting subscriptions. The client can retry after
		// the session advances.
		return nil
	}
	s.mu.Lock()
	s.connectionInProcess++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.connectionInProcess--
		s.mu.Unlock()
	}()

	s.mu.Lock()
	car := s.findCarByDriverGUIDLocked(req.GUID)
	if req.Pickup {
		car = s.findReusableCarByDriverGUIDLocked(req.GUID)
	}
	created := false
	reusedKicked := false
	if car == nil {
		if candidate := s.cars[req.GUID]; candidate != nil && candidate.GUID == kickedGUIDMarker {
			candidate.GUID = req.GUID
			candidate.Connected = false
			car = candidate
			reusedKicked = true
		}
	}
	if car == nil && req.Pickup {
		key, slot := s.findPickupSlotLocked(req.RequestedCar)
		if slot == nil {
			s.mu.Unlock()
			return rejectConnection(client, protocol.MsgConnectionServerFull, ErrServerFull)
		}
		delete(s.cars, key)
		if existing := s.cars[req.GUID]; existing != nil && existing != slot {
			// Keep the active car with the same GUID under a private key.
			// The public driver GUID is not unique while two connections are
			// active, so do not overwrite its state in the car map.
			privateKey := fmt.Sprintf("\x00duplicate-%d", existing.SessionID)
			for suffix := 1; s.cars[privateKey] != nil; suffix++ {
				privateKey = fmt.Sprintf("\x00duplicate-%d-%d", existing.SessionID, suffix)
			}
			s.cars[privateKey] = existing
			delete(s.cars, req.GUID)
		}
		slot.GUID = req.GUID
		slot.Name = req.Name
		slot.Team = req.Team
		slot.Nation = req.Nation
		s.cars[req.GUID] = slot
		car = slot
		created = true
	}
	s.mu.Unlock()
	if car == nil {
		return ErrCarNotFound
	}
	s.mu.Lock()
	if client.Car != nil && client.Car != car && client.Car.Conn == client {
		client.Car.Conn = nil
	}
	client.GUID = req.GUID
	client.Car = car
	client.Pickup = req.Pickup
	client.HandshakeDone = false
	car.Conn = client
	resetConnectionTiming(car)
	if req.Pickup {
		s.resetCarResultLocked(car)
	}
	wasConnected := car.Connected
	car.Connected = true
	s.mu.Unlock()
	if created || reusedKicked || !wasConnected {
		s.sendPluginConnection(pluginNewConnection, car)
	}
	if req.Pickup {
		if err := s.broadcastPickupAnnouncement(car); err != nil {
			s.logError("pickup announcement", err)
		}
	}
	return s.sendHandshake(client)
}

func (s *Server) logInfo(format string, args ...any) {
	s.mu.RLock()
	logger := s.logger
	s.mu.RUnlock()
	if logger != nil {
		logger.Printf(format, args...)
	}
}

func (s *Server) findEntryLocked(model string) *config.Entry {
	for i := range s.entries {
		if s.entries[i].Model == model {
			return &s.entries[i]
		}
	}
	if len(s.entries) > 0 {
		return &s.entries[0]
	}
	return nil
}

// findPickupSlotLocked returns the first unconnected car with the requested
// model in session-ID order. The original reuses the slot and replaces its
// driver identity; entry-list settings and the session ID stay unchanged.
func (s *Server) findPickupSlotLocked(model string) (string, *Car) {
	keys := s.sortedCarKeysLocked()
	for _, key := range keys {
		car := s.cars[key]
		if car == nil || car.Conn != nil || car.Model != model {
			continue
		}
		return key, car
	}
	return "", nil
}

func (s *Server) nextSessionIDLocked() (byte, error) {
	used := make(map[byte]bool)
	for _, car := range s.cars {
		used[car.SessionID] = true
	}
	for id := 0; id < 256; id++ {
		if !used[byte(id)] {
			return byte(id), nil
		}
	}
	return 0, ErrServerFull
}

// HandleUDPPacket handles one datagram and returns optional response packets.
func (s *Server) HandleUDPPacket(addr *net.UDPAddr, data []byte) ([][]byte, error) {
	packet, err := protocol.NewPacket(data)
	if err != nil {
		return nil, err
	}
	if packet.ID == 0x3D {
		return nil, nil
	}
	if packet.ID == protocol.MsgPing {
		return nil, ErrPartialMessage
	}
	if packet.ID == protocol.MsgLobbyCheck {
		response, err := protocol.MarshalLobbyCheckResponse(uint16(s.Config().HTTPPort))
		if err != nil {
			return nil, err
		}
		return [][]byte{response}, nil
	}
	if packet.ID == 0x4E {
		sessionID, err := packet.Reader.ReadByte()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		car := s.findCarBySessionID(sessionID)
		if car == nil {
			return nil, ErrCarNotFound
		}
		s.mu.Lock()
		car.UDPAddr = addr.String()
		s.mu.Unlock()
		return [][]byte{{0x4E}}, nil
	}
	car := s.findCarByUDPAddr(addr.String())
	if car == nil && packet.ID == protocol.MsgCarUpdate {
		car = s.findSingleUnassignedCar()
	}
	if car == nil && packet.ID != protocol.MsgCarUpdate {
		return nil, ErrCarNotFound
	}
	switch packet.ID {
	case protocol.MsgCarUpdate:
		msg, err := protocol.ReadCarUpdate(packet.Reader)
		if err != nil {
			return nil, err
		}
		if car == nil {
			return nil, ErrCarNotFound
		}
		now := s.currentTime()
		s.mu.Lock()
		smoothTimeOffset(car)
		car.UDPAddr = addr.String()
		car.LastUpdate = *msg
		car.LastSeen = now
		car.Connected = true
		firstPing := car.Conn == nil || !car.Conn.HandshakeDone
		if car.Conn != nil {
			car.Conn.HandshakeDone = true
		}
		s.mu.Unlock()
		if client := s.claimInitialState(car); client != nil {
			if err := s.sendInitialState(client); err != nil {
				s.logError("initial TCP state", err)
			}
		}
		s.broadcastCarUpdates(car, addr.String())
		if firstPing {
			s.sendPluginClientLoaded(car)
		}
		return nil, nil
	case protocol.MsgCarReady:
		s.mu.Lock()
		car.Ready = true
		if car.Conn != nil {
			car.Conn.HandshakeDone = true
		}
		s.mu.Unlock()
		return nil, packet.Finish()
	case protocol.MsgSessionRequest:
		selector, err := packet.Reader.ReadByte()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		currentType, err := s.currentSessionWireType()
		if err != nil {
			return nil, err
		}
		if selector != currentType {
			client := s.clientForCar(car)
			if client == nil {
				return nil, ErrNotConnected
			}
			response, err := s.currentSessionPacket(client)
			if err != nil {
				return nil, err
			}
			if err := sendTCP(client, response); err != nil {
				return nil, err
			}
		}
		return nil, nil
	case protocol.MsgTimeSync:
		msg, err := protocol.ReadTimeSyncMessage(packet.Reader)
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		now := s.signedMillisecondsSince(s.startedAt)
		s.mu.Lock()
		updateTimeSync(car, now, msg)
		s.mu.Unlock()
		return nil, nil
	case 0xC8:
		return nil, ErrPartialMessage
	default:
		return nil, fmt.Errorf("%w: 0x%02X", ErrUnknownMessage, packet.ID)
	}
}
