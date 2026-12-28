package protocol

import "testing"

func mustPacketBytes(data []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return data
}

func TestMessageReadersRejectEveryTruncation(t *testing.T) {
	connection := mustPacketBytes(MarshalConnectionRequest(&ConnectionRequest{ClientVersion: ProtocolVersion, GUID: "guid"}))
	pickup := mustPacketBytes(MarshalConnectionRequest(&ConnectionRequest{
		ClientVersion: ProtocolVersion,
		GUID:          "guid",
		Name:          "Driver",
		Team:          "Team",
		Nation:        "FIN",
		RequestedCar:  "car",
		Password:      "password",
		Pickup:        true,
	}))
	carUpdate := mustPacketBytes(MarshalCarUpdate(&CarUpdate{PakSequenceID: 1}))
	chat := mustPacketBytes(MarshalChatMessage(&ChatMessage{SessionID: 1, Text: "hello"}))
	drivers := mustPacketBytes(MarshalDriverListMessage(&DriverListMessage{Entries: []DriverListEntry{{SessionID: 1, Name: "Driver"}}}))
	weather := mustPacketBytes(MarshalWeatherMessage(&WeatherMessage{Ambient: 1, Road: 2, Graphics: "clear", WindSpeed: 3, WindDirection: 4}))
	settings := mustPacketBytes(MarshalCarSettingsMessage(&CarSettingsMessage{Entries: []CarSettingsEntry{{SessionID: 1, Ballast: 2, Restrictor: 3}}}))
	sectorClient := mustPacketBytes(MarshalSectorSplitClient(&SectorSplitClient{SplitIndex: 1, SplitTime: 2, Cuts: 3}))
	sectorServer := mustPacketBytes(MarshalSectorSplitServer(&SectorSplitServer{SessionID: 1, SplitIndex: 2, SplitTime: 3, Cuts: 4}))
	lap := mustPacketBytes(MarshalLapCompletedServer(&LapCompletedServer{SessionID: 1, LapTime: 2, Cuts: 3, Count: 1, Entries: []LapResultEntry{{SessionID: 1, EntryU32: 4, EntryU16: 5, EntryFlag: 6}}, TrailingFloat: 7}))
	raceOver := mustPacketBytes(MarshalRaceOverServer(&RaceOverServer{Entries: []RaceOverEntry{{SessionID: 1, EntryU32: 2, EntryU16: 3}}, TrailingFlag: 4}))
	setup := mustPacketBytes(MarshalSetupMessage(&SetupMessage{IsFixed: 1, Entries: []SetupEntry{{Name: "fuel", Value: 2}}}))
	drs := mustPacketBytes(MarshalDRSMessage(&DRSMessage{Zones: []DRSZone{{First: 1, Second: 2}}}))
	sun := mustPacketBytes(MarshalSunAngleMessage(&SunAngleMessage{Angle: 1}))
	welcome := mustPacketBytes(MarshalWelcomeMessage(&WelcomeMessage{Type: 1, Text: "welcome"}))
	session := mustPacketBytes(MarshalSessionInfo(&SessionInfo{Name: "Practice", Index: 1, Type: 1, Time: 10, Laps: 2, DynamicGrip: 1, Grid: []byte{1}, TimeDelta: 3}))
	handshakeSession := mustPacketBytes(MarshalSessionInfo(&SessionInfo{Name: "Practice", Index: 1, Type: 1, Time: 10, Laps: 2, DynamicGrip: 1, Handshake: true, HandshakeValue: 2, TimeDelta: 3}))
	ping := mustPacketBytes(MarshalPingMessage(&PingMessage{Time: 1, CurrentPing: 2}))
	sync := mustPacketBytes(MarshalTimeSyncMessage(&TimeSyncMessage{ServerTime: 1, ClientTime: 2}))
	lobby := mustPacketBytes(MarshalLobbyCheckResponse(18081))
	pingRequest := append([]byte{MsgPing}, make([]byte, 8)...)
	p2p := mustPacketBytes(MarshalP2PMessage(&P2PMessage{Count: 1, Control: 2}))
	pit := mustPacketBytes(MarshalMandatoryPitMessage(&MandatoryPitMessage{State: 1}))
	tyre := mustPacketBytes(MarshalTyreCompoundMessage(&TyreCompoundMessage{Compound: "SOFT"}))

	tests := []struct {
		name string
		data []byte
		read func(*Reader) error
	}{
		{name: "connection", data: connection, read: func(r *Reader) error { _, err := ReadConnectionRequest(r, false); return err }},
		{name: "pickup", data: pickup, read: func(r *Reader) error { _, err := ReadConnectionRequest(r, true); return err }},
		{name: "car update", data: carUpdate, read: func(r *Reader) error { _, err := ReadCarUpdate(r); return err }},
		{name: "chat", data: chat, read: func(r *Reader) error { _, err := ReadChatMessage(r); return err }},
		{name: "drivers", data: drivers, read: func(r *Reader) error { _, err := ReadDriverListMessage(r); return err }},
		{name: "weather", data: weather, read: func(r *Reader) error { _, err := ReadWeatherMessage(r); return err }},
		{name: "settings", data: settings, read: func(r *Reader) error { _, err := ReadCarSettingsMessage(r); return err }},
		{name: "sector client", data: sectorClient, read: func(r *Reader) error { _, err := ReadSectorSplitClient(r); return err }},
		{name: "sector server", data: sectorServer, read: func(r *Reader) error { _, err := ReadSectorSplitServer(r); return err }},
		{name: "lap", data: lap, read: func(r *Reader) error { _, err := ReadLapCompletedServer(r); return err }},
		{name: "race over", data: raceOver, read: func(r *Reader) error { _, err := ReadRaceOverServer(r, 1); return err }},
		{name: "setup", data: setup, read: func(r *Reader) error { _, err := ReadSetupMessage(r); return err }},
		{name: "DRS", data: drs, read: func(r *Reader) error { _, err := ReadDRSMessage(r); return err }},
		{name: "sun", data: sun, read: func(r *Reader) error { _, err := ReadSunAngleMessage(r); return err }},
		{name: "welcome", data: welcome, read: func(r *Reader) error { _, err := ReadWelcomeMessage(r); return err }},
		{name: "session", data: session, read: func(r *Reader) error { _, err := ReadSessionInfo(r, false, 1); return err }},
		{name: "handshake session", data: handshakeSession, read: func(r *Reader) error { _, err := ReadSessionInfo(r, true, 0); return err }},
		{name: "ping", data: ping, read: func(r *Reader) error { _, err := ReadPingMessage(r); return err }},
		{name: "time sync", data: sync, read: func(r *Reader) error { _, err := ReadTimeSyncMessage(r); return err }},
		{name: "lobby", data: lobby, read: func(r *Reader) error { _, err := ReadLobbyCheckResponse(r); return err }},
		{name: "ping request", data: pingRequest, read: func(r *Reader) error { _, err := ReadPingRequest(r); return err }},
		{name: "P2P", data: p2p, read: func(r *Reader) error { _, err := ReadP2PMessage(r); return err }},
		{name: "pit", data: pit, read: func(r *Reader) error { _, err := ReadMandatoryPitMessage(r); return err }},
		{name: "tyre", data: tyre, read: func(r *Reader) error { _, err := ReadTyreCompoundMessage(r); return err }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for length := 1; length < len(test.data); length++ {
				packet, err := NewPacket(test.data[:length])
				if err != nil {
					continue
				}
				if err := test.read(packet.Reader); err == nil {
					t.Fatalf("accepted truncation at byte %d of %d", length, len(test.data))
				}
			}
		})
	}
}
