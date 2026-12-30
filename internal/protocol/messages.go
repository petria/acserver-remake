package protocol

import "fmt"

const ProtocolVersion uint16 = 0x00CA

const (
	MsgConnectionRequest          = 0x3D
	MsgConnectionAccepted         = 0x41
	MsgVersionMismatch            = 0x42
	MsgConnectionBlacklisted      = 0x3B
	MsgConnectionPasswordRejected = 0x3C
	MsgConnectionServerFull       = 0x45
	MsgAuthDenied                 = 0x6F
	MsgHandshake                  = 0x3E
	MsgChat                       = 0x47
	MsgKick                       = 0x68
	MsgCarUpdate                  = 0x46
	MsgCarReady                   = 0x4C
	MsgSessionRequest             = 0x4F
	MsgLapCompleted               = 0x49
	MsgCarDisconnected            = 0x4D
	MsgRaceOver                   = 0x4B
	MsgSectorSplit                = 0x58
	MsgSetup                      = 0x52
	MsgDRSZones                   = 0x53
	MsgSunAngle                   = 0x54
	MsgDriverList                 = 0x5B
	MsgCarSettings                = 0x70
	MsgWeather                    = 0x78
	MsgWelcome                    = 0x51
	MsgNewSession                 = 0x4A
	MsgPing                       = 0xF9
	MsgTimeSync                   = 0xF8
	MsgLobbyCheck                 = 0xC8
	MsgP2P                        = 0x0D
	MsgMandatoryPit               = 0x0E
	MsgTyreCompound               = 0x50
	MsgDamage                     = 0x56
	MsgRaceStart                  = 0x57
	MsgPickup                     = 0x5A
	MsgVoteNextSession            = 0x64
	MsgVoteRestartSession         = 0x65
	MsgVoteKick                   = 0x66
	MsgVoteTimeout                = 0x67
)

