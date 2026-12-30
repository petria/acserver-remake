package server

import (
	"bytes"
	"testing"
	"time"

	"acserver/internal/protocol"
)

func TestClientEventBroadcastAndUnknownEvents(t *testing.T) {
	fixture, pluginPackets := collisionTestServer(t)
	payload := []byte{protocol.MsgClientEvent, 3, 0, protocol.ClientEventBroadcast, 99, protocol.ClientEventBroadcast}
	if err := fixture.server.HandleTCPMessage(fixture.clients[0], payload); err != nil {
		t.Fatal(err)
	}
	want := []byte{protocol.MsgClientEvent, protocol.ClientEventBroadcast, fixture.cars[0].SessionID, 0}
	for client := range fixture.clients {
		if len(fixture.sent[client]) != 2 || !bytes.Equal(fixture.sent[client][0], want) || !bytes.Equal(fixture.sent[client][1], want) {
			t.Fatalf("client %d broadcasts = %x, want two %x packets", client, fixture.sent[client], want)
		}
	}
	if len(*pluginPackets) != 0 || len(fixture.server.jsonResult.Events) != 0 {
		t.Fatalf("non-collision events produced plugin or JSON output: %d, %d", len(*pluginPackets), len(fixture.server.jsonResult.Events))
	}
}

func TestBroadcastTCPUsesCarConnections(t *testing.T) {
	s, _, _, firstClient, secondClient, firstSent, secondSent := newGameplayTestServer()
	s.mu.Lock()
	delete(s.clients, secondClient)
	s.mu.Unlock()
	var unassociatedSent [][]byte
	s.RegisterClient(&TCPClient{Send: func(packet []byte) error {
		unassociatedSent = append(unassociatedSent, append([]byte(nil), packet...))
		return nil
	}})
	s.broadcastTCP([]byte{protocol.MsgChat}, firstClient)
	if len(*firstSent) != 0 {
		t.Fatalf("excluded sender received %x", *firstSent)
	}
	if len(*secondSent) != 1 || !bytes.Equal((*secondSent)[0], []byte{protocol.MsgChat}) {
		t.Fatalf("car connection packets = %x", *secondSent)
	}
	if len(unassociatedSent) != 0 {
		t.Fatalf("client without a car received %x", unassociatedSent)
	}
}

func TestVoteDeadlineIsStrictAndClearedAfterTimeout(t *testing.T) {
	s, _, _, firstClient, _, firstSent, secondSent := newGameplayTestServer()
	now := time.Now()
	s.clock = func() time.Time { return now }
	if err := s.HandleTCPMessage(firstClient, []byte{protocol.MsgVoteNextSession, 1}); err != nil {
		t.Fatal(err)
	}
	s.currentVote.deadline = now
	*firstSent = nil
	*secondSent = nil
	s.StepVote()
	if s.currentVote == nil || len(*firstSent) != 0 || len(*secondSent) != 0 {
		t.Fatalf("vote completed at equality: vote=%#v sent=%d/%d", s.currentVote, len(*firstSent), len(*secondSent))
	}
	now = now.Add(time.Nanosecond)
	s.StepVote()
	if s.currentVote != nil || len(*firstSent) != 1 || len(*secondSent) != 1 {
		t.Fatalf("expired vote did not finish: vote=%#v sent=%d/%d", s.currentVote, len(*firstSent), len(*secondSent))
	}
}
