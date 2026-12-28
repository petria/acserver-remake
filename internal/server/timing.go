package server

import (
	"time"

	"acserver/internal/protocol"
)

// resetConnectionTiming matches the fresh main.Connection created by the
// original NewConnectionTCP. A reconnect must not reuse the previous
// connection's ping samples or clock correction.
func resetConnectionTiming(car *Car) {
	if car == nil {
		return
	}
	for i := range car.PingCache {
		car.PingCache[i] = -1
	}
	car.PingCacheIndex = 0
	car.Ping = 0
	car.TimeOffset = 0
	car.TargetTimeOffset = 0
	car.PingStarted = false
	car.NextPing = time.Time{}
}

// updatePingAverage reproduces the original 50-entry ping cache. Zero entries
// are valid samples; negative round trips are retained but excluded from the
// average, as in the original server.
func updatePingAverage(car *Car, roundTrip int64) int64 {
	car.PingCache[car.PingCacheIndex] = roundTrip
	car.PingCacheIndex = (car.PingCacheIndex + 1) % len(car.PingCache)

	var total int64
	var count int64
	for _, sample := range car.PingCache {
		if sample < 0 {
			continue
		}
		total += sample
		count++
	}
	if count == 0 {
		return 0
	}
	return total / count
}

// updateTimeSync applies the original F8 clock calculation. The first F8
// value is the server ping timestamp and the second is the client timestamp.
func updateTimeSync(car *Car, now int64, msg *protocol.TimeSyncMessage) {
	roundTrip := now - int64(msg.ServerTime)
	nping := updatePingAverage(car, roundTrip)
	car.Ping = nping
	car.TargetTimeOffset = now - int64(msg.ClientTime) - nping/2
}

// smoothTimeOffset applies the original per-car-update clock correction.
func smoothTimeOffset(car *Car) {
	diff := car.TargetTimeOffset - car.TimeOffset
	if diff > 1000 || diff < -1000 {
		car.TimeOffset = car.TargetTimeOffset
		return
	}
	if diff < 3 && diff > -3 {
		car.TimeOffset = car.TargetTimeOffset
		return
	}
	if diff > 0 {
		car.TimeOffset += 3
	} else if diff < 0 {
		car.TimeOffset -= 3
	}
}
