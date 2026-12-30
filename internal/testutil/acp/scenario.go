package acp

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"acserver/internal/protocol"
)

const (
	ScenarioJoin                        = "join"
	ScenarioUpdates                     = "updates"
	ScenarioChat                        = "chat"
	ScenarioReconnect                   = "reconnect"
	ScenarioReconnectImmediate          = "reconnect_immediate"
	ScenarioMulti                       = "multi"
	ScenarioGrid                        = "grid"
	ScenarioCarLists                    = "car_lists"
	ScenarioSession                     = "session"
	ScenarioLaps                        = "laps"
	ScenarioKick                        = "kick"
	ScenarioDisconnect                  = "disconnect"
	ScenarioTimeSync                    = "time_sync"
	ScenarioExpiration                  = "expiration"
	ScenarioRaceStart                   = "race_start"
	ScenarioSingleRace                  = "single_race"
	ScenarioReversedGrid                = "reversed_grid"
	ScenarioReversedGridMulti           = "reversed_grid_multi"
	ScenarioReversedGridMultiPartial    = "reversed_grid_multi_partial"
	ScenarioReversedGridMultiTwoPartial = "reversed_grid_multi_two_partial"
	ScenarioReversedGridMultiFullSlots  = "reversed_grid_multi_full_slots"
	ScenarioReversedGridSingleSlot      = "reversed_grid_single_slot"
	ScenarioReversedGridOverSlots       = "reversed_grid_over_slots"
	ScenarioReversedGridDisconnect      = "reversed_grid_disconnect"
	ScenarioReversedGridPartial         = "reversed_grid_partial"
	ScenarioRestartRanking              = "restart_ranking"

	updateCount = 3
)

// ScenarioNames returns the scenarios available to integration and
// differential runners in a stable order.
func ScenarioNames() []string {
	return []string{
		ScenarioJoin, ScenarioUpdates, ScenarioChat, ScenarioReconnect,
		ScenarioReconnectImmediate, ScenarioMulti, ScenarioCarLists, ScenarioSession,
		ScenarioGrid, ScenarioLaps, ScenarioKick, ScenarioDisconnect, ScenarioTimeSync, ScenarioExpiration,
		ScenarioRaceStart, ScenarioSingleRace, ScenarioReversedGrid, ScenarioReversedGridMulti,
		ScenarioReversedGridMultiPartial, ScenarioReversedGridMultiFullSlots,
		ScenarioReversedGridMultiTwoPartial,
		ScenarioReversedGridSingleSlot, ScenarioReversedGridOverSlots, ScenarioReversedGridDisconnect,
		ScenarioReversedGridPartial, ScenarioRestartRanking,
	}
}

// DialFunc creates a client for one scenario connection.
type DialFunc func(context.Context) (*Client, error)

// Event is one recorded direction of ACP traffic.
type Event struct {
	Client    int    `json:"client"`
	Sequence  int    `json:"sequence"`
	Direction string `json:"direction"`
	Transport string `json:"transport"`
	ID        byte   `json:"id"`
	Length    int    `json:"length"`
	Payload   string `json:"payload"`
	// SessionType is recorder metadata used to distinguish race total times
	// from practice and qualifying best-lap values during comparison.
	SessionType    byte `json:"-"`
	SessionTypeSet bool `json:"-"`
	// CapturedAt is diagnostic only and is excluded from JSON and comparison.
	CapturedAt time.Time `json:"-"`
}

// Result is the sanitized transcript produced by a scenario.
type Result struct {
	Scenario string  `json:"scenario"`
	Events   []Event `json:"events"`
	Error    string  `json:"error,omitempty"`
}

type eventLog struct {
	mu     sync.Mutex
	events []Event
}

type recorder struct {
	client         *Client
	id             int
	log            *eventLog
	sessionType    byte
	sessionTypeSet bool
	raceOverSeen   bool
}

func (r *recorder) add(direction, transport string, payload []byte) int {
	event := Event{
		Client:         r.id,
		Direction:      direction,
		Transport:      transport,
		Length:         len(payload),
		Payload:        hex.EncodeToString(payload),
		SessionType:    r.sessionType,
		SessionTypeSet: r.sessionTypeSet,
		CapturedAt:     time.Now(),
	}
	if len(payload) > 0 {
		event.ID = payload[0]
	}
	r.log.mu.Lock()
	event.Sequence = len(r.log.events)
	r.log.events = append(r.log.events, event)
	sequence := event.Sequence
	r.log.mu.Unlock()
	return sequence
}

func (r *recorder) sendTCP(payload []byte) error {
	r.add("client-to-server", "TCP", payload)
	return r.client.SendTCP(payload)
}

func (r *recorder) sendTCPBatch(payloads ...[]byte) error {
	for _, payload := range payloads {
		r.add("client-to-server", "TCP", payload)
	}
	return r.client.SendTCPBatch(payloads...)
}

