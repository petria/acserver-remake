package server

import (
	"fmt"
	"strconv"
	"strings"

	"acserver/internal/protocol"
)

const (
	adminLoginResponse     = "You are now Admin for this server"
	adminDisabledResponse  = "Admin commands disabled on this server"
	adminRefusedResponse   = "Command refused"
	notAdminResponse       = "You are not admin on this server"
	restartSessionResponse = "OK. Restarting session"
	nextSessionResponse    = "OK. Moving to next session"
	notImplementedResponse = "Not Implemented"

	adminHelpResponse = "/admin /next_session /restart_session /kick /client_list /kick_id /ban_id /ballast /restrictor"

	cantSkipSessionResponse    = "Can't skip session. New player connection is in process"
	cantRestartSessionResponse = "Can't restart session. New player connection is in process"

	kickSyntaxResponse       = "SYNTAX ERROR: Use 'kick [driver name]'"
	kickIDSyntaxResponse     = "SYNTAX ERROR: Use 'kick_id [driver numeric id]'"
	banIDSyntaxResponse      = "SYNTAX ERROR: Use 'ban_id [driver numeric id]'"
	ballastSyntaxResponse    = "SYNTAX ERROR: Use 'ballast [driver numeric id] [kg]'"
	restrictorSyntaxResponse = "SYNTAX ERROR: Use 'restrictor [driver numeric id] [0-100]'"

	selfKickResponse = "How silly. Do you really wanted to kick yourself?"
	selfBanResponse  = "How silly. Do you really wanted to ban yourself?"

	ballastNegativeResponse    = "ERROR: Ballasts cannot be negative'"
	restrictorNegativeResponse = "ERROR: Restrictor cannot be negative'"
	restrictorMaximumResponse  = "ERROR: Restrictors cannot be higher than 100'"
)

const maxAdminRestrictorValue float32 = 100

// handleChatMessage preserves ordinary chat broadcasts and implements the
// original server's chat-based administrator command channel.
func (s *Server) handleChatMessage(client *TCPClient, msg *protocol.ChatMessage, payload []byte) error {
	if client == nil || msg == nil {
		return ErrNotConnected
	}
	msgCar := s.findCarBySessionID(msg.SessionID)
	adminClient := s.adminClientForCar(msgCar)
	s.sendPluginChat(msgCar, msg.Text)
	if strings.HasPrefix(msg.Text, "/admin") {
		return s.handleAdminLogin(adminClient, client, msg.Text)
	}
	if strings.HasPrefix(msg.Text, "/") {
		if adminClient == nil {
			return nil
		}
		return s.sendServerChat(client, s.onAdminCommand(adminClient, msg.Text))
	}
	if msgCar == nil {
		return nil
	}
	s.broadcastTCP(payload, nil)
	return nil
}

// adminClientForCar mirrors Car.Conn in the original server. The sender is
// still used for responses, while admin state belongs to this connection.
func (s *Server) adminClientForCar(car *Car) *TCPClient {
	if car == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return car.Conn
}

func (s *Server) handleAdminLogin(targetClient, responseClient *TCPClient, text string) error {
	cfg := s.Config()
	if cfg.AdminPassword == "" {
		return s.sendServerChat(responseClient, adminDisabledResponse)
	}
	parts := strings.Split(text, " ")
	if len(parts) != 2 || parts[1] != cfg.AdminPassword {
		return s.sendServerChat(responseClient, adminRefusedResponse)
	}
	if targetClient == nil {
		return nil
	}
	targetClient.Admin = true
	return s.sendServerChat(responseClient, adminLoginResponse)
}

func (s *Server) onAdminCommand(client *TCPClient, text string) string {
	if strings.HasPrefix(text, "/help") {
		return adminHelpResponse
	}
	if client != nil && !client.Admin {
		return notAdminResponse
	}
	response, _, err := s.executeAdminCommandForClient(client, text)
	if err != nil {
		s.logError("admin command", err)
	}
	return response
}

// executeAdminCommand runs commands shared by game chat and the trusted UDP
// plugin channel. The boolean is the original command success flag.
func (s *Server) executeAdminCommand(text string) (string, bool) {
	response, ok, _ := s.executeAdminCommandWithError(text)
	return response, ok
}

func (s *Server) executeAdminCommandWithError(text string) (string, bool, error) {
	return s.executeAdminCommandForClient(nil, text)
}

