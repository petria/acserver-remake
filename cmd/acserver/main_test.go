package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunStartupAndShutdown(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.cfg")
	entryPath := filepath.Join(dir, "entry_list.ini")
	configText := "[SERVER]\nNAME=Test Server\nUDP_PORT=0\nTCP_PORT=0\nHTTP_PORT=0\nPICKUP_MODE_ENABLED=0\nREGISTER_TO_LOBBY=0\n" +
		"[WEATHER_0]\nGRAPHICS=3_clear\nBASE_TEMPERATURE_AMBIENT=15\nBASE_TEMPERATURE_ROAD=15\n" +
		"VARIATION_AMBIENT=0\nVARIATION_ROAD=0\nWIND_BASE_SPEED_MIN=0\nWIND_BASE_SPEED_MAX=0\n" +
		"WIND_BASE_DIRECTION=0\nWIND_VARIATION_DIRECTION=0\n"
	if err := os.WriteFile(configPath, []byte(configText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entryPath, []byte("[CAR_0]\nMODEL=car_a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-c", configPath, "-e", entryPath})
	}()
	select {
	case err := <-done:
		t.Fatalf("server exited during startup: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("server shutdown: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop after cancellation")
	}
}

func TestRunErrors(t *testing.T) {
	if err := run(context.Background(), []string{"-unknown"}); err == nil {
		t.Fatal("expected flag parsing error")
	}
	if err := run(context.Background(), []string{"-c", filepath.Join(t.TempDir(), "missing.cfg")}); err == nil {
		t.Fatal("expected missing configuration error")
	}
}

func TestCommandMainSuccess(t *testing.T) {
	oldRun := runForMain
	oldArgs := os.Args
	runForMain = func(context.Context, []string) error { return nil }
	os.Args = []string{"acserver"}
	defer func() {
		runForMain = oldRun
		os.Args = oldArgs
	}()
	main()
}
