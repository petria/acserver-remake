package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

const DefaultLobbyBaseURL = "http://93.57.10.21/lobby.ashx"

var ErrLobbyNotRegistered = errors.New("lobby: server is not registered")

// LobbyClient implements the registration and ping requests recovered from
// the original server. PasswordSet and FixedSetup are useful for isolated
// clients; a server-backed client derives both from its current state.
type LobbyClient struct {
	BaseURL     string
	HTTPClient  *http.Client
	Config      config.Config
	PasswordSet bool
	FixedSetup  bool
	server      *Server
}

func NewLobbyClient(baseURL string, cfg config.Config) *LobbyClient {
	if baseURL == "" {
		baseURL = DefaultLobbyBaseURL
	}
	return &LobbyClient{
		BaseURL:     baseURL,
		HTTPClient:  &http.Client{Timeout: 10 * time.Second},
		Config:      cfg,
		PasswordSet: cfg.Password != "",
	}
}

func NewLobbyClientForServer(baseURL string, s *Server) *LobbyClient {
	client := NewLobbyClient(baseURL, s.Config())
	client.server = s
	return client
}

func (c *LobbyClient) config() config.Config {
	if c.server != nil {
		return c.server.Config()
	}
	return c.Config
}

func (c *LobbyClient) sessions() []Session {
	if c.server != nil {
		return c.server.Sessions()
	}
	return makeSessions(c.config().Sessions)
}

func (c *LobbyClient) clientCount() int {
	if c.server != nil {
		return c.server.ConnectedCarCount()
	}
	return 0
}

func (c *LobbyClient) timeLeft() uint32 {
	if c.server != nil {
		return c.server.TimeLeft() / 1000
	}
	return 0
}

func (c *LobbyClient) passwordSet() bool {
	if c.server != nil {
		return c.config().Password != ""
	}
	return c.PasswordSet || c.config().Password != ""
}

func (c *LobbyClient) hasFixedSetup() bool {
	if c.server != nil {
		for _, entry := range c.server.Entries() {
			if strings.TrimSpace(entry.FixedSetup) != "" {
				return true
			}
		}
		return false
	}
	return c.FixedSetup
}

func (c *LobbyClient) endpoint(action string) string {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultLobbyBaseURL
	}
	return base + "/" + action + "?"
}

func (c *LobbyClient) Register(ctx context.Context) error {
	cfg := c.config()
	sessions, durations := lobbySessionLists(cfg, c.sessions())
	query := fmt.Sprintf(
		"name=%s&port=%d&tcp_port=%d&max_clients=%d&track=%s&cars=%s&timeofday=%d&sessions=%s&durations=%s&password=%s&version=%d&pickup=%s&autoclutch=%d&abs=%d&tc=%d&stability=%d&legal_tyres=%s&fixed_setup=%d&timed=%s&extra=%s&pit=%s&inverted=%s",
		url.QueryEscape(cfg.Name),
		cfg.UDPPort,
		cfg.TCPPort,
		cfg.MaxClients,
		url.QueryEscape(lobbyTrackName(cfg)),
		url.QueryEscape(lobbyCars(cfg)),
		int(cfg.SunAngle),
		sessions,
		durations,
		url.QueryEscape(lobbyBool(c.passwordSet())),
		protocol.ProtocolVersion,
		lobbyBool(cfg.PickupModeEnabled),
		lobbyBoolInt(cfg.AutoclutchAllowed),
		cfg.ABSAllowed,
		cfg.TCAllowed,
		lobbyBoolInt(cfg.StabilityAllowed),
		cfg.LegalTyres,
		lobbyBoolInt(c.hasFixedSetup()),
		lobbyBool(isTimedRace(cfg)),
		lobbyBool(cfg.HasExtraLap),
		lobbyBool(cfg.PitWindowEnd != 0),
		lobbyBool(cfg.ReversedGridPositions != 0),
	)
	return c.request(ctx, "register", query)
}

