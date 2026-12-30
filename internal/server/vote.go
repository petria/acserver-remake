package server

import (
	"context"
	"time"

	"acserver/internal/protocol"
)

type voteState struct {
	kind      byte
	target    *Car
	votes     map[*Car]bool
	deadline  time.Time
	lastVoter *Car
	lastVote  bool
}

func (s *Server) findCarBySessionIDLocked(sessionID byte) *Car {
	for _, car := range s.cars {
		if car.SessionID == sessionID {
			return car
		}
	}
	return nil
}

func (s *Server) voteDurationLocked() time.Duration {
	duration := time.Duration(s.cfg.VoteDuration) * time.Second
	if duration <= 0 {
		duration = 10 * time.Second
	}
	return duration
}

// voteCountsLocked returns the original quorum and the number of yes votes.
// Kick quorum excludes the voter, while the other votes use all connected cars.
func (s *Server) voteCountsLocked(vote *voteState) (int, int) {
	connected := 0
	for _, car := range s.cars {
		if car.Connected {
			connected++
		}
	}
	quorum := 0
	if vote.kind == protocol.MsgVoteKick {
		quorum = int(float32(connected-1) * float32(s.cfg.KickQuorum) / 100)
	} else {
		quorum = int(float32(connected) * float32(s.cfg.VotingQuorum) / 100)
	}
	yesVotes := 0
	for _, vote := range vote.votes {
		if vote {
			yesVotes++
		}
	}
	return quorum, yesVotes
}

func (s *Server) voteStatusLocked(vote *voteState, now time.Time) protocol.VoteStatus {
	quorum, yesVotes := s.voteCountsLocked(vote)
	status := protocol.VoteStatus{
		Type:                  vote.kind,
		Quorum:                byte(quorum),
		YesVotes:              byte(yesVotes),
		RemainingMilliseconds: uint32(vote.deadline.Sub(now).Milliseconds()),
		LastVote:              vote.lastVote,
	}
	if vote.target != nil {
		status.TargetSessionID = vote.target.SessionID
	}
	if vote.lastVoter != nil {
		status.LastVoterSessionID = vote.lastVoter.SessionID
	}
	return status
}

// setVote creates or updates the single active vote. A different vote type is
// ignored while a vote is active, matching the original server's behavior.
func (s *Server) setVote(client *TCPClient, msg *protocol.VoteMessage) error {
	if client == nil || client.Car == nil {
		return ErrNotConnected
	}
	now := s.currentTime()
	s.mu.Lock()
	if s.currentVote != nil && s.currentVote.kind != msg.Type {
		s.mu.Unlock()
		return nil
	}
	if s.currentVote == nil {
		var target *Car
		if msg.Type == protocol.MsgVoteKick {
			target = s.findCarBySessionIDLocked(msg.TargetSessionID)
			if target == nil {
				s.mu.Unlock()
				return nil
			}
		}
		s.currentVote = &voteState{
			kind:     msg.Type,
			target:   target,
			votes:    make(map[*Car]bool),
			deadline: now.Add(s.voteDurationLocked()),
		}
	}
	vote := s.currentVote
	if previous, exists := vote.votes[client.Car]; !exists || previous != msg.Vote {
		vote.votes[client.Car] = msg.Vote
		vote.lastVoter = client.Car
		vote.lastVote = msg.Vote
	}
	status := s.voteStatusLocked(vote, now)
	s.mu.Unlock()
	packet, err := protocol.MarshalVoteStatus(&status)
	if err != nil {
		return err
	}
	s.broadcastHandshakeTCP(packet, nil)
	return nil
}

// StepVote completes an expired vote. A strict yes-vote majority above the
// configured quorum performs the action; otherwise the original timeout packet
// is broadcast with the signed remaining milliseconds cast to uint32.
func (s *Server) StepVote() {
	now := s.currentTime()
	s.mu.Lock()
	vote := s.currentVote
	if vote == nil || !now.After(vote.deadline) {
		s.mu.Unlock()
		return
	}
	quorum, yesVotes := s.voteCountsLocked(vote)
	remaining := uint32(vote.deadline.Sub(now).Milliseconds())
	kind := vote.kind
	target := vote.target
	s.mu.Unlock()

	if yesVotes > quorum {
		switch kind {
		case protocol.MsgVoteNextSession:
			s.NextSession()
		case protocol.MsgVoteRestartSession:
			s.RestartSession()
		case protocol.MsgVoteKick:
			if target != nil {
				if err := s.kickCar(target); err != nil {
					s.logError("vote kick", err)
				}
			}
		}
		s.mu.Lock()
		s.currentVote = nil
		s.mu.Unlock()
		return
	}
	packet, err := protocol.MarshalVoteTimeout(remaining)
	if err != nil {
		s.logError("vote timeout", err)
		return
	}
	s.broadcastHandshakeTCP(packet, nil)
	s.mu.Lock()
	s.currentVote = nil
	s.mu.Unlock()
}

// RunVoteLoop services vote deadlines even when no game packets are arriving.
func (s *Server) RunVoteLoop(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.StepVote()
		}
	}
}
