package server

import (
	"testing"

	"acserver/internal/config"
)

func TestPickupMaxClientsMatchesOriginalEntryListBounds(t *testing.T) {
	tests := []struct {
		name       string
		maxClients int
		want       int
	}{
		{name: "above entry count", maxClients: 18, want: 2},
		{name: "negative", maxClients: -1, want: 2},
		{name: "below entry count", maxClients: 1, want: 1},
		{name: "zero", maxClients: 0, want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.PickupModeEnabled = true
			cfg.MaxClients = test.maxClients
			s := New(cfg, []config.Entry{
				{Index: 0, Model: "car_a"},
				{Index: 1, Model: "car_a"},
			})
			if s.cfg.MaxClients != test.want {
				t.Fatalf("MAX_CLIENTS = %d, want %d", s.cfg.MaxClients, test.want)
			}
			if cars := s.carListCars(); len(cars) != test.want {
				t.Fatalf("visible cars = %d, want %d", len(cars), test.want)
			}
		})
	}
}