func (r *recorder) readTCP(timeout time.Duration) ([]byte, error) {
	payload, err := r.client.ReadTCP(timeout)
	if err != nil {
		return nil, err
	}
	r.add("server-to-client", "TCP", payload)
	r.updateSessionType(payload)
	return payload, nil
}

func (r *recorder) updateSessionType(payload []byte) {
	if len(payload) == 0 {
		return
	}
	packet, err := protocol.NewPacket(payload)
	if err != nil {
		return
	}
	switch packet.ID {
	case protocol.MsgRaceOver:
		r.log.mu.Lock()
		r.raceOverSeen = true
		r.log.mu.Unlock()
	case protocol.MsgNewSession:
		msg, err := readSessionInfoForComparison(packet.Reader)
		if err == nil {
			r.sessionType = msg.Type
			r.sessionTypeSet = true
		}
	case protocol.MsgHandshake:
		msg, err := protocol.ReadHandshakeMessage(packet.Reader)
		if err == nil {
			r.sessionType = msg.CurrentSession.Type
			r.sessionTypeSet = true
		}
	}
}

func (r *recorder) waitForRaceOver(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		r.log.mu.Lock()
		seen := r.raceOverSeen
		r.log.mu.Unlock()
		if seen {
			return nil
		}
		if !time.Now().Before(deadline) {
			return errors.New("acp: race-over packet was not received")
		}
		payload, err := r.readTCP(time.Until(deadline))
		if err != nil {
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		if packet.ID == protocol.MsgRaceOver {
			return nil
		}
	}
}

func (r *recorder) sendUDP(payload []byte) error {
	r.add("client-to-server", "UDP", payload)
	return r.client.SendUDP(payload)
}

func (r *recorder) readUDP(timeout time.Duration) ([]byte, error) {
	payload, err := r.client.ReadUDP(timeout)
	if err != nil {
		return nil, err
	}
	r.add("server-to-client", "UDP", payload)
	return payload, nil
}

func (r *recorder) drainTCP(wait time.Duration) error {
	for {
		_, err := r.readTCP(wait)
		if err == nil {
			continue
		}
		if isTimeout(err) {
			return nil
		}
		return err
	}
}

func (r *recorder) drainUDP(wait time.Duration) error {
	for {
		_, err := r.readUDP(wait)
		if err == nil {
			continue
		}
		if isTimeout(err) {
			return nil
		}
		return err
	}
}

func isTimeout(err error) bool {
	var networkError net.Error
	return errors.As(err, &networkError) && networkError.Timeout()
}

func (r *recorder) connect(request *protocol.ConnectionRequest) error {
	payload, err := protocol.MarshalConnectionRequest(request)
	if err != nil {
		return err
	}
	if err := r.sendTCP(payload); err != nil {
		return err
	}
	response, err := r.readTCP(DefaultTimeout)
	if err != nil {
		return err
	}
	if len(response) == 0 {
		return errors.New("acp: empty connection response")
	}
	if response[0] != protocol.MsgHandshake && response[0] != protocol.MsgConnectionAccepted {
		return fmt.Errorf("acp: unexpected connection response 0x%02X", response[0])
	}
	return nil
}

func (r *recorder) requestCarLists() error {
	for start := 0; start < 256; start += 10 {
		if err := r.sendTCP([]byte{0x3F, byte(start)}); err != nil {
			return err
		}
		response, err := r.readTCP(DefaultTimeout)
		if err != nil {
			return err
		}
		if len(response) < 3 || response[0] != 0x40 {
			return fmt.Errorf("acp: invalid car-list response at start %d", start)
		}
		if int(response[2]) < 10 {
			return nil
		}
	}
	return errors.New("acp: car-list pagination did not terminate")
}

func (r *recorder) associateUDP(sessionID byte) error {
	if err := r.sendUDP([]byte{0x4E, sessionID}); err != nil {
		return err
	}
	response, err := r.readUDP(DefaultTimeout)
	if err != nil {
		return err
	}
	if len(response) != 1 || response[0] != 0x4E {
		return fmt.Errorf("acp: invalid UDP association response %x", response)
	}
	return nil
}

func (r *recorder) sendUpdate(sequence byte) error {
	update := DefaultCarUpdate(sequence)
	payload, err := protocol.MarshalCarUpdate(&update)
	if err != nil {
		return err
	}
	return r.sendUDP(payload)
}

func (r *recorder) sendP2P(count uint16, control byte) error {
	payload, err := protocol.MarshalP2PMessage(&protocol.P2PMessage{Count: count, Control: control})
	if err != nil {
		return err
	}
	return r.sendP2PPayload(payload)
}

func (r *recorder) sendP2PPayload(payload []byte) error {
	if err := r.sendTCP(payload); err != nil {
		return err
	}
	response, err := r.readTCP(DefaultTimeout)
	if err != nil {
		return err
	}
	if len(response) == 0 || response[0] != protocol.MsgP2P {
		return fmt.Errorf("acp: invalid P2P response %x", response)
	}
	return nil
}

