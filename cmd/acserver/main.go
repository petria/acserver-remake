package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"acserver/internal/config"
	"acserver/internal/server"
)

var runForMain = run

func main() {
	if err := runForMain(context.Background(), os.Args[1:]); err != nil {
		log.Printf("acserver: %v", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("acserver", flag.ContinueOnError)
	entryPath := flags.String("e", "cfg/entry_list.ini", "entry list INI file")
	configPath := flags.String("c", "cfg/server_cfg.ini", "server configuration INI file")
	platform := flags.String("platform", "", "platform selector")
	if err := flags.Parse(args); err != nil {
		return err
	}
	_ = platform

	cfg, err := config.Load(*configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	entries, err := config.LoadEntryList(*entryPath)
	if err != nil {
		return fmt.Errorf("load entry list: %w", err)
	}
	s := server.New(cfg, entries)
	s.SetLogger(log.New(os.Stdout, "acserver: ", log.LstdFlags))
	s.EnableCentralLoop()
	s.PrepareInitialSession()

	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	s.SetStopFunc(cancel)
	tcpListener, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.TCPPort))
	if err != nil {
		return fmt.Errorf("TCP listener: %w", err)
	}
	defer tcpListener.Close()
	udpAddress, err := net.ResolveUDPAddr("udp", fmt.Sprintf(":%d", cfg.UDPPort))
	if err != nil {
		return fmt.Errorf("UDP address: %w", err)
	}
	udpConn, err := net.ListenUDP("udp", udpAddress)
	if err != nil {
		return fmt.Errorf("UDP listener: %w", err)
	}
	defer udpConn.Close()
	httpListener, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.HTTPPort))
	if err != nil {
		return fmt.Errorf("HTTP listener: %w", err)
	}
	defer httpListener.Close()

	httpServer := &http.Server{Handler: server.NewHTTPHandler(s), ReadHeaderTimeout: 5 * time.Second}
	errCh := make(chan error, 4)
	go func() { errCh <- s.ServeTCP(ctx, tcpListener) }()
	go func() { errCh <- s.ServeUDP(ctx, udpConn) }()
	go func() { errCh <- httpServer.Serve(httpListener) }()
	// Complete initial session startup before plugin initialization. The
	// plugin listener sends its version and current-session snapshot.
	s.StartInitialSession()
	if cfg.UDPPluginAddress != "" {
		pluginAddress, err := net.ResolveUDPAddr("udp", fmt.Sprintf(":%d", cfg.UDPPluginLocalPort))
		if err != nil {
			return fmt.Errorf("UDP plugin address: %w", err)
		}
		pluginConn, err := net.ListenUDP("udp", pluginAddress)
		if err != nil {
			return fmt.Errorf("UDP plugin listener: %w", err)
		}
		defer pluginConn.Close()
		go func() { errCh <- s.ServePluginUDP(ctx, pluginConn) }()
	}
	go s.RunServerLoop(ctx)
	if cfg.RegisterToLobby {
		go s.RunLobby(ctx, server.NewLobbyClientForServer("", s), time.Minute)
	}
	log.Printf("listening on TCP %d, UDP %d, HTTP %d", cfg.TCPPort, cfg.UDPPort, cfg.HTTPPort)

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-errCh:
		if err != nil {
			runErr = err
		}
	}
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = httpServer.Shutdown(shutdownCtx)
	return runErr
}