func marshalMessage(id byte, write func(*Writer) error) ([]byte, error) {
	w := NewWriter()
	w.WriteByte(id)
	if err := write(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

// ConnectionRequest is the 0x3D connection request. Pickup controls the
// additional fields read by the pickup-mode connection path.
type ConnectionRequest struct {
	ClientVersion uint16
	GUID          string
	Name          string
	Team          string
	Nation        string
	RequestedCar  string
	Password      string
	Pickup        bool
}

func ReadConnectionRequest(r *Reader, pickup bool) (*ConnectionRequest, error) {
	req := &ConnectionRequest{Pickup: pickup}
	var err error
	if req.ClientVersion, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if req.GUID, err = r.ReadString(); err != nil {
		return nil, err
	}
	if pickup {
		if req.Name, err = r.ReadStringW(); err != nil {
			return nil, err
		}
		if req.Team, err = r.ReadString(); err != nil {
			return nil, err
		}
		if req.Nation, err = r.ReadString(); err != nil {
			return nil, err
		}
		if req.RequestedCar, err = r.ReadString(); err != nil {
			return nil, err
		}
		if req.Password, err = r.ReadString(); err != nil {
			return nil, err
		}
	}
	return req, nil
}

func MarshalConnectionRequest(req *ConnectionRequest) ([]byte, error) {
	return marshalMessage(MsgConnectionRequest, func(w *Writer) error {
		w.WriteUint16(req.ClientVersion)
		if err := w.WriteString(req.GUID); err != nil {
			return err
		}
		if req.Pickup {
			if err := w.WriteStringW(req.Name); err != nil {
				return err
			}
			if err := w.WriteString(req.Team); err != nil {
				return err
			}
			if err := w.WriteString(req.Nation); err != nil {
				return err
			}
			if err := w.WriteString(req.RequestedCar); err != nil {
				return err
			}
			if err := w.WriteString(req.Password); err != nil {
				return err
			}
		}
		return nil
	})
}

// ChatMessage is the 0x47 chat and admin-command path.
type ChatMessage struct {
	SessionID byte
	Text      string
}

func ReadChatMessage(r *Reader) (*ChatMessage, error) {
	msg := &ChatMessage{}
	var err error
	if msg.SessionID, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Text, err = r.ReadStringW(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalChatMessage(msg *ChatMessage) ([]byte, error) {
	return marshalMessage(MsgChat, func(w *Writer) error {
		w.WriteByte(msg.SessionID)
		return w.WriteStringW(msg.Text)
	})
}

// MarshalAuthDenied encodes the original server's authentication rejection.
// The response is a 0x6F message containing one UTF-32 string; the connection
// is closed by the server after this packet is sent.
func MarshalAuthDenied(reason string) ([]byte, error) {
	return marshalMessage(MsgAuthDenied, func(w *Writer) error {
		return w.WriteStringW(reason)
	})
}

func ReadAuthDenied(r *Reader) (string, error) {
	return r.ReadStringW()
}

// MarshalConnectionRejection encodes the one-byte responses used by the
// original server before it closes a rejected TCP connection.
func MarshalConnectionRejection(id byte) ([]byte, error) {
	switch id {
	case MsgConnectionBlacklisted, MsgConnectionPasswordRejected, MsgConnectionServerFull:
		return []byte{id}, nil
	default:
		return nil, fmt.Errorf("protocol: unsupported connection rejection 0x%02X", id)
	}
}

// CarUpdate is the 61-byte body of the direct UDP 0x46 update.
type CarUpdate struct {
	PakSequenceID    byte
	RemoteTimestamp  uint32
	Pos              Vec3f
	Rotation         Vec3f
	Velocity         Vec3f
	TyreAngularSpeed [4]byte
	SteerAngle       byte
	WheelAngle       byte
	EngineRPM        uint16
	Gear             byte
	StatusBytes      uint32
	PerformanceDelta int16
	Gas              byte
	NormalizedPos    float32
}

func ReadCarUpdate(r *Reader) (*CarUpdate, error) {
	msg := &CarUpdate{}
	var err error
	if msg.PakSequenceID, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.RemoteTimestamp, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.Pos, err = r.ReadVec3f(); err != nil {
		return nil, err
	}
	if msg.Rotation, err = r.ReadVec3f(); err != nil {
		return nil, err
	}
	if msg.Velocity, err = r.ReadVec3f(); err != nil {
		return nil, err
	}
	for i := range msg.TyreAngularSpeed {
		if msg.TyreAngularSpeed[i], err = r.ReadByte(); err != nil {
			return nil, err
		}
	}
	if msg.SteerAngle, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.WheelAngle, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.EngineRPM, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if msg.Gear, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.StatusBytes, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.PerformanceDelta, err = r.ReadInt16(); err != nil {
		return nil, err
	}
	if msg.Gas, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.NormalizedPos, err = r.ReadFloat32(); err != nil {
		return nil, err
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalCarUpdate(msg *CarUpdate) ([]byte, error) {
	return marshalMessage(MsgCarUpdate, func(w *Writer) error {
		w.WriteByte(msg.PakSequenceID)
		w.WriteUint32(msg.RemoteTimestamp)
		w.WriteVec3f(msg.Pos)
		w.WriteVec3f(msg.Rotation)
		w.WriteVec3f(msg.Velocity)
		w.WriteBytes(msg.TyreAngularSpeed[:])
		w.WriteByte(msg.SteerAngle)
		w.WriteByte(msg.WheelAngle)
		w.WriteUint16(msg.EngineRPM)
		w.WriteByte(msg.Gear)
		w.WriteUint32(msg.StatusBytes)
		w.WriteInt16(msg.PerformanceDelta)
		w.WriteByte(msg.Gas)
		w.WriteFloat32(msg.NormalizedPos)
		return nil
	})
}

// CarUpdateRelay is the server-to-client 0x46 layout. It includes the sender
// session and ping, adjusts the timestamp for the recipient, and omits the
// client-only normalized-position field.
type CarUpdateRelay struct {
	SessionID        byte
	PakSequenceID    byte
	Timestamp        uint32
	Ping             uint16
	Pos              Vec3f
	Rotation         Vec3f
	Velocity         Vec3f
	TyreAngularSpeed [4]byte
	SteerAngle       byte
	WheelAngle       byte
	EngineRPM        uint16
	Gear             byte
	StatusBytes      uint32
	PerformanceDelta int16
	Gas              byte
}

func MarshalCarUpdateRelay(msg *CarUpdateRelay) ([]byte, error) {
	return marshalMessage(MsgCarUpdate, func(w *Writer) error {
		w.WriteByte(msg.SessionID)
		w.WriteByte(msg.PakSequenceID)
		w.WriteUint32(msg.Timestamp)
		w.WriteUint16(msg.Ping)
		w.WriteVec3f(msg.Pos)
		w.WriteVec3f(msg.Rotation)
		w.WriteVec3f(msg.Velocity)
		w.WriteBytes(msg.TyreAngularSpeed[:])
		w.WriteByte(msg.SteerAngle)
		w.WriteByte(msg.WheelAngle)
		w.WriteUint16(msg.EngineRPM)
		w.WriteByte(msg.Gear)
		w.WriteUint32(msg.StatusBytes)
		w.WriteInt16(msg.PerformanceDelta)
		w.WriteByte(msg.Gas)
		return nil
	})
}

// DriverListEntry is one session-indexed driver name in the 0x5B message.
type DriverListEntry struct {
	SessionID byte
	Name      string
}

type DriverListMessage struct {
	Entries []DriverListEntry
}

func ReadDriverListMessage(r *Reader) (*DriverListMessage, error) {
	count, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	msg := &DriverListMessage{Entries: make([]DriverListEntry, int(count))}
	for i := range msg.Entries {
		entry := &msg.Entries[i]
		if entry.SessionID, err = r.ReadByte(); err != nil {
			return nil, err
		}
		if entry.Name, err = r.ReadStringW(); err != nil {
			return nil, err
		}
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalDriverListMessage(msg *DriverListMessage) ([]byte, error) {
	if len(msg.Entries) > 255 {
		return nil, fmt.Errorf("protocol: too many driver list entries")
	}
	return marshalMessage(MsgDriverList, func(w *Writer) error {
		_ = w.WriteByte(byte(len(msg.Entries)))
		for _, entry := range msg.Entries {
			_ = w.WriteByte(entry.SessionID)
			if err := w.WriteStringW(entry.Name); err != nil {
				return err
			}
		}
		return nil
	})
}

// WeatherMessage is the 0x78 weather and wind payload. Temperatures are
// transmitted as bytes even though the original server calculates them as floats.
type WeatherMessage struct {
	Ambient       byte
	Road          byte
	Graphics      string
	WindSpeed     int16
	WindDirection int16
}

func ReadWeatherMessage(r *Reader) (*WeatherMessage, error) {
	msg := &WeatherMessage{}
	var err error
	if msg.Ambient, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Road, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Graphics, err = r.ReadStringW(); err != nil {
		return nil, err
	}
	if msg.WindSpeed, err = r.ReadInt16(); err != nil {
		return nil, err
	}
	if msg.WindDirection, err = r.ReadInt16(); err != nil {
		return nil, err
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalWeatherMessage(msg *WeatherMessage) ([]byte, error) {
	return marshalMessage(MsgWeather, func(w *Writer) error {
		_ = w.WriteByte(msg.Ambient)
		_ = w.WriteByte(msg.Road)
		if err := w.WriteStringW(msg.Graphics); err != nil {
			return err
		}
		w.WriteInt16(msg.WindSpeed)
		w.WriteInt16(msg.WindDirection)
		return nil
	})
}

// CarSettingsEntry is one session-indexed ballast and restrictor pair in 0x70.
type CarSettingsEntry struct {
	SessionID  byte
	Ballast    float32
	Restrictor float32
}

type CarSettingsMessage struct {
	Entries []CarSettingsEntry
}

func ReadCarSettingsMessage(r *Reader) (*CarSettingsMessage, error) {
	count, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	msg := &CarSettingsMessage{Entries: make([]CarSettingsEntry, int(count))}
	for i := range msg.Entries {
		entry := &msg.Entries[i]
		if entry.SessionID, err = r.ReadByte(); err != nil {
			return nil, err
		}
		if entry.Ballast, err = r.ReadFloat32(); err != nil {
			return nil, err
		}
		if entry.Restrictor, err = r.ReadFloat32(); err != nil {
			return nil, err
		}
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalCarSettingsMessage(msg *CarSettingsMessage) ([]byte, error) {
	if len(msg.Entries) > 255 {
		return nil, fmt.Errorf("protocol: too many car settings entries")
	}
	return marshalMessage(MsgCarSettings, func(w *Writer) error {
		_ = w.WriteByte(byte(len(msg.Entries)))
		for _, entry := range msg.Entries {
			_ = w.WriteByte(entry.SessionID)
			w.WriteFloat32(entry.Ballast)
			w.WriteFloat32(entry.Restrictor)
		}
		return nil
	})
}

// SectorSplitClient is the client-to-server 0x58 layout.
type SectorSplitClient struct {
	SplitIndex byte
	SplitTime  uint32
	Cuts       byte
}

func ReadSectorSplitClient(r *Reader) (*SectorSplitClient, error) {
	msg := &SectorSplitClient{}
	var err error
	if msg.SplitIndex, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.SplitTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.Cuts, err = r.ReadByte(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalSectorSplitClient(msg *SectorSplitClient) ([]byte, error) {
	return marshalMessage(MsgSectorSplit, func(w *Writer) error {
		w.WriteByte(msg.SplitIndex)
		w.WriteUint32(msg.SplitTime)
		w.WriteByte(msg.Cuts)
		return nil
	})
}

// SectorSplitServer is the server-to-client 0x58 layout.
type SectorSplitServer struct {
	SessionID  byte
	SplitIndex byte
	SplitTime  uint32
	Cuts       byte
}

func ReadSectorSplitServer(r *Reader) (*SectorSplitServer, error) {
	msg := &SectorSplitServer{}
	var err error
	if msg.SessionID, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.SplitIndex, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.SplitTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.Cuts, err = r.ReadByte(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalSectorSplitServer(msg *SectorSplitServer) ([]byte, error) {
	return marshalMessage(MsgSectorSplit, func(w *Writer) error {
		w.WriteByte(msg.SessionID)
		w.WriteByte(msg.SplitIndex)
		w.WriteUint32(msg.SplitTime)
		w.WriteByte(msg.Cuts)
		return nil
	})
}

// LapResultEntry is one entry in the server-to-client 0x49 layout.
type LapResultEntry struct {
	SessionID byte
	EntryU32  uint32
	EntryU16  uint16
	EntryFlag byte
}

// LapCompletedServer describes the server-to-client 0x49 layout. Count is
// written as received; the x64 reader has a separate local-count loop quirk.
type LapCompletedServer struct {
	SessionID     byte
	LapTime       uint32
	Cuts          byte
	Count         byte
	Entries       []LapResultEntry
	TrailingFloat float32
}

func readLapCompletedServer(r *Reader, localCarCount int) (*LapCompletedServer, error) {
	msg := &LapCompletedServer{}
	var err error
	if msg.SessionID, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.LapTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.Cuts, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Count, err = r.ReadByte(); err != nil {
		return nil, err
	}
	count := int(msg.Count)
	if localCarCount >= 0 {
		count = localCarCount + 1
	}
	if count < 0 || count > MaxPacketSize/8 {
		return nil, fmt.Errorf("protocol: invalid lap result entry count %d", count)
	}
	msg.Entries = make([]LapResultEntry, count)
	for i := range msg.Entries {
		entry := &msg.Entries[i]
		if entry.SessionID, err = r.ReadByte(); err != nil {
			return nil, err
		}
		if entry.EntryU32, err = r.ReadUint32(); err != nil {
			return nil, err
		}
		if entry.EntryU16, err = r.ReadUint16(); err != nil {
			return nil, err
		}
		if entry.EntryFlag, err = r.ReadByte(); err != nil {
			return nil, err
		}
	}
	if msg.TrailingFloat, err = r.ReadFloat32(); err != nil {
		return nil, err
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

// ReadLapCompletedServer uses the count byte in the packet.
func ReadLapCompletedServer(r *Reader) (*LapCompletedServer, error) {
	return readLapCompletedServer(r, -1)
}

// ReadLapCompletedServerWithLocalCarCount reproduces the inspected x64 loop
// bound of localCarCount+1 while still consuming the received count byte.
func ReadLapCompletedServerWithLocalCarCount(r *Reader, localCarCount int) (*LapCompletedServer, error) {
	return readLapCompletedServer(r, localCarCount)
}

func MarshalLapCompletedServer(msg *LapCompletedServer) ([]byte, error) {
	if len(msg.Entries) > 255 {
		return nil, fmt.Errorf("protocol: too many lap result entries")
	}
	return marshalMessage(MsgLapCompleted, func(w *Writer) error {
		w.WriteByte(msg.SessionID)
		w.WriteUint32(msg.LapTime)
		w.WriteByte(msg.Cuts)
		w.WriteByte(msg.Count)
		for _, entry := range msg.Entries {
			w.WriteByte(entry.SessionID)
			w.WriteUint32(entry.EntryU32)
			w.WriteUint16(entry.EntryU16)
			w.WriteByte(entry.EntryFlag)
		}
		w.WriteFloat32(msg.TrailingFloat)
		return nil
	})
}

// RaceOverEntry is one entry in the server-to-client 0x4B layout.
type RaceOverEntry struct {
	SessionID byte
	EntryU32  uint32
	EntryU16  uint16
}

// RaceOverServer has no count byte. The caller must supply the entry count
// when reading because the inspected client uses its local car vector length.
type RaceOverServer struct {
	Entries      []RaceOverEntry
	TrailingFlag byte
}

func ReadRaceOverServer(r *Reader, entryCount int) (*RaceOverServer, error) {
	if entryCount < 0 || entryCount > MaxPacketSize/7 {
		return nil, fmt.Errorf("protocol: invalid race-over entry count %d", entryCount)
	}
	msg := &RaceOverServer{Entries: make([]RaceOverEntry, entryCount)}
	var err error
	for i := range msg.Entries {
		entry := &msg.Entries[i]
		if entry.SessionID, err = r.ReadByte(); err != nil {
			return nil, err
		}
		if entry.EntryU32, err = r.ReadUint32(); err != nil {
			return nil, err
		}
		if entry.EntryU16, err = r.ReadUint16(); err != nil {
			return nil, err
		}
	}
	if msg.TrailingFlag, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalRaceOverServer(msg *RaceOverServer) ([]byte, error) {
	return marshalMessage(MsgRaceOver, func(w *Writer) error {
		for _, entry := range msg.Entries {
			w.WriteByte(entry.SessionID)
			w.WriteUint32(entry.EntryU32)
			w.WriteUint16(entry.EntryU16)
		}
		w.WriteByte(msg.TrailingFlag)
		return nil
	})
}

// SetupEntry and SetupMessage implement the 0x52 setup layout.
type SetupEntry struct {
	Name  string
	Value float32
}

type SetupMessage struct {
	IsFixed byte
	Entries []SetupEntry
}

func ReadSetupMessage(r *Reader) (*SetupMessage, error) {
	msg := &SetupMessage{}
	var err error
	if msg.IsFixed, err = r.ReadByte(); err != nil {
		return nil, err
	}
	count, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	msg.Entries = make([]SetupEntry, int(count))
	for i := range msg.Entries {
		if msg.Entries[i].Name, err = r.ReadString(); err != nil {
			return nil, err
		}
		if msg.Entries[i].Value, err = r.ReadFloat32(); err != nil {
			return nil, err
		}
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalSetupMessage(msg *SetupMessage) ([]byte, error) {
	if len(msg.Entries) > 255 {
		return nil, fmt.Errorf("protocol: too many setup entries")
	}
	return marshalMessage(MsgSetup, func(w *Writer) error {
		w.WriteByte(msg.IsFixed)
		w.WriteByte(byte(len(msg.Entries)))
		for _, entry := range msg.Entries {
			if err := w.WriteString(entry.Name); err != nil {
				return err
			}
			w.WriteFloat32(entry.Value)
		}
		return nil
	})
}

// DRSZone is the two-float wire representation recovered from 0x53.
type DRSZone struct {
	First  float32
	Second float32
}

type DRSMessage struct {
	Zones []DRSZone
}

func ReadDRSMessage(r *Reader) (*DRSMessage, error) {
	count, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	msg := &DRSMessage{Zones: make([]DRSZone, int(count))}
	for i := range msg.Zones {
		if msg.Zones[i].First, err = r.ReadFloat32(); err != nil {
			return nil, err
		}
		if msg.Zones[i].Second, err = r.ReadFloat32(); err != nil {
			return nil, err
		}
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalDRSMessage(msg *DRSMessage) ([]byte, error) {
	if len(msg.Zones) > 255 {
		return nil, fmt.Errorf("protocol: too many DRS zones")
	}
	return marshalMessage(MsgDRSZones, func(w *Writer) error {
		w.WriteByte(byte(len(msg.Zones)))
		for _, zone := range msg.Zones {
			w.WriteFloat32(zone.First)
			w.WriteFloat32(zone.Second)
		}
		return nil
	})
}

// SunAngleMessage implements the observed 0x54 float32 payload.
type SunAngleMessage struct {
	Angle float32
}

func ReadSunAngleMessage(r *Reader) (*SunAngleMessage, error) {
	angle, err := r.ReadFloat32()
	if err != nil {
		return nil, err
	}
	return &SunAngleMessage{Angle: angle}, nil
}

func MarshalSunAngleMessage(msg *SunAngleMessage) ([]byte, error) {
	return marshalMessage(MsgSunAngle, func(w *Writer) error {
		w.WriteFloat32(msg.Angle)
		return nil
	})
}

// WelcomeMessage implements the observed 0x51 type and bigStringW sequence.
type WelcomeMessage struct {
	Type byte
	Text string
}

func ReadWelcomeMessage(r *Reader) (*WelcomeMessage, error) {
	msg := &WelcomeMessage{}
	var err error
	if msg.Type, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Text, err = r.ReadBigStringW(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalWelcomeMessage(msg *WelcomeMessage) ([]byte, error) {
	return marshalMessage(MsgWelcome, func(w *Writer) error {
		w.WriteByte(msg.Type)
		return w.WriteBigStringW(msg.Text)
	})
}

// SessionInfo implements the common 0x4A prefix and the two inspected paths.
// Handshake selects the one-byte path; otherwise Grid contains the exact grid
// bytes to write. GridCount is required when decoding the non-handshake path.
type SessionInfo struct {
	Name           string
	Index          byte
	Type           byte
	Time           uint16
	Laps           uint16
	DynamicGrip    float32
	Handshake      bool
	HandshakeValue byte
	Grid           []byte
	TimeDelta      int64
}

func ReadSessionInfo(r *Reader, handshake bool, gridCount int) (*SessionInfo, error) {
	if !handshake && (gridCount < 0 || gridCount > MaxPacketSize) {
		return nil, fmt.Errorf("protocol: invalid grid count %d", gridCount)
	}
	msg := &SessionInfo{Handshake: handshake}
	var err error
	if msg.Name, err = r.ReadString(); err != nil {
		return nil, err
	}
	if msg.Index, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Type, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Time, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if msg.Laps, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if msg.DynamicGrip, err = r.ReadFloat32(); err != nil {
		return nil, err
	}
	if handshake {
		if msg.HandshakeValue, err = r.ReadByte(); err != nil {
			return nil, err
		}
	} else {
		msg.Grid = make([]byte, gridCount)
		for i := range msg.Grid {
			if msg.Grid[i], err = r.ReadByte(); err != nil {
				return nil, err
			}
		}
	}
	if msg.TimeDelta, err = r.ReadInt64(); err != nil {
		return nil, err
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalSessionInfo(msg *SessionInfo) ([]byte, error) {
	return marshalMessage(MsgNewSession, func(w *Writer) error {
		if err := w.WriteString(msg.Name); err != nil {
			return err
		}
		w.WriteByte(msg.Index)
		w.WriteByte(msg.Type)
		w.WriteUint16(msg.Time)
		w.WriteUint16(msg.Laps)
		w.WriteFloat32(msg.DynamicGrip)
		if msg.Handshake {
			w.WriteByte(msg.HandshakeValue)
		} else {
			w.WriteBytes(msg.Grid)
		}
		w.WriteInt64(msg.TimeDelta)
		return nil
	})
}

// PingMessage is the outbound F9 time and current-ping payload.
type PingMessage struct {
	Time        uint32
	CurrentPing uint16
}

func ReadPingMessage(r *Reader) (*PingMessage, error) {
	msg := &PingMessage{}
	var err error
	if msg.Time, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.CurrentPing, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalPingMessage(msg *PingMessage) ([]byte, error) {
	return marshalMessage(MsgPing, func(w *Writer) error {
		w.WriteUint32(msg.Time)
		w.WriteUint16(msg.CurrentPing)
		return nil
	})
}

// TimeSyncMessage is the F8 response containing the echoed server timestamp
// and the client's local timestamp.
type TimeSyncMessage struct {
	ServerTime uint32
	ClientTime uint32
}

func ReadTimeSyncMessage(r *Reader) (*TimeSyncMessage, error) {
	msg := &TimeSyncMessage{}
	var err error
	if msg.ServerTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.ClientTime, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalTimeSyncMessage(msg *TimeSyncMessage) ([]byte, error) {
	return marshalMessage(MsgTimeSync, func(w *Writer) error {
		w.WriteUint32(msg.ServerTime)
		w.WriteUint32(msg.ClientTime)
		return nil
	})
}

// LobbyCheckResponse is the 0xC8 discovery response containing the HTTP port.
type LobbyCheckResponse struct {
	HTTPPort uint16
}

func ReadLobbyCheckResponse(r *Reader) (*LobbyCheckResponse, error) {
	port, err := r.ReadUint16()
	if err != nil {
		return nil, err
	}
	return &LobbyCheckResponse{HTTPPort: port}, nil
}

func MarshalLobbyCheckResponse(httpPort uint16) ([]byte, error) {
	return marshalMessage(MsgLobbyCheck, func(w *Writer) error {
		w.WriteUint16(httpPort)
		return nil
	})
}

// PingRequest is the separate incoming F9 path that reads a uint64 token.
type PingRequest struct {
	Token uint64
}

func ReadPingRequest(r *Reader) (*PingRequest, error) {
	token, err := r.ReadUint64()
	if err != nil {
		return nil, err
	}
	return &PingRequest{Token: token}, nil
}

// P2PMessage implements the server-side 0x0D count and control bytes.
type P2PMessage struct {
	Count   uint16
	Control byte
}

func ReadP2PMessage(r *Reader) (*P2PMessage, error) {
	msg := &P2PMessage{}
	var err error
	if msg.Count, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if msg.Control, err = r.ReadByte(); err != nil {
		return nil, err
	}
	return msg, nil
}

func MarshalP2PMessage(msg *P2PMessage) ([]byte, error) {
	return marshalMessage(MsgP2P, func(w *Writer) error {
		w.WriteUint16(msg.Count)
		w.WriteByte(msg.Control)
		return nil
	})
}

// MarshalP2PServerMessage adds the session identifier used by server-to-client
// P2P messages. Client-to-server P2P messages omit that identifier.
func MarshalP2PServerMessage(sessionID byte, msg *P2PMessage) ([]byte, error) {
	return marshalMessage(MsgP2P, func(w *Writer) error {
		w.WriteByte(sessionID)
		w.WriteUint16(msg.Count)
		w.WriteByte(msg.Control)
		return nil
	})
}

// PickupMessage is the 0x5A announcement sent when a new pickup driver is
// added. Both strings use the raw byte-string encoding.
type PickupMessage struct {
	SessionID  byte
	DriverName string
	Nation     string
}

func MarshalPickupMessage(msg *PickupMessage) ([]byte, error) {
	return marshalMessage(MsgPickup, func(w *Writer) error {
		_ = w.WriteByte(msg.SessionID)
		if err := w.WriteString(msg.DriverName); err != nil {
			return err
		}
		return w.WriteString(msg.Nation)
	})
}

// RaceStartMessage is the 0x57 UDP timing packet. Both timestamps are
// milliseconds on the server clock, adjusted by the recipient's clock offset.
type RaceStartMessage struct {
	SessionStart int32
	Now          uint32
	Ping         uint16
}

func MarshalRaceStartMessage(msg *RaceStartMessage) ([]byte, error) {
	return marshalMessage(MsgRaceStart, func(w *Writer) error {
		w.WriteInt32(msg.SessionStart)
		w.WriteUint32(msg.Now)
		w.WriteUint16(msg.Ping)
		return nil
	})
}

func ReadRaceStartMessage(r *Reader) (*RaceStartMessage, error) {
	msg := &RaceStartMessage{}
	var err error
	if msg.SessionStart, err = r.ReadInt32(); err != nil {
		return nil, err
	}
	if msg.Now, err = r.ReadUint32(); err != nil {
		return nil, err
	}
	if msg.Ping, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	return msg, nil
}

// MandatoryPitMessage implements the observed 0x0E state byte.
type MandatoryPitMessage struct {
	State byte
}

func ReadMandatoryPitMessage(r *Reader) (*MandatoryPitMessage, error) {
	state, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	return &MandatoryPitMessage{State: state}, nil
}

func MarshalMandatoryPitMessage(msg *MandatoryPitMessage) ([]byte, error) {
	return marshalMessage(MsgMandatoryPit, func(w *Writer) error {
		w.WriteByte(msg.State)
		return nil
	})
}

// MarshalMandatoryPitServerMessage adds the session identifier used by the
// server-to-client 0x0E initial-state message.
func MarshalMandatoryPitServerMessage(sessionID byte, msg *MandatoryPitMessage) ([]byte, error) {
	return marshalMessage(MsgMandatoryPit, func(w *Writer) error {
		_ = w.WriteByte(sessionID)
		return w.WriteByte(msg.State)
	})
}

// TyreCompoundMessage implements the observed 0x50 raw string payload.
type TyreCompoundMessage struct {
	Compound string
}

func ReadTyreCompoundMessage(r *Reader) (*TyreCompoundMessage, error) {
	compound, err := r.ReadString()
	if err != nil {
		return nil, err
	}
	return &TyreCompoundMessage{Compound: compound}, nil
}

func MarshalTyreCompoundMessage(msg *TyreCompoundMessage) ([]byte, error) {
	return marshalMessage(MsgTyreCompound, func(w *Writer) error {
		return w.WriteString(msg.Compound)
	})
}

// MarshalTyreCompoundServerMessage adds the sender session ID used by the
// server-to-client tyre broadcast.
func MarshalTyreCompoundServerMessage(sessionID byte, msg *TyreCompoundMessage) ([]byte, error) {
	return marshalMessage(MsgTyreCompound, func(w *Writer) error {
		_ = w.WriteByte(sessionID)
		return w.WriteString(msg.Compound)
	})
}
