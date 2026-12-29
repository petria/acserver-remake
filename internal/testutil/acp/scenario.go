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
	ScenarioJoin      = "join"
	ScenarioUpdates   = "updates"
	ScenarioChat      = "chat"
	ScenarioReconnect = "reconnect"
	ScenarioMulti     = "multi"

	updateCount = 3
)

// ScenarioNames returns the scenarios available to integration and
// differential runners in a stable order.
func ScenarioNames() []string {
	return []string{ScenarioJoin, ScenarioUpdates, ScenarioChat, ScenarioReconnect, ScenarioMulti}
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
	client *Client
	id     int
	log    *eventLog
}

func (r *recorder) add(direction, transport string, payload []byte) {
	event := Event{
		Client:    r.id,
		Direction: direction,
		Transport: transport,
		Length:    len(payload),
		Payload:   hex.EncodeToString(payload),
	}
	if len(payload) > 0 {
		event.ID = payload[0]
	}
	r.log.mu.Lock()
	event.Sequence = len(r.log.events)
	r.log.events = append(r.log.events, event)
	r.log.mu.Unlock()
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
	return payload, nil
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
	if name == ScenarioMulti {
		requiredClients = 2
	}
	if (name == ScenarioMulti && clientCount != 2) || (name != ScenarioMulti && clientCount != 1) {
		returnErr = fmt.Errorf("acp: scenario %s requires %d clients", name, requiredClients)
		result.Error = returnErr.Error()
		return result, returnErr
	}
	if name != ScenarioJoin && name != ScenarioUpdates && name != ScenarioChat && name != ScenarioReconnect && name != ScenarioMulti {
		returnErr = fmt.Errorf("acp: unknown scenario %q", name)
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
		err = runReconnect(ctx, clients, recorders, dial)
	case ScenarioMulti:
		err = runMulti(recorders)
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

func runReconnect(ctx context.Context, clients []*Client, recorders []*recorder, dial DialFunc) error {
	recorder := recorders[0]
	request := DefaultConnectionRequest(0)
	if err := recorder.connect(request); err != nil {
		return err
	}
	if err := recorder.client.Close(); err != nil {
		return err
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
