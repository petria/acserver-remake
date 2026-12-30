package protocol

// HandshakeSession is one session descriptor in the 0x3E handshake.
type HandshakeSession struct {
	Type byte
	Laps uint16
	Time uint16
}

// HandshakeCurrentSession is the current-session descriptor in 0x3E.
type HandshakeCurrentSession struct {
	Name  string
	Index byte
	Type  byte
	Time  uint16
	Laps  uint16
}

// HandshakeMessage is the server-to-client 0x3E payload. Boolean fields are
// kept as bytes because ACP uses one byte for each flag on the wire.
type HandshakeMessage struct {
	ServerName             string
	UDPPort                uint16
	RefreshRateHz          byte
	TrackName              string
	TrackConfig            string
	CarModel               string
	CarSkin                string
	SunAngle               float32
	AllowedTyresOutCount   int16
	AllowTyreBlankets      byte
	TractionControlAllowed byte
	ABSAllowed             byte
	StabilityAllowed       byte
	AutoClutchAllowed      byte
	JumpStartPenaltyMode   byte
	MechanicalDamageRate   float32
	FuelConsumptionRate    float32
	TyreConsumptionRate    float32
	IsVirtualMirrorForced  byte
	MaxContactsPerKm       byte
	RaceOverTime           uint32
	ResultScreenTime       uint32
	HasExtraLap            byte
	IsGasPenaltyDisabled   byte
	PitWindowStart         int16
	PitWindowEnd           int16
	InvertedGridPositions  int16
	SessionID              byte
	Sessions               []HandshakeSession
	CurrentSession         HandshakeCurrentSession
	TrackGrip              float32
	SpawnPosition          byte
	SessionTime            int64
	ChecksumPaths          []string
	LegalTyres             string
	RandomSeed             uint32
	CurrentTime            uint32
}

// ReadHandshakeMessage decodes a complete 0x3E body and rejects trailing data.
func ReadHandshakeMessage(r *Reader) (*HandshakeMessage, error) {
	msg := &HandshakeMessage{}
	var err error
	if msg.ServerName, err = r.ReadStringW(); err != nil {
		return nil, err
	}
	if msg.UDPPort, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if msg.RefreshRateHz, err = r.ReadByte(); err != nil {
		return nil, err
	}
	for _, destination := range []*string{&msg.TrackName, &msg.TrackConfig, &msg.CarModel, &msg.CarSkin} {
		if *destination, err = r.ReadString(); err != nil {
			return nil, err
		}
	}
	if msg.SunAngle, err = r.ReadFloat32(); err != nil {
		return nil, err
	}
	if msg.AllowedTyresOutCount, err = r.ReadInt16(); err != nil {
		return nil, err
	}
	for _, destination := range []*byte{
		&msg.AllowTyreBlankets, &msg.TractionControlAllowed, &msg.ABSAllowed,
		&msg.StabilityAllowed, &msg.AutoClutchAllowed, &msg.JumpStartPenaltyMode,
	} {
		if *destination, err = r.ReadByte(); err != nil {
			return nil, err
		}
	}
	for _, destination := range []*float32{&msg.MechanicalDamageRate, &msg.FuelConsumptionRate, &msg.TyreConsumptionRate} {
		if *destination, err = r.ReadFloat32(); err != nil {
			return nil, err
		}
	}
	if msg.IsVirtualMirrorForced, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.MaxContactsPerKm, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.RaceOverTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.ResultScreenTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	for _, destination := range []*byte{&msg.HasExtraLap, &msg.IsGasPenaltyDisabled} {
		if *destination, err = r.ReadByte(); err != nil {
			return nil, err
		}
	}
	for _, destination := range []*int16{&msg.PitWindowStart, &msg.PitWindowEnd, &msg.InvertedGridPositions} {
		if *destination, err = r.ReadInt16(); err != nil {
			return nil, err
		}
	}
	if msg.SessionID, err = r.ReadByte(); err != nil {
		return nil, err
	}
	sessionCount, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	msg.Sessions = make([]HandshakeSession, int(sessionCount))
	for i := range msg.Sessions {
		session := &msg.Sessions[i]
		if session.Type, err = r.ReadByte(); err != nil {
			return nil, err
		}
		if session.Laps, err = r.ReadUint16(); err != nil {
			return nil, err
		}
		if session.Time, err = r.ReadUint16(); err != nil {
			return nil, err
		}
	}
	current := &msg.CurrentSession
	if current.Name, err = r.ReadString(); err != nil {
		return nil, err
	}
	if current.Index, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if current.Type, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if current.Time, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if current.Laps, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if msg.TrackGrip, err = r.ReadFloat32(); err != nil {
		return nil, err
	}
	if msg.SpawnPosition, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.SessionTime, err = r.ReadInt64(); err != nil {
		return nil, err
	}
	checksumCount, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	msg.ChecksumPaths = make([]string, int(checksumCount))
	for i := range msg.ChecksumPaths {
		if msg.ChecksumPaths[i], err = r.ReadString(); err != nil {
			return nil, err
		}
	}
	if msg.LegalTyres, err = r.ReadString(); err != nil {
		return nil, err
	}
	if msg.RandomSeed, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.CurrentTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}
