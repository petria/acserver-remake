package server

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

var (
	ErrUnknownMessage      = errors.New("server: unknown message")
	ErrPartialMessage      = errors.New("server: message layout is only partially recovered")
	ErrNotConnected        = errors.New("server: TCP client is not connected")
	ErrCarNotFound         = errors.New("server: car not found")
	ErrServerFull          = errors.New("server: maximum clients reached")
	ErrHandshakeIncomplete = errors.New("server: complete 0x3E handshake is not recovered")
)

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
	clients := make([]*TCPClient, 0, len(s.clients))
	for client := range s.clients {
		if client != except {
			clients = append(clients, client)
		}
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
		s.broadcastTCP(response, client)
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
		_, err := protocol.ReadMandatoryPitMessage(packet.Reader)
		if err != nil {
			return err
		}
		return packet.Finish()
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
		s.mu.Lock()
		wasConnected := client.Car.Connected
		client.Car.Connected = false
		s.mu.Unlock()
		if wasConnected {
			s.sendPluginConnection(pluginConnectionClose, client.Car)
		}
		return packet.Finish()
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
		return ErrCarNotFound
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
			return ErrServerFull
		}
		delete(s.cars, key)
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
	if created || client.Pickup || sessionWireType(s.CurrentSession()) != 1 {
		return s.sendHandshake(client)
	}
	w := protocol.NewWriter()
	w.WriteByte(protocol.MsgConnectionAccepted)
	w.WriteUint32(s.TimeLeft())
	return sendTCP(client, w.Bytes())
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
	keys := make([]string, 0, len(s.cars))
	for key := range s.cars {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left := s.cars[keys[i]]
		right := s.cars[keys[j]]
		if left.SessionID != right.SessionID {
			return left.SessionID < right.SessionID
		}
		return keys[i] < keys[j]
	})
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
		if car.Conn != nil {
			car.Conn.HandshakeDone = true
		}
		firstPing := !car.PingStarted
		if firstPing {
			car.PingStarted = true
			car.NextPing = now.Add(time.Second)
		}
		s.mu.Unlock()
		if client := s.claimInitialState(car); client != nil {
			if err := s.sendInitialState(client); err != nil {
				s.logError("initial TCP state", err)
			}
		}
		s.broadcastUDP(data, addr.String())
		if firstPing {
			s.sendPluginClientLoaded(car)
		}
		s.sendPluginCarUpdate(car)
		if firstPing {
			response, err := s.makePingPacket(car)
			if err != nil {
				return nil, err
			}
			return [][]byte{response}, nil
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
		if _, err := packet.Reader.ReadByte(); err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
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