func (s *Server) executeAdminCommandForClient(client *TCPClient, text string) (string, bool, error) {
	if strings.HasPrefix(text, "/help") {
		return adminHelpResponse, true, nil
	}

	switch {
	case strings.HasPrefix(text, "/next_session") || strings.HasPrefix(text, "/ksns"):
		return s.executeNextSessionCommand(), true, nil
	case strings.HasPrefix(text, "/restart_session") || strings.HasPrefix(text, "/restart") || strings.HasPrefix(text, "/ksrs"):
		return s.executeRestartSessionCommand(), true, nil
	case strings.HasPrefix(text, "/ballast"):
		return s.executeBoPCommand(text, true)
	case strings.HasPrefix(text, "/restrictor"):
		return s.executeBoPCommand(text, false)
	case strings.HasPrefix(text, "/ban_id"):
		return s.executeBanIDCommandForClient(client, text)
	case strings.HasPrefix(text, "/kick"):
		if strings.HasPrefix(text, "/kick_id") {
			return s.executeKickIDCommandForClient(client, text)
		}
		return s.executeKickNameCommand(text)
	default:
		return "Command:" + text + " not recognized", false, nil
	}
}

func (s *Server) executeNextSessionCommand() string {
	if s.StallSessionSwitch() {
		return cantSkipSessionResponse
	}
	s.NextSession()
	return nextSessionResponse
}

func (s *Server) executeRestartSessionCommand() string {
	if s.StallSessionSwitch() {
		return cantRestartSessionResponse
	}
	s.RestartSession()
	return restartSessionResponse
}

func (s *Server) executeKickIDCommandForClient(client *TCPClient, text string) (string, bool, error) {
	if !strings.HasPrefix(text, "/kick_id") {
		return kickIDSyntaxResponse, false, nil
	}
	id, err := adminAtoi(strings.TrimPrefix(text, "/kick_id "))
	if err != nil {
		return kickIDSyntaxResponse, false, nil
	}
	carID := byte(id)
	if client != nil && client.Car != nil && client.Car.SessionID == carID {
		return selfKickResponse, false, nil
	}
	car := s.findCarBySessionID(carID)
	if car == nil {
		return fmt.Sprintf("ERROR: Cannot find driver id %d", id), false, nil
	}
	name := s.adminCarName(car)
	if err := s.kickCar(car); err != nil {
		return "", false, err
	}
	return fmt.Sprintf("OK. Kicking %s", name), true, nil
}

func (s *Server) executeBanIDCommandForClient(client *TCPClient, text string) (string, bool, error) {
	if !strings.HasPrefix(text, "/ban_id") {
		return banIDSyntaxResponse, false, nil
	}
	id, err := adminAtoi(strings.TrimPrefix(text, "/ban_id "))
	if err != nil {
		return banIDSyntaxResponse, false, nil
	}
	carID := byte(id)
	if client != nil && client.Car != nil && client.Car.SessionID == carID {
		return selfBanResponse, false, nil
	}
	car := s.findCarBySessionID(carID)
	if car == nil {
		return fmt.Sprintf("ERROR: Cannot find driver id %d", id), false, nil
	}
	name := s.adminCarName(car)
	if err := s.banCar(car); err != nil {
		return "", false, err
	}
	return fmt.Sprintf("OK. %s BANNED", name), true, nil
}

func (s *Server) executeKickNameCommand(text string) (string, bool, error) {
	if !strings.HasPrefix(text, "/kick") {
		return kickSyntaxResponse, false, nil
	}
	// The original uses TrimPrefix here. Thus /kick and /kickfoo look up
	// those literal names, while /kick with a trailing space is a syntax error.
	name := strings.TrimPrefix(text, "/kick ")
	if name == "" {
		return kickSyntaxResponse, false, nil
	}
	car := s.findCarByDriverName(name)
	if car == nil {
		return fmt.Sprintf("ERROR: Cannot find driver named %s", name), false, nil
	}
	if err := s.kickCar(car); err != nil {
		return "", false, err
	}
	return fmt.Sprintf("OK. Kicking %s", name), true, nil
}

