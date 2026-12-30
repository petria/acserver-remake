package server

import (
	"bytes"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func newGameplayTestServer() (*Server, *Car, *Car, *TCPClient, *TCPClient, *[][]byte, *[][]byte) {
	cfg := config.DefaultConfig()
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 10},
	}
	s := New(cfg, []config.Entry{
		{Index: 0, GUID: "guid-a", DriverName: "Player"},
		{Index: 1, GUID: "guid-b", DriverName: "Other"},
	})
	first := s.CarByGUID("guid-a")
	second := s.CarByGUID("guid-b")
	first.Connected = true
	second.Connected = true
	var firstSent [][]byte
	var secondSent [][]byte
	firstClient := &TCPClient{Car: first, Send: func(packet []byte) error {
		firstSent = append(firstSent, append([]byte(nil), packet...))
		return nil
	}}
	secondClient := &TCPClient{Car: second, Send: func(packet []byte) error {
		secondSent = append(secondSent, append([]byte(nil), packet...))
		return nil
	}}
	firstClient.HandshakeDone = true
	secondClient.HandshakeDone = true
	s.RegisterClient(firstClient)
	s.RegisterClient(secondClient)
	return s, first, second, firstClient, secondClient, &firstSent, &secondSent
}

func TestDamageAndTyreRelayExcludeSender(t *testing.T) {
	s, first, _, firstClient, secondClient, firstSent, secondSent := newGameplayTestServer()
	firstClient.HandshakeDone = true
	secondClient.HandshakeDone = true
	damage := &protocol.DamageMessage{Values: [5]float32{0.1, 0.2, 0.3, 0.4, 0.5}}
	payload, err := protocol.MarshalDamageClientMessage(damage)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(firstClient, payload); err != nil {
		t.Fatal(err)
	}
	if len(*firstSent) != 0 || len(*secondSent) != 1 {
		t.Fatalf("damage relay counts = %d, %d", len(*firstSent), len(*secondSent))
	}
	wantDamage, _ := protocol.MarshalDamageServerMessage(first.SessionID, damage)
	if !bytes.Equal((*secondSent)[0], wantDamage) {
		t.Fatalf("damage relay = %x, want %x", (*secondSent)[0], wantDamage)
	}
	if first.Damage != damage.Values {
		t.Fatalf("stored damage = %#v", first.Damage)
	}

	*firstSent = nil
	*secondSent = nil
	tyre := &protocol.TyreCompoundMessage{Compound: "SV"}
	payload, err = protocol.MarshalTyreCompoundMessage(tyre)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(firstClient, payload); err != nil {
		t.Fatal(err)
	}
	if len(*firstSent) != 0 || len(*secondSent) != 1 {
		t.Fatalf("tyre relay counts = %d, %d", len(*firstSent), len(*secondSent))
	}
	wantTyre := []byte{protocol.MsgTyreCompound, first.SessionID, 2, 'S', 'V'}
	if !bytes.Equal((*secondSent)[0], wantTyre) {
		t.Fatalf("tyre relay = %x, want %x", (*secondSent)[0], wantTyre)
	}
	if first.TyreCompound != "SV" {
		t.Fatalf("stored tyre = %q", first.TyreCompound)
	}
}