func (r *recorder) answerPing() error {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := r.readUDP(time.Until(deadline))
		if err != nil {
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		if packet.ID != protocol.MsgPing {
			continue
		}
		ping, err := protocol.ReadPingMessage(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		response, err := protocol.MarshalTimeSyncMessage(&protocol.TimeSyncMessage{
			ServerTime: ping.Time,
			ClientTime: 123456,
		})
		if err != nil {
			return err
		}
		return r.sendUDP(response)
	}
	return errors.New("acp: ping was not received")
}

func (r *recorder) sendChat(sessionID byte, text string) error {
	payload, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: sessionID, Text: text})
	if err != nil {
		return err
	}
	return r.sendTCP(payload)
}

func (r *recorder) readChat() (*protocol.ChatMessage, error) {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := r.readTCP(time.Until(deadline))
		if err != nil {
			return nil, err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return nil, err
		}
		if packet.ID != protocol.MsgChat {
			continue
		}
		message, err := protocol.ReadChatMessage(packet.Reader)
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		return message, nil
	}
	return nil, errors.New("acp: chat message was not received")
}

func (r *recorder) readRestartResponse() error {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		payload, err := r.readTCP(remaining)
		if err != nil {
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		if packet.ID != protocol.MsgChat {
			continue
		}
		message, err := protocol.ReadChatMessage(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		if message.Text == "OK. Restarting session" {
			return nil
		}
	}
	return errors.New("acp: restart response was not received")
}

func (r *recorder) readChatText(expected string) error {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := r.readTCP(time.Until(deadline))
		if err != nil {
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		if packet.ID != protocol.MsgChat {
			continue
		}
		message, err := protocol.ReadChatMessage(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		if message.Text == expected {
			return nil
		}
	}
	return fmt.Errorf("acp: chat response %q was not received", expected)
}

func (r *recorder) readPacketID(expected byte) error {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := r.readTCP(time.Until(deadline))
		if err != nil {
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		if packet.ID == expected {
			return nil
		}
	}
	return fmt.Errorf("acp: packet 0x%02X was not received", expected)
}

// RunScenario executes a named scenario using clients created by dial. The
// returned transcript is available even when the scenario returns an error.
func RunScenario(ctx context.Context, name string, dial DialFunc, clientCount int) (result Result, returnErr error) {
	result = Result{Scenario: name, Events: []Event{}}
	if dial == nil {
		returnErr = errors.New("acp: dial function is nil")
		result.Error = returnErr.Error()
		return result, returnErr
	}
	if clientCount < 1 {
		returnErr = errors.New("acp: client count must be positive")
		result.Error = returnErr.Error()
		return result, returnErr
	}
	requiredClients := 1
	switch name {
	case ScenarioJoin, ScenarioUpdates, ScenarioChat, ScenarioReconnect, ScenarioReconnectImmediate,
		ScenarioCarLists, ScenarioSession, ScenarioLaps, ScenarioTimeSync, ScenarioExpiration, ScenarioRaceStart:
	case ScenarioMulti, ScenarioGrid, ScenarioKick, ScenarioDisconnect, ScenarioReversedGrid,
		ScenarioReversedGridSingleSlot, ScenarioReversedGridOverSlots, ScenarioReversedGridDisconnect,
		ScenarioSingleRace, ScenarioReversedGridPartial, ScenarioRestartRanking:
		requiredClients = 2
	case ScenarioReversedGridMulti:
		requiredClients = 3
	case ScenarioReversedGridMultiPartial, ScenarioReversedGridMultiTwoPartial, ScenarioReversedGridMultiFullSlots:
		requiredClients = 3
	default:
		returnErr = fmt.Errorf("acp: unknown scenario %q", name)
		result.Error = returnErr.Error()
		return result, returnErr
	}
	if clientCount != requiredClients {
		returnErr = fmt.Errorf("acp: scenario %s requires %d clients", name, requiredClients)
		result.Error = returnErr.Error()
		return result, returnErr
	}

	log := &eventLog{events: []Event{}}
	clients := make([]*Client, clientCount)
	recorders := make([]*recorder, clientCount)
	defer func() {
		for _, client := range clients {
			if client != nil {
				_ = client.Close()
			}
		}
		result.Events = append(result.Events, log.events...)
	}()
	for i := 0; i < clientCount; i++ {
		client, err := dial(ctx)
		if err != nil {
			result.Error = err.Error()
			return result, err
		}
		clients[i] = client
		recorders[i] = &recorder{client: client, id: i, log: log}
	}

	var err error
	switch name {
	case ScenarioJoin:
		err = runJoin(recorders)
	case ScenarioUpdates:
		err = runUpdates(ctx, recorders[0])
	case ScenarioChat:
		err = runChat(recorders[0])
	case ScenarioReconnect:
		err = runReconnect(ctx, clients, recorders, dial, 250*time.Millisecond)
	case ScenarioReconnectImmediate:
		err = runReconnect(ctx, clients, recorders, dial, 0)
	case ScenarioMulti:
		err = runMulti(recorders)
	case ScenarioGrid:
		err = runGrid(recorders)
	case ScenarioCarLists:
		err = runCarLists(recorders[0])
	case ScenarioSession:
		err = runSession(ctx, clients, recorders, dial)
	case ScenarioLaps:
		err = runLaps(recorders[0])
	case ScenarioKick:
		err = runKick(recorders)
	case ScenarioDisconnect:
		err = runDisconnect(recorders)
	case ScenarioTimeSync:
		err = runTimeSync(recorders[0])
	case ScenarioExpiration:
		err = runExpiration(recorders[0])
	case ScenarioRaceStart:
		err = runRaceStart(ctx, recorders[0])
	case ScenarioSingleRace:
		err = runSingleRace(recorders)
	case ScenarioReversedGrid:
		err = runReversedGrid(recorders)
	case ScenarioReversedGridMulti, ScenarioReversedGridSingleSlot, ScenarioReversedGridOverSlots:
		err = runReversedGrid(recorders)
	case ScenarioReversedGridMultiPartial:
		err = runReversedGridPartial(recorders)
	case ScenarioReversedGridMultiTwoPartial:
		err = runReversedGridPartialLaps(recorders, 2)
	case ScenarioReversedGridMultiFullSlots:
		err = runReversedGrid(recorders)
	case ScenarioReversedGridDisconnect:
		err = runReversedGridDisconnect(recorders)
	case ScenarioReversedGridPartial:
		err = runReversedGridPartial(recorders)
	case ScenarioRestartRanking:
		err = runRestartRanking(recorders)
	}
	if err != nil {
		result.Error = err.Error()
	}
	return result, err
}

func runJoin(recorders []*recorder) error {
	for i, recorder := range recorders {
		if err := recorder.connect(DefaultConnectionRequest(i)); err != nil {
			return err
		}
		if err := recorder.requestCarLists(); err != nil {
			return err
		}
	}
	return nil
}

func runUpdates(ctx context.Context, recorder *recorder) error {
	if err := prepareClient(recorder, 0); err != nil {
		return err
	}
	for sequence := 1; sequence < updateCount; sequence++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
		if err := recorder.sendUpdate(byte(sequence)); err != nil {
			return err
		}
	}
	return recorder.drainTCP(100 * time.Millisecond)
}

func runChat(recorder *recorder) error {
	if err := prepareClient(recorder, 0); err != nil {
		return err
	}
	if err := recorder.sendChat(0, "test message"); err != nil {
		return err
	}
	message, err := recorder.readChat()
	if err != nil {
		return err
	}
	if message.Text != "test message" {
		return fmt.Errorf("acp: unexpected chat response %q", message.Text)
	}
	if err := recorder.sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	message, err = recorder.readChat()
	if err != nil {
		return err
	}
	if message.Text != "You are now Admin for this server" {
		return fmt.Errorf("acp: unexpected admin response %q", message.Text)
	}
	if err := recorder.sendChat(0, "/restart_session"); err != nil {
		return err
	}
	return recorder.readRestartResponse()
}

func runReconnect(ctx context.Context, clients []*Client, recorders []*recorder, dial DialFunc, eofDelay time.Duration) error {
	recorder := recorders[0]
	request := DefaultConnectionRequest(0)
	if err := recorder.connect(request); err != nil {
		return err
	}
	if err := recorder.client.Close(); err != nil {
		return err
	}
	if eofDelay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(eofDelay):
		}
	}
	client, err := dial(ctx)
	if err != nil {
		return err
	}
	clients[0] = client
	recorder.client = client
	return recorder.connect(request)
}

