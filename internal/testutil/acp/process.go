package acp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Ports contains the three network endpoints used by a test server.
type Ports struct {
	TCP  int
	UDP  int
	HTTP int
}

// ProcessSpec identifies a server binary and its configuration inputs.
type ProcessSpec struct {
	Binary           string
	WorkingDirectory string
	ConfigPath       string
	EntryListPath    string
}

// RunningServer is a temporary server process used by differential tests.
type RunningServer struct {
	TCPAddress string
	UDPAddress *net.UDPAddr

	cmd       *exec.Cmd
	waitCh    chan error
	tempDir   string
	logFile   *os.File
	closeOnce sync.Once
	closeErr  error
}

// AllocatePorts finds currently free TCP, UDP, and HTTP ports.
func AllocatePorts() (Ports, error) {
	used := make(map[int]bool)
	allocateTCP := func() (int, error) {
		for {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return 0, err
			}
			port := listener.Addr().(*net.TCPAddr).Port
			_ = listener.Close()
			if !used[port] {
				used[port] = true
				return port, nil
			}
		}
	}
	allocateUDP := func() (int, error) {
		for {
			connection, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
			if err != nil {
				return 0, err
			}
			port := connection.LocalAddr().(*net.UDPAddr).Port
			_ = connection.Close()
			if !used[port] {
				used[port] = true
				return port, nil
			}
		}
	}
	tcp, err := allocateTCP()
	if err != nil {
		return Ports{}, err
	}
	udp, err := allocateUDP()
	if err != nil {
		return Ports{}, err
	}
	httpPort, err := allocateTCP()
	if err != nil {
		return Ports{}, err
	}
	return Ports{TCP: tcp, UDP: udp, HTTP: httpPort}, nil
}

// StartServer launches a server with temporary configuration files. The
// original and remake can therefore use identical settings on separate ports.
func StartServer(ctx context.Context, spec ProcessSpec, ports Ports) (*RunningServer, error) {
	if spec.Binary == "" || spec.ConfigPath == "" || spec.EntryListPath == "" {
		return nil, errors.New("acp: binary, config, and entry list are required")
	}
	binaryPath, err := filepath.Abs(spec.Binary)
	if err != nil {
		return nil, fmt.Errorf("acp: resolve binary path: %w", err)
	}
	configPath, err := filepath.Abs(spec.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("acp: resolve config path: %w", err)
	}
	entryListPath, err := filepath.Abs(spec.EntryListPath)
	if err != nil {
		return nil, fmt.Errorf("acp: resolve entry list path: %w", err)
	}
	spec.Binary = binaryPath
	spec.ConfigPath = configPath
	spec.EntryListPath = entryListPath
	if ports.TCP <= 0 || ports.UDP <= 0 || ports.HTTP <= 0 {
		return nil, errors.New("acp: valid TCP, UDP, and HTTP ports are required")
	}
	configData, err := os.ReadFile(spec.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("acp: read config: %w", err)
	}
	entryData, err := os.ReadFile(spec.EntryListPath)
	if err != nil {
		return nil, fmt.Errorf("acp: read entry list: %w", err)
	}
	configData, err = rewriteINI(configData, map[string]string{
		"TCP_PORT":              strconv.Itoa(ports.TCP),
		"UDP_PORT":              strconv.Itoa(ports.UDP),
		"HTTP_PORT":             strconv.Itoa(ports.HTTP),
		"ADMIN_PASSWORD":        TestAdminPassword,
		"PICKUP_MODE_ENABLED":   "1",
		"REGISTER_TO_LOBBY":     "0",
		"UDP_PLUGIN_LOCAL_PORT": "0",
		"UDP_PLUGIN_ADDRESS":    "",
	})
	if err != nil {
		return nil, err
	}
	tempDir, err := os.MkdirTemp("", "acp-server-")
	if err != nil {
		return nil, err
	}
	temporaryConfigPath := filepath.Join(tempDir, "server_cfg.ini")
	temporaryEntryPath := filepath.Join(tempDir, "entry_list.ini")
	if err := os.WriteFile(temporaryConfigPath, configData, 0o600); err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}
	if err := os.WriteFile(temporaryEntryPath, entryData, 0o600); err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}
	logFile, err := os.Create(filepath.Join(tempDir, "server.log"))
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}
	workingDirectory := spec.WorkingDirectory
	if workingDirectory == "" {
		workingDirectory = filepath.Dir(spec.Binary)
	}
	cmd := exec.CommandContext(ctx, spec.Binary, "-c", temporaryConfigPath, "-e", temporaryEntryPath)
	cmd.Dir = workingDirectory
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		_ = os.RemoveAll(tempDir)
		return nil, fmt.Errorf("acp: start %s: %w", spec.Binary, err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	running := &RunningServer{
		TCPAddress: net.JoinHostPort("127.0.0.1", strconv.Itoa(ports.TCP)),
		UDPAddress: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: ports.UDP},
		cmd:        cmd,
		waitCh:     waitCh,
		tempDir:    tempDir,
		logFile:    logFile,
	}
	if err := waitForTCP(ctx, ports.TCP); err != nil {
		_ = cmd.Process.Kill()
		<-waitCh
		_ = logFile.Close()
		_ = os.RemoveAll(tempDir)
		return nil, fmt.Errorf("acp: server did not start: %w", err)
	}
	return running, nil
}

// Close stops the process and removes its temporary configuration directory.
func (s *RunningServer) Close() error {
	s.closeOnce.Do(func() {
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		if s.waitCh != nil {
			select {
			case <-s.waitCh:
			case <-time.After(2 * time.Second):
			}
		}
		var errs []error
		if s.logFile != nil {
			if err := s.logFile.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if s.tempDir != "" {
			if err := os.RemoveAll(s.tempDir); err != nil {
				errs = append(errs, err)
			}
		}
		s.closeErr = errors.Join(errs...)
	})
	return s.closeErr
}

func waitForTCP(ctx context.Context, port int) error {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(5 * time.Second)
	for {
		connection, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			_ = connection.Close()
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("TCP port %d did not open", port)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func rewriteINI(data []byte, values map[string]string) ([]byte, error) {
	remaining := make(map[string]string, len(values))
	for key, value := range values {
		remaining[key] = value
	}
	lines := strings.Split(string(data), "\n")
	section := ""
	serverStart := -1
	serverEnd := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if section == "SERVER" && serverEnd == -1 {
				serverEnd = i
			}
			section = strings.ToUpper(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			if section == "SERVER" {
				serverStart = i
				serverEnd = -1
			}
			continue
		}
		if section != "SERVER" || trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		parts := strings.SplitN(trimmed, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(parts[0]))
		if value, ok := remaining[key]; ok {
			lines[i] = key + "=" + value
			delete(remaining, key)
		}
	}
	if serverStart == -1 {
		lines = append(lines, "[SERVER]")
		serverStart = len(lines) - 1
		serverEnd = len(lines)
	}
	if serverEnd == -1 {
		serverEnd = len(lines)
	}
	if len(remaining) > 0 {
		keys := make([]string, 0, len(remaining))
		for key := range remaining {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		missing := make([]string, 0, len(keys))
		for _, key := range keys {
			missing = append(missing, key+"="+remaining[key])
		}
		updated := make([]string, 0, len(lines)+len(missing))
		updated = append(updated, lines[:serverEnd]...)
		updated = append(updated, missing...)
		updated = append(updated, lines[serverEnd:]...)
		lines = updated
	}
	return []byte(strings.Join(lines, "\n")), nil
}