// executeBoPCommand implements ballast when ballast is true and restrictor
// otherwise. The original splits the complete command on literal spaces.
func (s *Server) executeBoPCommand(text string, ballast bool) (string, bool, error) {
	syntaxResponse := restrictorSyntaxResponse
	if ballast {
		syntaxResponse = ballastSyntaxResponse
	}
	parts := strings.Split(text, " ")
	if len(parts) != 3 {
		return syntaxResponse, false, nil
	}
	id, err := adminAtoi(parts[1])
	if err != nil {
		return syntaxResponse, false, nil
	}
	parsed, err := strconv.ParseFloat(parts[2], 32)
	if err != nil {
		return syntaxResponse, false, nil
	}
	value := float32(parsed)
	if value < 0 {
		if ballast {
			return ballastNegativeResponse, false, nil
		}
		return restrictorNegativeResponse, false, nil
	}
	maxValue := maxAdminRestrictorValue
	if ballast {
		maxValue = s.Config().MaxBallastKG
	}
	if value > maxValue {
		if ballast {
			return fmt.Sprintf("ERROR: Ballasts cannot be higher than %fKg'", maxValue), false, nil
		}
		return restrictorMaximumResponse, false, nil
	}

	car := s.findCarBySessionID(byte(id))
	if car == nil {
		if ballast {
			return "ERROR: Cannot find car to add ballast", false, nil
		}
		return "ERROR: Cannot find car to add restrictor", false, nil
	}

	s.mu.Lock()
	if car.Conn == nil || !car.Conn.HandshakeDone {
		s.mu.Unlock()
		if ballast {
			return "ERROR: Cannot add ballast to disconnected car", false, nil
		}
		return "ERROR: Cannot add restrictor to disconnected car", false, nil
	}
	name := car.Name
	if ballast {
		car.Ballast = value
	} else {
		car.Restrictor = value
	}
	s.mu.Unlock()

	if err := s.broadcastBoP(); err != nil {
		return "", false, err
	}
	if ballast {
		return fmt.Sprintf("OK, Ballast set to %0.01f Kg for %s", value, name), true, nil
	}
	return fmt.Sprintf("OK, Restrictor set to %0.01f for %s", value, name), true, nil
}

// adminAtoi matches the original ELF32 server's int-sized Atoi. The remake
// runs on 64-bit hosts, so ParseInt with a 32-bit bound avoids accepting IDs
// that the original rejects before converting them to a byte session ID.
func adminAtoi(text string) (int, error) {
	value, err := strconv.ParseInt(text, 10, 32)
	return int(value), err
}

func (s *Server) adminCarName(car *Car) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return car.Name
}

// broadcastBoP sends the current ballast and restrictor values to every TCP
// client using the recovered 0x70 message layout.
func (s *Server) broadcastBoP() error {
	cars := s.carListCars()
	message := &protocol.CarSettingsMessage{Entries: make([]protocol.CarSettingsEntry, 0, len(cars))}
	for _, car := range cars {
		message.Entries = append(message.Entries, protocol.CarSettingsEntry{
			SessionID:  car.sessionID,
			Ballast:    car.ballast,
			Restrictor: car.restrictor,
		})
	}
	packet, err := protocol.MarshalCarSettingsMessage(message)
	if err != nil {
		return err
	}
	s.broadcastTCP(packet, nil)
	return nil
}

func (s *Server) onPluginAdminCommand(text string) error {
	response, ok, err := s.executeAdminCommandWithError(text)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	if strings.HasPrefix(response, "ERROR: Cannot find driver id") {
		return ErrCarNotFound
	}
	return ErrPartialMessage
}

// pluginAdminCommandResponses returns the UDP error packet used by the
// original plugin channel when onAdminCommand returns a false success flag.
func (s *Server) pluginAdminCommandResponses(text string) ([][]byte, error) {
	response, ok, err := s.executeAdminCommandWithError(text)
	if err != nil {
		return nil, err
	}
	if ok {
		return nil, nil
	}
	message := fmt.Sprintf("ADMIN COMMAND ERROR:%s on call [%s]", response, text)
	w := protocol.NewWriter()
	_ = w.WriteByte(0x3C)
	if err := w.WriteStringW(message); err != nil {
		return nil, err
	}
	return [][]byte{w.Bytes()}, nil
}

func (s *Server) sendServerChat(client *TCPClient, text string) error {
	packet, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0xFF, Text: text})
	if err != nil {
		return err
	}
	return sendTCP(client, packet)
}