func runMulti(recorders []*recorder) error {
	for i, recorder := range recorders {
		if err := prepareClientWithTyre(recorder, i, false); err != nil {
			return err
		}
	}
	if len(recorders) > 1 {
		tyreMessage := &protocol.TyreCompoundMessage{Compound: "SV"}
		tyre, err := protocol.MarshalTyreCompoundMessage(tyreMessage)
		if err != nil {
			return err
		}
		if err := recorders[0].sendTCP(tyre); err != nil {
			return err
		}
		relay, err := recorders[1].readTCP(DefaultTimeout)
		if err != nil {
			return err
		}
		want, err := protocol.MarshalTyreCompoundServerMessage(0, tyreMessage)
		if err != nil {
			return err
		}
		if !bytes.Equal(relay, want) {
			return fmt.Errorf("acp: tyre relay = %x, want %x", relay, want)
		}
	}
	for sender := range recorders {
		text := fmt.Sprintf("client-%d", sender)
		if err := recorders[sender].sendChat(0, text); err != nil {
			return err
		}
		for _, receiver := range recorders {
			message, err := receiver.readChat()
			if err != nil {
				return err
			}
			if message.Text != text {
				return fmt.Errorf("acp: client %d received %q, want %q", receiver.id, message.Text, text)
			}
		}
	}
	return nil
}

