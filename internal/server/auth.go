package server

import (
	"io"
	"net/http"
	"strings"

	"acserver/internal/protocol"
)

const maxAuthResponseSize = 64 * 1024

// authenticatePickup reproduces the original pickup-mode authentication
// callback. Entry-list connections do not use AUTH_PLUGIN_ADDRESS. The query
// parameters are appended in the same order as the original server, including
// PSW when the pickup password is empty.
func (s *Server) authenticatePickup(req *protocol.ConnectionRequest) (bool, string, error) {
	if req == nil || !req.Pickup {
		return true, "", nil
	}
	cfg := s.Config()
	if cfg.AuthPluginAddress == "" {
		return true, "", nil
	}

	address := cfg.AuthPluginAddress
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	// The original concatenates these values without URL escaping. Preserve
	// that wire behavior for compatibility with existing authentication URLs.
	address += "&GUID=" + req.GUID + "&PSW=" + req.Password

	// The original HTTP callback does not apply Stracker's timeout query
	// parameter to the HTTP request itself. Keep that behavior; Stracker applies
	// the timeout to its own authentication workers.
	client := &http.Client{}
	response, err := client.Get(address)
	if err != nil {
		s.logError("authentication plugin", err)
		return true, "", nil
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAuthResponseSize))
	if err != nil {
		s.logError("authentication plugin response", err)
		return true, "", nil
	}
	answer := strings.TrimSpace(string(body))
	if strings.HasPrefix(answer, "DENY") {
		reason := strings.TrimPrefix(answer, "DENY")
		reason = strings.TrimPrefix(reason, "|")
		if reason == "" {
			reason = "Authentication denied"
		}
		return false, reason, nil
	}
	// The original accepts every response that does not explicitly start with
	// DENY, including an empty response after an HTTP transport error.
	return true, "", nil
}

func (s *Server) authorizeConnectionRequest(client *TCPClient, req *protocol.ConnectionRequest) error {
	cfg := s.Config()
	if req.Pickup && (cfg.Password != "" || cfg.AdminPassword != "") &&
		req.Password != cfg.Password && req.Password != cfg.AdminPassword {
		return rejectConnection(client, protocol.MsgConnectionPasswordRejected, ErrAuthenticationDenied)
	}
	allowed, reason, err := s.authenticatePickup(req)
	if err != nil {
		return err
	}
	if allowed {
		if client != nil {
			client.Admin = req.Pickup && cfg.AdminPassword != "" && req.Password == cfg.AdminPassword
		}
		return nil
	}
	packet, err := protocol.MarshalAuthDenied(reason)
	if err != nil {
		return err
	}
	if err := sendTCP(client, packet); err != nil {
		return err
	}
	return ErrAuthenticationDenied
}