func (c *LobbyClient) Ping(ctx context.Context) error {
	cfg := c.config()
	query := fmt.Sprintf(
		"port=%d&tcp_port=%d&timeleft=%d&clients=%d&pickup=%s",
		cfg.UDPPort,
		cfg.TCPPort,
		c.timeLeft(),
		c.clientCount(),
		lobbyBool(cfg.PickupModeEnabled),
	)
	return c.request(ctx, "ping", query)
}

func (c *LobbyClient) request(ctx context.Context, action, query string) error {
	if c == nil || c.HTTPClient == nil {
		return fmt.Errorf("lobby: client is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(action)+query, nil)
	if err != nil {
		return fmt.Errorf("lobby: invalid endpoint: %w", err)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if readErr != nil {
		return fmt.Errorf("lobby: read response: %w", readErr)
	}
	body := strings.TrimSpace(string(bodyBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("lobby: unexpected HTTP status %s: %s", resp.Status, body)
	}
	if action == "ping" && strings.Contains(body, "ERROR,SERVER NOT REGISTERED") {
		return ErrLobbyNotRegistered
	}
	if !strings.Contains(body, "OK") {
		return fmt.Errorf("lobby: unexpected response %q", body)
	}
	return nil
}

func lobbyTrackName(cfg config.Config) string {
	track := strings.Trim(cfg.Track, " ")
	configTrack := strings.Trim(cfg.ConfigTrack, " ")
	if configTrack != "" {
		return track + "-" + configTrack
	}
	return track
}

func lobbyCars(cfg config.Config) string {
	return strings.Join(configuredCars(cfg), ",")
}

// configuredCars mirrors InitCfg's strings.Split(CARS, ";"). The lobby
// representation joins those entries with commas, but commas in the INI value
// are not a separator.
func configuredCars(cfg config.Config) []string {
	return strings.Split(cfg.Cars, ";")
}

func isTimedRace(cfg config.Config) bool {
	race, ok := cfg.Sessions["RACE"]
	return ok && race.Time > 0
}

// The original lobby numbers its public session list BOOK=0, PRACTICE=1,
// QUALIFY=2, RACE=3. The remake stores that order in Session.Index.
func lobbySessionLists(cfg config.Config, sessions []Session) (string, string) {
	timedRace := isTimedRace(cfg)
	sessionStrings := make([]string, 0, len(sessions))
	durationStrings := make([]string, 0, len(sessions))
	for _, session := range sessions {
		sessionType := int(sessionWireType(session))
		sessionStrings = append(sessionStrings, strconv.Itoa(sessionType))
		duration := int64(session.Time) * 60
		if sessionType == 3 && !timedRace {
			duration = int64(session.Laps)
		}
		durationStrings = append(durationStrings, strconv.FormatInt(duration, 10))
	}
	return strings.Join(sessionStrings, ","), strings.Join(durationStrings, ",")
}

func lobbyBool(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func lobbyBoolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// RunLobby registers once and then sends periodic ping requests until the
// context is cancelled. A not-registered response triggers a fresh registration.
func (s *Server) RunLobby(ctx context.Context, client *LobbyClient, pingInterval time.Duration) {
	if client == nil {
		return
	}
	if err := client.Register(ctx); err != nil && ctx.Err() == nil {
		s.logError("lobby register", err)
	} else if ctx.Err() == nil {
		s.logInfo("lobby registration succeeded")
	}
	if pingInterval <= 0 {
		pingInterval = time.Minute
	}
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := client.Ping(ctx)
			if errors.Is(err, ErrLobbyNotRegistered) {
				if registerErr := client.Register(ctx); registerErr != nil && ctx.Err() == nil {
					s.logError("lobby re-register", registerErr)
				} else if ctx.Err() == nil {
					s.logInfo("lobby re-registration succeeded")
				}
			} else if err != nil && ctx.Err() == nil {
				s.logError("lobby ping", err)
			}
		}
	}
}