func runGrid(recorders []*recorder) error {
	for i, recorder := range recorders {
		if err := prepareClientWithTyre(recorder, i, false); err != nil {
			return err
		}
		for _, receiver := range recorders {
			if err := receiver.drainTCP(100 * time.Millisecond); err != nil {
				return err
			}
			if err := receiver.drainUDP(50 * time.Millisecond); err != nil {
				return err
			}
		}
	}
	for i, recorder := range recorders {
		lap := protocol.LapCompletedClient{
			Timestamp: uint32(1000 + i*1000),
			LapTime:   uint32(60000 - i*10000),
			Sectors:   []uint32{10000, 20000, 30000},
		}
		payload, err := protocol.MarshalLapCompletedClient(&lap)
		if err != nil {
			return err
		}
		if err := recorder.sendTCP(payload); err != nil {
			return err
		}
		for _, receiver := range recorders {
			if err := receiver.readLapBroadcast(byte(i), lap.LapTime); err != nil {
				return err
			}
		}
	}
	for _, recorder := range recorders {
		if err := recorder.drainTCP(200 * time.Millisecond); err != nil {
			return err
		}
		if err := recorder.drainUDP(100 * time.Millisecond); err != nil {
			return err
		}
	}
	if err := recorders[0].sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	if err := recorders[0].readChatText("You are now Admin for this server"); err != nil {
		return err
	}
	if err := recorders[0].sendChat(0, "/next_session"); err != nil {
		return err
	}
	return readGridAndChat(recorders[0])
}

func runReversedGrid(recorders []*recorder) error {
	return runReversedGridWithDisconnect(recorders, -1)
}

