package protocol

import "fmt"

// LapCompletedClient is the client-to-server 0x49 payload. The final byte is
// present on the wire but is ignored by the original server.
type LapCompletedClient struct {
	Timestamp uint32
	LapTime   uint32
	Sectors   []uint32
	Cuts      byte
	Final     byte
}

func ReadLapCompletedClient(r *Reader) (*LapCompletedClient, error) {
	msg := &LapCompletedClient{}
	var err error
	if msg.Timestamp, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.LapTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	count, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	if int(count) > MaxPacketSize/4 {
		return nil, fmt.Errorf("protocol: invalid lap sector count %d", count)
	}
	msg.Sectors = make([]uint32, int(count))
	for i := range msg.Sectors {
		if msg.Sectors[i], err = r.ReadUint32(); err != nil {
			return nil, err
		}
	}
	if msg.Cuts, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Final, err = r.ReadByte(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalLapCompletedClient(msg *LapCompletedClient) ([]byte, error) {
	if len(msg.Sectors) > 255 {
		return nil, fmt.Errorf("protocol: too many lap sectors")
	}
	return marshalMessage(MsgLapCompleted, func(w *Writer) error {
		w.WriteUint32(msg.Timestamp)
		w.WriteUint32(msg.LapTime)
		_ = w.WriteByte(byte(len(msg.Sectors)))
		for _, sector := range msg.Sectors {
			w.WriteUint32(sector)
		}
		_ = w.WriteByte(msg.Cuts)
		_ = w.WriteByte(msg.Final)
		return nil
	})
}

// DamageMessage is the client-to-server 0x56 payload. The server adds the
// sender session ID when it relays the five damage values to other clients.
type DamageMessage struct {
	Values [5]float32
}

func ReadDamageMessage(r *Reader) (*DamageMessage, error) {
	msg := &DamageMessage{}
	for i := range msg.Values {
		value, err := r.ReadFloat32()
		if err != nil {
			return nil, err
		}
		msg.Values[i] = value
	}
	return msg, nil
}

func MarshalDamageClientMessage(msg *DamageMessage) ([]byte, error) {
	return marshalMessage(MsgDamage, func(w *Writer) error {
		for _, value := range msg.Values {
			w.WriteFloat32(value)
		}
		return nil
	})
}

func MarshalDamageServerMessage(sessionID byte, msg *DamageMessage) ([]byte, error) {
	return marshalMessage(MsgDamage, func(w *Writer) error {
		_ = w.WriteByte(sessionID)
		for _, value := range msg.Values {
			w.WriteFloat32(value)
		}
		return nil
	})
}

// VoteMessage is the client-to-server vote payload. Kick votes include a
// target session ID; next-session and restart votes contain only the vote.
type VoteMessage struct {
	Type            byte
	TargetSessionID byte
	Vote            bool
}

func validVoteType(voteType byte) bool {
	return voteType == MsgVoteNextSession || voteType == MsgVoteRestartSession || voteType == MsgVoteKick
}

func ReadVoteMessage(r *Reader, voteType byte) (*VoteMessage, error) {
	if !validVoteType(voteType) {
		return nil, fmt.Errorf("protocol: unknown vote type 0x%02X", voteType)
	}
	msg := &VoteMessage{Type: voteType}
	var err error
	if voteType == MsgVoteKick {
		if msg.TargetSessionID, err = r.ReadByte(); err != nil {
			return nil, err
		}
	}
	value, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	msg.Vote = value != 0
	return msg, nil
}

func MarshalVoteMessage(msg *VoteMessage) ([]byte, error) {
	if !validVoteType(msg.Type) {
		return nil, fmt.Errorf("protocol: unknown vote type 0x%02X", msg.Type)
	}
	return marshalMessage(msg.Type, func(w *Writer) error {
		if msg.Type == MsgVoteKick {
			_ = w.WriteByte(msg.TargetSessionID)
		}
		if msg.Vote {
			_ = w.WriteByte(1)
		} else {
			_ = w.WriteByte(0)
		}
		return nil
	})
}

// VoteStatus is the ten-byte server-to-client vote update.
type VoteStatus struct {
	Type                  byte
	TargetSessionID       byte
	Quorum                byte
	YesVotes              byte
	RemainingMilliseconds uint32
	LastVoterSessionID    byte
	LastVote              bool
}

func ReadVoteStatusMessage(r *Reader, voteType byte) (*VoteStatus, error) {
	if !validVoteType(voteType) {
		return nil, fmt.Errorf("protocol: unknown vote type 0x%02X", voteType)
	}
	msg := &VoteStatus{Type: voteType}
	var err error
	if msg.TargetSessionID, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Quorum, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.YesVotes, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.RemainingMilliseconds, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.LastVoterSessionID, err = r.ReadByte(); err != nil {
		return nil, err
	}
	value, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	msg.LastVote = value != 0
	return msg, nil
}

func MarshalVoteStatus(msg *VoteStatus) ([]byte, error) {
	if !validVoteType(msg.Type) {
		return nil, fmt.Errorf("protocol: unknown vote type 0x%02X", msg.Type)
	}
	return marshalMessage(msg.Type, func(w *Writer) error {
		_ = w.WriteByte(msg.TargetSessionID)
		_ = w.WriteByte(msg.Quorum)
		_ = w.WriteByte(msg.YesVotes)
		w.WriteUint32(msg.RemainingMilliseconds)
		_ = w.WriteByte(msg.LastVoterSessionID)
		if msg.LastVote {
			_ = w.WriteByte(1)
		} else {
			_ = w.WriteByte(0)
		}
		return nil
	})
}

func MarshalVoteTimeout(remainingMilliseconds uint32) ([]byte, error) {
	return marshalMessage(MsgVoteTimeout, func(w *Writer) error {
		w.WriteUint32(remainingMilliseconds)
		return nil
	})
}
