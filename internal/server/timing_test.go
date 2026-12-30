package server

import (
	"testing"

	"acserver/internal/protocol"
)

func TestUpdateTimeSyncUsesPingAverage(t *testing.T) {
	car := &Car{}
	resetConnectionTiming(car)
	updateTimeSync(car, 10000, &protocol.TimeSyncMessage{ServerTime: 9900, ClientTime: 8000})
	if car.Ping != 100 {
		t.Fatalf("ping = %d, want 100 from the initial -1-filled cache", car.Ping)
	}
	if car.TargetTimeOffset != 1950 {
		t.Fatalf("target offset = %d, want 1950", car.TargetTimeOffset)
	}
}

func TestResetConnectionTiming(t *testing.T) {
	car := &Car{
		Ping:             42,
		TimeOffset:       123,
		TargetTimeOffset: 456,
		PingCacheIndex:   7,
		PingStarted:      true,
	}
	for i := range car.PingCache {
		car.PingCache[i] = int64(i)
	}
	resetConnectionTiming(car)
	for i, sample := range car.PingCache {
		if sample != -1 {
			t.Fatalf("ping cache[%d] = %d, want -1", i, sample)
		}
	}
	if car.PingCacheIndex != 0 || car.Ping != 0 || car.TimeOffset != 0 || car.TargetTimeOffset != 0 {
		t.Fatalf("timing state was not reset: %#v", car)
	}
	if car.PingStarted || car.LastPingTime != 0 {
		t.Fatalf("ping scheduling was not reset: %#v", car)
	}
}

func TestPingDueUsesServerRelativeTimestamp(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		now          int64
		lastPingTime int64
		want         bool
	}{
		{name: "startup boundary", now: 1000, lastPingTime: 0, want: false},
		{name: "new car after startup", now: 1001, lastPingTime: 0, want: true},
		{name: "previous ping boundary", now: 1500, lastPingTime: 500, want: false},
		{name: "previous ping elapsed", now: 1501, lastPingTime: 500, want: true},
		{name: "clock before start", now: -1, lastPingTime: 0, want: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := pingDue(testCase.now, testCase.lastPingTime); got != testCase.want {
				t.Fatalf("pingDue(%d, %d) = %t, want %t", testCase.now, testCase.lastPingTime, got, testCase.want)
			}
		})
	}
}

func TestSmoothTimeOffset(t *testing.T) {
	tests := []struct {
		name     string
		offset   int64
		target   int64
		expected int64
	}{
		{name: "large positive resets", offset: 0, target: 1001, expected: 1001},
		{name: "large negative resets", offset: 0, target: -1001, expected: -1001},
		{name: "small positive snaps", offset: 10, target: 12, expected: 12},
		{name: "small negative snaps", offset: 10, target: 8, expected: 8},
		{name: "positive moves three", offset: 0, target: 10, expected: 3},
		{name: "negative moves three", offset: 0, target: -10, expected: -3},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			car := &Car{TimeOffset: test.offset, TargetTimeOffset: test.target}
			smoothTimeOffset(car)
			if car.TimeOffset != test.expected {
				t.Fatalf("offset = %d, want %d", car.TimeOffset, test.expected)
			}
		})
	}
}
