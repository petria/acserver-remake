package server

import (
	"context"
	"time"

	"acserver/internal/protocol"
)

// RunSunAngle sends the periodic 0x54 update observed from the original server.
func (s *Server) RunSunAngle(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			packet, err := protocol.MarshalSunAngleMessage(&protocol.SunAngleMessage{Angle: s.sunAngleValue()})
			if err != nil {
				s.logError("sun angle", err)
				continue
			}
			s.broadcastTCP(packet, nil)
		}
	}
}