func readVoteStatus(t *testing.T, packet []byte) *protocol.VoteStatus {
	t.Helper()
	parsed, err := protocol.NewPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	status, err := protocol.ReadVoteStatusMessage(parsed.Reader, parsed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := parsed.Finish(); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestVoteQuorumDuplicatesAndKickTarget(t *testing.T) {
	s, _, second, firstClient, secondClient, firstSent, secondSent := newGameplayTestServer()
	if err := s.HandleTCPMessage(firstClient, []byte{protocol.MsgVoteNextSession, 1}); err != nil {
		t.Fatal(err)
	}
	if len(*firstSent) != 1 || len(*secondSent) != 1 {
		t.Fatalf("first vote broadcasts = %d, %d", len(*firstSent), len(*secondSent))
	}
	status := readVoteStatus(t, (*firstSent)[0])
	if status.Type != protocol.MsgVoteNextSession || status.Quorum != 1 || status.YesVotes != 1 || !status.LastVote {
		t.Fatalf("first vote status = %#v", status)
	}
	if status.RemainingMilliseconds < 19000 || status.RemainingMilliseconds > 20000 {
		t.Fatalf("vote remaining = %d", status.RemainingMilliseconds)
	}

	*firstSent = nil
	*secondSent = nil
	if err := s.HandleTCPMessage(secondClient, []byte{protocol.MsgVoteNextSession, 1}); err != nil {
		t.Fatal(err)
	}
	status = readVoteStatus(t, (*firstSent)[0])
	if status.YesVotes != 2 || status.LastVoterSessionID != second.SessionID || !status.LastVote {
		t.Fatalf("second vote status = %#v", status)
	}

	*firstSent = nil
	*secondSent = nil
	if err := s.HandleTCPMessage(secondClient, []byte{protocol.MsgVoteNextSession, 1}); err != nil {
		t.Fatal(err)
	}
	status = readVoteStatus(t, (*firstSent)[0])
	if status.YesVotes != 2 || status.LastVoterSessionID != second.SessionID {
		t.Fatalf("duplicate vote changed state = %#v", status)
	}

	// A different vote type is ignored while the next-session vote is active.
	*firstSent = nil
	*secondSent = nil
	if err := s.HandleTCPMessage(firstClient, []byte{protocol.MsgVoteKick, second.SessionID, 1}); err != nil {
		t.Fatal(err)
	}
	if len(*firstSent) != 0 || len(*secondSent) != 0 || s.currentVote.kind != protocol.MsgVoteNextSession {
		t.Fatal("different vote type replaced the active vote")
	}

	s.currentVote = nil
	if err := s.HandleTCPMessage(firstClient, []byte{protocol.MsgVoteKick, second.SessionID, 1}); err != nil {
		t.Fatal(err)
	}
	status = readVoteStatus(t, (*firstSent)[0])
	if status.Type != protocol.MsgVoteKick || status.TargetSessionID != second.SessionID || status.Quorum != 0 || status.YesVotes != 1 {
		t.Fatalf("kick vote status = %#v", status)
	}
}

func TestVoteExpiryActionsAndTimeout(t *testing.T) {
	s, _, second, firstClient, secondClient, firstSent, secondSent := newGameplayTestServer()
	if err := s.HandleTCPMessage(firstClient, []byte{protocol.MsgVoteNextSession, 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.HandleTCPMessage(secondClient, []byte{protocol.MsgVoteNextSession, 1}); err != nil {
		t.Fatal(err)
	}
	s.currentVote.deadline = time.Now().Add(-time.Millisecond)
	before := s.currentSession
	s.StepVote()
	if s.currentVote != nil || s.currentSession == before {
		t.Fatalf("successful vote did not advance session: vote=%#v session=%d", s.currentVote, s.currentSession)
	}

	// With two connected cars the next-session quorum is one, so one yes vote
	// is not enough and expiry emits the original timeout packet.
	*firstSent = nil
	*secondSent = nil
	if err := s.HandleTCPMessage(firstClient, []byte{protocol.MsgVoteNextSession, 1}); err != nil {
		t.Fatal(err)
	}
	*firstSent = nil
	*secondSent = nil
	s.currentVote.deadline = time.Now().Add(-time.Millisecond)
	s.StepVote()
	if s.currentVote != nil || len(*firstSent) != 1 || len(*secondSent) != 1 {
		t.Fatalf("timeout state or broadcasts = %#v, %d, %d", s.currentVote, len(*firstSent), len(*secondSent))
	}
	for _, packets := range [][][]byte{*firstSent, *secondSent} {
		if len(packets[0]) != 5 || packets[0][0] != protocol.MsgVoteTimeout || packets[0][1] != 0xff {
			t.Fatalf("timeout packet = %x", packets[0])
		}
	}

	// A kick vote uses the target car and the kick quorum.
	if err := s.HandleTCPMessage(firstClient, []byte{protocol.MsgVoteKick, second.SessionID, 1}); err != nil {
		t.Fatal(err)
	}
	s.currentVote.deadline = time.Now().Add(-time.Millisecond)
	s.StepVote()
	if second.GUID != kickedGUIDMarker {
		t.Fatalf("kick target GUID = %q", second.GUID)
	}
}
