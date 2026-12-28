package server

import (
	"strings"

	"acserver/internal/protocol"
)

const (
	adminLoginResponse     = "You are now Admin for this server"
	adminDisabledResponse  = "Admin commands disabled on this server"
	adminRefusedResponse   = "Command refused"
	notAdminResponse       = "not admin, command refused"
	restartSessionResponse = "OK. Restarting session"
	nextSessionResponse    = "OK. Moving to next session"
	notImplementedResponse = "Not Implemented"
)

// handleChatMessage preserves ordinary chat broadcasts and implements the
// original server's chat-based administrator command channel.
func (s *Server) handleChatMessage(client *TCPClient, msg *protocol.ChatMessage, payload []byte) error {
	if client == nil || client.Car == nil {
		return ErrNotConnected
	}
	if strings.HasPrefix(msg.Text, "/admin") {
		return s.handleAdminLogin(client, msg.Text)
	}
	if strings.HasPrefix(msg.Text, "/") {
		return s.sendServerChat(client, s.onAdminCommand(client, msg.Text))
	}
	s.broadcastTCP(payload, nil)
	return nil
}

func (s *Server) handleAdminLogin(client *TCPClient, text string) error {
	cfg := s.Config()
	if cfg.AdminPassword == "" {
		return s.sendServerChat(client, adminDisabledResponse)
	}
	parts := strings.Split(text, " ")
	if len(parts) != 2 || parts[0] != "/admin" || parts[1] != cfg.AdminPassword {
		return s.sendServerChat(client, adminRefusedResponse)
	}
	client.Admin = true
	return s.sendServerChat(client, adminLoginResponse)
}

func (s *Server) onAdminCommand(client *TCPClient, text string) string {
	if !client.Admin {
		return notAdminResponse
	}
	response, _ := s.executeAdminCommand(text)
	return response
}

// executeAdminCommand runs commands shared by game chat and the trusted UDP
// plugin channel. The boolean reports whether the command is implemented.
func (s *Server) executeAdminCommand(text string) (string, bool) {
	switch text {
	case "/restart_session":
		s.RestartSession()
		return restartSessionResponse, true
	case "/next_session":
		s.NextSession()
		return nextSessionResponse, true
	default:
		return notImplementedResponse, false
	}
}

func (s *Server) onPluginAdminCommand(text string) error {
	if _, implemented := s.executeAdminCommand(text); !implemented {
		return ErrPartialMessage
	}
	return nil
}

func (s *Server) sendServerChat(client *TCPClient, text string) error {
	packet, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0xFF, Text: text})
	if err != nil {
		return err
	}
	return sendTCP(client, packet)
}