func runSingleRace(recorders []*recorder) error {
	for i, recorder := range recorders {
		if err := prepareClientWithTyre(recorder, i, false); err != nil {
			return err
		}
	}
	if err := recorders[0].sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	if err := recorders[0].readChatText("You are now Admin for this server"); err != nil {
		return err
	}
	for _, recorder := range recorders {
		if err := waitForRaceStart(recorder); err != nil {
			return err
		}
	}
	for i, recorder := range recorders {
		lap := protocol.LapCompletedClient{
			Timestamp: uint32(1000 + i*1000),
			LapTime:   uint32(60000 - i*10000),
			Sectors:   []uint32{10000, 20000, 30000},
		}
		payload, err := protocol.MarshalLapCompletedClient(&lap)
		if err != nil {
			return err
		}
		if err := recorder.sendTCP(payload); err != nil {
			return err
		}
		for _, receiver := range recorders {
			if err := receiver.readLapBroadcast(byte(i), lap.LapTime); err != nil {
				return err
			}
		}
	}
	for _, recorder := range recorders {
		if err := recorder.waitForRaceOver(3 * time.Second); err != nil {
			return err
		}
	}
	if err := recorders[0].sendChat(0, "/next_session"); err != nil {
		return err
	}
	if err := readGridAndChat(recorders[0]); err != nil {
		return err
	}
	for _, recorder := range recorders {
		if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
			return err
		}
		if err := recorder.drainUDP(100 * time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func runReversedGridDisconnect(recorders []*recorder) error {
	return runReversedGridWithDisconnect(recorders, 1)
}

func runReversedGridWithDisconnect(recorders []*recorder, disconnect int) error {
	for i, recorder := range recorders {
		if err := prepareClientWithTyre(recorder, i, false); err != nil {
			return err
		}
	}
	if err := recorders[0].sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	if err := recorders[0].readChatText("You are now Admin for this server"); err != nil {
		return err
	}
	for range 2 {
		if err := recorders[0].sendChat(0, "/next_session"); err != nil {
			return err
		}
		if err := readGridAndChat(recorders[0]); err != nil {
			return err
		}
		for _, recorder := range recorders {
			if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
				return err
			}
			if err := recorder.drainUDP(100 * time.Millisecond); err != nil {
				return err
			}
		}
	}
	if err := waitForRaceStart(recorders[0]); err != nil {
		return err
	}
	for i, recorder := range recorders {
		lap := protocol.LapCompletedClient{
			Timestamp: uint32(1000 + i*1000),
			LapTime:   uint32(60000 - i*10000),
			Sectors:   []uint32{10000, 20000, 30000},
		}
		payload, err := protocol.MarshalLapCompletedClient(&lap)
		if err != nil {
			return err
		}
		if err := recorder.sendTCP(payload); err != nil {
			return err
		}
		for _, receiver := range recorders {
			if err := receiver.readLapBroadcast(byte(i), lap.LapTime); err != nil {
				return err
			}
		}
	}
	if disconnect >= 0 {
		if err := recorders[disconnect].client.Close(); err != nil {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, recorder := range recorders {
		if recorder.id == disconnect {
			continue
		}
		if err := recorder.waitForRaceOver(3 * time.Second); err != nil {
			return err
		}
	}
	for range 2 {
		if err := recorders[0].sendChat(0, "/next_session"); err != nil {
			return err
		}
		if err := readGridAndChat(recorders[0]); err != nil {
			return err
		}
		for _, recorder := range recorders {
			if recorder.id == disconnect {
				continue
			}
			if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
				return err
			}
			if err := recorder.drainUDP(100 * time.Millisecond); err != nil {
				return err
			}
		}
	}
	return nil
}

func runReversedGridPartial(recorders []*recorder) error {
	return runReversedGridPartialLaps(recorders, 1)
}

func runReversedGridPartialLaps(recorders []*recorder, lapCount int) error {
	for i, recorder := range recorders {
		if err := prepareClientWithTyre(recorder, i, false); err != nil {
			return err
		}
	}
	if err := recorders[0].sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	if err := recorders[0].readChatText("You are now Admin for this server"); err != nil {
		return err
	}
	for range 2 {
		if err := recorders[0].sendChat(0, "/next_session"); err != nil {
			return err
		}
		if err := readGridAndChat(recorders[0]); err != nil {
			return err
		}
		for _, recorder := range recorders {
			if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
				return err
			}
			if err := recorder.drainUDP(100 * time.Millisecond); err != nil {
				return err
			}
		}
	}
	if err := waitForRaceStart(recorders[0]); err != nil {
		return err
	}
	for i := 0; i < lapCount; i++ {
		lap := protocol.LapCompletedClient{
			Timestamp: uint32(1000 + i*1000),
			LapTime:   uint32(60000 - i*10000),
			Sectors:   []uint32{10000, 20000, 30000},
		}
		payload, err := protocol.MarshalLapCompletedClient(&lap)
		if err != nil {
			return err
		}
		if err := recorders[i].sendTCP(payload); err != nil {
			return err
		}
		for _, receiver := range recorders {
			if err := receiver.readLapBroadcast(byte(i), lap.LapTime); err != nil {
				return err
			}
		}
	}
	if err := recorders[0].sendChat(0, "/next_session"); err != nil {
		return err
	}
	if err := readGridAndChat(recorders[0]); err != nil {
		return err
	}
	for _, recorder := range recorders {
		if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
			return err
		}
		if err := recorder.drainUDP(100 * time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func runRestartRanking(recorders []*recorder) error {
	for i, recorder := range recorders {
		if err := prepareClientWithTyre(recorder, i, false); err != nil {
			return err
		}
	}
	for i, recorder := range recorders {
		lap := protocol.LapCompletedClient{
			Timestamp: uint32(1000 + i*1000),
			LapTime:   uint32(60000 - i*10000),
			Sectors:   []uint32{10000, 20000, 30000},
		}
		payload, err := protocol.MarshalLapCompletedClient(&lap)
		if err != nil {
			return err
		}
		if err := recorder.sendTCP(payload); err != nil {
			return err
		}
		for _, receiver := range recorders {
			if err := receiver.readLapBroadcast(byte(i), lap.LapTime); err != nil {
				return err
			}
		}
	}
	if err := recorders[0].sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	if err := recorders[0].readChatText("You are now Admin for this server"); err != nil {
		return err
	}
	if err := recorders[0].sendChat(0, "/restart_session"); err != nil {
		return err
	}
	if err := readGridAndChat(recorders[0]); err != nil {
		return err
	}
	for _, recorder := range recorders {
		if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
			return err
		}
		if err := recorder.drainUDP(100 * time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func waitForRaceStart(recorder *recorder) error {
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := recorder.readUDP(time.Second)
		if err != nil {
			if isTimeout(err) {
				continue
			}
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		switch packet.ID {
		case protocol.MsgRaceStart:
			msg, err := protocol.ReadRaceStartMessage(packet.Reader)
			if err != nil {
				return err
			}
			if err := packet.Finish(); err != nil {
				return err
			}
			if int64(msg.Now) >= int64(msg.SessionStart) {
				return nil
			}
		case protocol.MsgPing:
			ping, err := protocol.ReadPingMessage(packet.Reader)
			if err != nil {
				return err
			}
			response, err := protocol.MarshalTimeSyncMessage(&protocol.TimeSyncMessage{
				ServerTime: ping.Time,
				ClientTime: 123456,
			})
			if err != nil {
				return err
			}
			if err := recorder.sendUDP(response); err != nil {
				return err
			}
		}
	}
	return errors.New("acp: race-start packet was not received")
}

func (r *recorder) readLapBroadcast(sessionID byte, lapTime uint32) error {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		payload, err := r.readTCP(time.Until(deadline))
		if err != nil {
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		if packet.ID != protocol.MsgLapCompleted {
			continue
		}
		message, err := protocol.ReadLapCompletedServer(packet.Reader)
		if err != nil {
			return err
		}
		if err := packet.Finish(); err != nil {
			return err
		}
		if message.SessionID == sessionID && message.LapTime == lapTime {
			return nil
		}
	}
	return fmt.Errorf("acp: lap broadcast for session %d and time %d was not received", sessionID, lapTime)
}

func readGridAndChat(recorder *recorder) error {
	deadline := time.Now().Add(3 * time.Second)
	gridReceived := false
	chatReceived := false
	for time.Now().Before(deadline) {
		payload, err := recorder.readTCP(time.Until(deadline))
		if err != nil {
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		switch packet.ID {
		case protocol.MsgNewSession:
			message, err := readSessionInfoForComparison(packet.Reader)
			if err != nil {
				return err
			}
			_ = message.Grid
			gridReceived = true
		case protocol.MsgChat:
			message, err := protocol.ReadChatMessage(packet.Reader)
			if err != nil {
				return err
			}
			if err := packet.Finish(); err != nil {
				return err
			}
			if message.Text == "OK. Moving to next session" || message.Text == "OK. Restarting session" {
				chatReceived = true
			}
		}
		if gridReceived && chatReceived {
			return nil
		}
	}
	return errors.New("acp: grid and next-session response were not received")
}

func runCarLists(recorder *recorder) error {
	if err := recorder.connect(DefaultConnectionRequest(0)); err != nil {
		return err
	}
	for _, start := range []byte{0, 10, 20, 250, 255} {
		if err := recorder.sendTCP([]byte{0x3F, start}); err != nil {
			return err
		}
		response, err := recorder.readTCP(DefaultTimeout)
		if err != nil {
			return err
		}
		if len(response) < 3 || response[0] != 0x40 || response[1] != start {
			return fmt.Errorf("acp: invalid car-list response at start %d: %x", start, response)
		}
	}
	return nil
}

func runSession(ctx context.Context, clients []*Client, recorders []*recorder, dial DialFunc) error {
	recorder := recorders[0]
	if err := prepareClient(recorder, 0); err != nil {
		return err
	}
	if err := recorder.sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	if err := recorder.readChatText("You are now Admin for this server"); err != nil {
		return err
	}
	if err := recorder.sendChat(0, "/restart_session"); err != nil {
		return err
	}
	if err := recorder.readChatText("OK. Restarting session"); err != nil {
		return err
	}
	if err := recorder.drainTCP(150 * time.Millisecond); err != nil {
		return err
	}
	if err := recorder.sendChat(0, "/next_session"); err != nil {
		return err
	}
	if err := recorder.readChatText("OK. Moving to next session"); err != nil {
		return err
	}
	if err := recorder.drainTCP(150 * time.Millisecond); err != nil {
		return err
	}
	if err := recorder.client.Close(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(250 * time.Millisecond):
	}
	client, err := dial(ctx)
	if err != nil {
		return err
	}
	clients[0] = client
	recorder.client = client
	if err := recorder.connect(DefaultConnectionRequest(0)); err != nil {
		return err
	}
	return recorder.requestCarLists()
}

func runLaps(recorder *recorder) error {
	if err := prepareClient(recorder, 0); err != nil {
		return err
	}
	for _, lap := range []protocol.LapCompletedClient{
		{Timestamp: 1000, LapTime: 60000, Sectors: []uint32{10000, 20000, 30000}},
		{Timestamp: 900, LapTime: 40000, Sectors: []uint32{10000, 20000, 10000}},
		{Timestamp: 2000, LapTime: 50000, Sectors: []uint32{10000, 20000, 20000}, Cuts: 1},
		{Timestamp: 3000, LapTime: 40000, Sectors: []uint32{10000, 10000, 20000}},
	} {
		payload, err := protocol.MarshalLapCompletedClient(&lap)
		if err != nil {
			return err
		}
		if err := recorder.sendTCP(payload); err != nil {
			return err
		}
	}
	if err := recorder.drainTCP(300 * time.Millisecond); err != nil {
		return err
	}
	return recorder.drainUDP(100 * time.Millisecond)
}

func runKick(recorders []*recorder) error {
	for i, recorder := range recorders {
		if err := prepareClientWithTyre(recorder, i, false); err != nil {
			return err
		}
	}
	if err := recorders[0].sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	if err := recorders[0].readChatText("You are now Admin for this server"); err != nil {
		return err
	}
	if err := recorders[0].sendChat(0, "/kick_id 1"); err != nil {
		return err
	}
	if err := recorders[0].readChatText("OK. Kicking Test Player 1"); err != nil {
		return err
	}
	if err := recorders[1].readPacketID(protocol.MsgKick); err != nil {
		return err
	}
	for _, recorder := range recorders {
		if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func runDisconnect(recorders []*recorder) error {
	for i, recorder := range recorders {
		if err := prepareClientWithTyre(recorder, i, false); err != nil {
			return err
		}
	}
	if err := recorders[1].sendTCP([]byte{0x43}); err != nil {
		return err
	}
	if err := recorders[0].readPacketID(protocol.MsgCarDisconnected); err != nil {
		return err
	}
	for _, recorder := range recorders {
		if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func runTimeSync(recorder *recorder) error {
	if err := prepareClient(recorder, 0); err != nil {
		return err
	}
	if err := recorder.answerPing(); err != nil {
		return err
	}
	payload, err := protocol.MarshalTimeSyncMessage(&protocol.TimeSyncMessage{
		ServerTime: 123456,
		ClientTime: 654321,
	})
	if err != nil {
		return err
	}
	if err := recorder.sendUDP(payload); err != nil {
		return err
	}
	if err := recorder.drainUDP(100 * time.Millisecond); err != nil {
		return err
	}
	return recorder.drainTCP(100 * time.Millisecond)
}

func runExpiration(recorder *recorder) error {
	if err := prepareClient(recorder, 0); err != nil {
		return err
	}
	if err := recorder.drainTCP(1500 * time.Millisecond); err != nil {
		return err
	}
	return recorder.drainUDP(100 * time.Millisecond)
}

func runRaceStart(ctx context.Context, recorder *recorder) error {
	if err := prepareClient(recorder, 0); err != nil {
		return err
	}
	if err := recorder.sendChat(0, "/admin "+TestAdminPassword); err != nil {
		return err
	}
	if err := recorder.readChatText("You are now Admin for this server"); err != nil {
		return err
	}
	for range 2 {
		if err := recorder.sendChat(0, "/next_session"); err != nil {
			return err
		}
		if err := recorder.readChatText("OK. Moving to next session"); err != nil {
			return err
		}
		if err := recorder.drainTCP(150 * time.Millisecond); err != nil {
			return err
		}
		if err := recorder.drainUDP(200 * time.Millisecond); err != nil {
			return err
		}
	}

	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		payload, err := recorder.readUDP(time.Second)
		if err != nil {
			if isTimeout(err) {
				continue
			}
			return err
		}
		packet, err := protocol.NewPacket(payload)
		if err != nil {
			return err
		}
		switch packet.ID {
		case protocol.MsgRaceStart:
			return nil
		case protocol.MsgPing:
			ping, err := protocol.ReadPingMessage(packet.Reader)
			if err != nil {
				return err
			}
			response, err := protocol.MarshalTimeSyncMessage(&protocol.TimeSyncMessage{
				ServerTime: ping.Time,
				ClientTime: 123456,
			})
			if err != nil {
				return err
			}
			if err := recorder.sendUDP(response); err != nil {
				return err
			}
		}
	}
	return errors.New("acp: race-start packet was not received")
}

// prepareClient follows the observed game-client exchange before gameplay or
// chat traffic: car lists, initial P2P, zero P2P, UDP association, first
// update, ping, and initial-state drain.
func prepareClient(recorder *recorder, index int) error {
	return prepareClientWithTyre(recorder, index, true)
}

func prepareClientWithTyre(recorder *recorder, index int, includeTyre bool) error {
	if err := recorder.connect(DefaultConnectionRequest(index)); err != nil {
		return err
	}
	if err := recorder.requestCarLists(); err != nil {
		return err
	}
	if err := recorder.sendP2P(0xFFFF, 0); err != nil {
		return err
	}
	zeroP2P, err := protocol.MarshalP2PMessage(&protocol.P2PMessage{Count: 0, Control: 0})
	if err != nil {
		return err
	}
	if includeTyre {
		tyre, err := protocol.MarshalTyreCompoundMessage(&protocol.TyreCompoundMessage{Compound: "SV"})
		if err != nil {
			return err
		}
		if err := recorder.sendTCP(tyre); err != nil {
			return err
		}
		if err := recorder.sendTCPBatch(tyre, zeroP2P); err != nil {
			return err
		}
	} else if err := recorder.sendTCP(zeroP2P); err != nil {
		return err
	}
	if err := recorder.associateUDP(byte(index)); err != nil {
		return err
	}
	if err := recorder.sendUpdate(0); err != nil {
		return err
	}
	if err := recorder.answerPing(); err != nil {
		return err
	}
	// Race-start timing is asynchronous and can arrive after the first ping.
	// Observe it before closing the scenario so both implementations are
	// compared over the same wire traffic window.
	if err := recorder.drainUDP(600 * time.Millisecond); err != nil {
		return err
	}
	if err := recorder.drainTCP(100 * time.Millisecond); err != nil {
		return err
	}
	return nil
}
