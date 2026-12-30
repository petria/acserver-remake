package acp

import (
	"bytes"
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

	"acserver/internal/config"
)

// Ports contains the network endpoints used by a test server.
type Ports struct {
	TCP          int
	UDP          int
	HTTP         int
	PluginLocal  int
	PluginClient int
}

// ProcessSpec identifies a server binary and its configuration inputs.
type ProcessSpec struct {
	Binary           string
	WorkingDirectory string
	ConfigPath       string
	EntryListPath    string
	EnablePlugin     bool
	ConfigValues     map[string]map[string]string
}

// RunningServer is a temporary server process used by differential tests.
type RunningServer struct {
	TCPAddress          string
	UDPAddress          *net.UDPAddr
	PluginLocalAddress  *net.UDPAddr
	PluginClientAddress *net.UDPAddr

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

// AllocatePluginPorts finds free game and UDP-plugin ports for an isolated
// original-versus-remake plugin test.
func AllocatePluginPorts() (Ports, error) {
	ports, err := AllocatePorts()
	if err != nil {
		return Ports{}, err
	}
	used := map[int]bool{ports.TCP: true, ports.UDP: true, ports.HTTP: true}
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
	ports.PluginLocal, err = allocateUDP()
	if err != nil {
		return Ports{}, err
	}
	ports.PluginClient, err = allocateUDP()
	if err != nil {
		return Ports{}, err
	}
	return ports, nil
}

// PrepareRuntimeDirectory creates an isolated server working directory with
// the same read-only game assets as sourceDirectory. Logs, results, and the
// blacklist copy stay local to the returned directory. The caller owns the
// returned directory and must remove it when the server is finished.
func PrepareRuntimeDirectory(sourceDirectory string) (string, error) {
	runtimeDirectory, err := os.MkdirTemp("", "acp-runtime-")
	if err != nil {
		return "", fmt.Errorf("acp: create runtime directory: %w", err)
	}
	cleanup := func(cause error) (string, error) {
		_ = os.RemoveAll(runtimeDirectory)
		return "", cause
	}
	for _, name := range []string{"content", "system"} {
		source := filepath.Join(sourceDirectory, name)
		if _, err := os.Stat(source); err != nil {
			continue
		}
		if err := os.Symlink(source, filepath.Join(runtimeDirectory, name)); err != nil {
			return cleanup(fmt.Errorf("acp: link %s: %w", name, err))
		}
	}
	for _, name := range []string{"logs", "results"} {
		if err := os.Mkdir(filepath.Join(runtimeDirectory, name), 0o755); err != nil {
			return cleanup(fmt.Errorf("acp: create %s: %w", name, err))
		}
	}
	blacklist, err := os.ReadFile(filepath.Join(sourceDirectory, "blacklist.txt"))
	if err == nil {
		if err := os.WriteFile(filepath.Join(runtimeDirectory, "blacklist.txt"), blacklist, 0o600); err != nil {
			return cleanup(fmt.Errorf("acp: copy blacklist: %w", err))
		}
	} else if !os.IsNotExist(err) {
		return cleanup(fmt.Errorf("acp: read blacklist: %w", err))
	}
	return runtimeDirectory, nil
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
	if spec.EnablePlugin && (ports.PluginLocal <= 0 || ports.PluginClient <= 0) {
		return nil, errors.New("acp: valid UDP plugin ports are required")
	}
	configData, err := os.ReadFile(spec.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("acp: read config: %w", err)
	}
	configData, err = applyConfigValues(configData, spec.ConfigValues)
	if err != nil {
		return nil, err
	}
	entryData, err := os.ReadFile(spec.EntryListPath)
	if err != nil {
		return nil, fmt.Errorf("acp: read entry list: %w", err)
	}
	pluginLocalPort := "0"
	pluginAddress := ""
	if spec.EnablePlugin {
		pluginLocalPort = strconv.Itoa(ports.PluginLocal)
		pluginAddress = net.JoinHostPort("127.0.0.1", strconv.Itoa(ports.PluginClient))
	}
	serverValues := map[string]string{
		"TCP_PORT":              strconv.Itoa(ports.TCP),
		"UDP_PORT":              strconv.Itoa(ports.UDP),
		"HTTP_PORT":             strconv.Itoa(ports.HTTP),
		"ADMIN_PASSWORD":        TestAdminPassword,
		"REGISTER_TO_LOBBY":     "0",
		"UDP_PLUGIN_LOCAL_PORT": pluginLocalPort,
		"UDP_PLUGIN_ADDRESS":    pluginAddress,
	}
	if values, ok := spec.ConfigValues["SERVER"]; !ok || values["PICKUP_MODE_ENABLED"] == "" {
		serverValues["PICKUP_MODE_ENABLED"] = "1"
	}
	configData, err = rewriteINI(configData, serverValues)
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
	if spec.EnablePlugin {
		running.PluginLocalAddress = &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: ports.PluginLocal}
		running.PluginClientAddress = &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: ports.PluginClient}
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

func applyConfigValues(data []byte, overrides map[string]map[string]string) ([]byte, error) {
	if len(overrides) == 0 {
		return data, nil
	}
	document, err := config.ParseINI(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("acp: parse config overrides: %w", err)
	}
	for section, values := range overrides {
		section = strings.ToUpper(section)
		if document.Sections[section] == nil {
			document.Sections[section] = make(map[string]string)
		}
		for key, value := range values {
			document.Sections[section][strings.ToUpper(key)] = value
		}
	}
	sections := make([]string, 0, len(document.Sections))
	seen := make(map[string]bool, len(document.Sections))
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) < 2 || trimmed[0] != '[' || trimmed[len(trimmed)-1] != ']' {
			continue
		}
		section := strings.ToUpper(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
		if !seen[section] {
			sections = append(sections, section)
			seen[section] = true
		}
	}
	remainingSections := make([]string, 0, len(document.Sections))
	for section := range document.Sections {
		if !seen[section] {
			remainingSections = append(remainingSections, section)
		}
	}
	sort.Strings(remainingSections)
	sections = append(sections, remainingSections...)
	var output strings.Builder
	for _, section := range sections {
		fmt.Fprintf(&output, "[%s]\n", section)
		values := document.Sections[section]
		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			fmt.Fprintf(&output, "%s=%s\n", key, values[key])
		}
		output.WriteString("\n")
	}
	return []byte(output.String()), nil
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
