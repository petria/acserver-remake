package server

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

// checksumDefinition is one file requested by the 0x3E handshake. Path is the
// logical ACP path, while MD5 is calculated from the server's asset file.
type checksumDefinition struct {
	Path string
	MD5  [16]byte
}

func md5File(path string) ([16]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return [16]byte{}, err
	}
	defer file.Close()
	hash := md5.New()
	if _, err := io.Copy(hash, file); err != nil {
		return [16]byte{}, err
	}
	var sum [16]byte
	copy(sum[:], hash.Sum(nil))
	return sum, nil
}

// md5Folder mirrors GetFolderChecksum. The original lowercases file names,
// sorts them, and hashes the concatenated file contents. On a case-sensitive
// filesystem, an uppercase-only name therefore fails when it is read again in
// lowercase form.
func md5Folder(path string) ([16]byte, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return [16]byte{}, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return [16]byte{}, err
		}
		if info.Mode().IsRegular() {
			names = append(names, strings.ToLower(entry.Name()))
		}
	}
	sort.Strings(names)
	hash := md5.New()
	for _, name := range names {
		contents, err := os.ReadFile(filepath.Join(path, name))
		if err != nil {
			return [16]byte{}, err
		}
		_, _ = hash.Write(contents)
	}
	var sum [16]byte
	copy(sum[:], hash.Sum(nil))
	return sum, nil
}

func checksumAssetRoots() []string {
	roots := []string{".", "..", "../.."}
	if executable, err := os.Executable(); err == nil {
		directory := filepath.Dir(executable)
		roots = append(roots, directory, filepath.Join(directory, ".."), filepath.Join(directory, "..", ".."))
	}
	seen := make(map[string]struct{}, len(roots))
	unique := make([]string, 0, len(roots))
	for _, root := range roots {
		root = filepath.Clean(root)
		if _, ok := seen[root]; ok {
			continue
		}
		seen[root] = struct{}{}
		unique = append(unique, root)
	}
	return unique
}

func findChecksumRoot(track string) string {
	for _, root := range checksumAssetRoots() {
		if track != "" {
			if info, err := os.Stat(filepath.Join(root, "content", "tracks", track)); err == nil && info.IsDir() {
				return root
			}
		}
		if info, err := os.Stat(filepath.Join(root, "system", "data", "surfaces.ini")); err == nil && !info.IsDir() {
			return root
		}
	}
	return "."
}

func (s *Server) addChecksumFile(root, logicalPath string) {
	sum, err := md5File(filepath.Join(root, filepath.FromSlash(logicalPath)))
	if err != nil {
		return
	}
	s.checksums = append(s.checksums, checksumDefinition{Path: logicalPath, MD5: sum})
}

func (s *Server) addTrackMatches(root, track, pattern string) {
	folder := filepath.Join(root, "content", "tracks", track)
	matches, err := filepath.Glob(filepath.Join(folder, pattern))
	if err != nil {
		return
	}
	sort.Slice(matches, func(i, j int) bool {
		left := strings.ToLower(filepath.Base(matches[i]))
		right := strings.ToLower(filepath.Base(matches[j]))
		if left == right {
			return matches[i] < matches[j]
		}
		return left < right
	})
	for _, match := range matches {
		info, err := os.Stat(match)
		if err != nil || info.IsDir() {
			continue
		}
		logicalPath := filepath.ToSlash(filepath.Join("content", "tracks", track, filepath.Base(match)))
		s.addChecksumFile(root, logicalPath)
	}
}

func checksumCarModels(cfg config.Config, entries []config.Entry) []string {
	raw := cfg.Cars
	if raw == "" {
		models := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.Model != "" {
				models = append(models, entry.Model)
			}
		}
		raw = strings.Join(models, ";")
	}
	raw = strings.TrimSpace(raw)
	raw = strings.Trim(raw, "[]")
	seen := make(map[string]struct{})
	models := make([]string, 0)
	for _, part := range strings.Split(raw, ";") {
		model := strings.TrimSpace(part)
		model = strings.Trim(model, "\"'[]")
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		models = append(models, model)
	}
	return models
}

// initChecksums reproduces InitChecksums discovery. Missing files are omitted
// from the handshake, which disables only those file checks in the original.
func (s *Server) initChecksums(cfg config.Config, entries []config.Entry) {
	root := findChecksumRoot(cfg.Track)
	s.checksums = nil
	s.carChecksums = make(map[string][]byte)

	s.addChecksumFile(root, "system/data/surfaces.ini")
	if cfg.Track != "" {
		if cfg.ConfigTrack != "" {
			s.addChecksumFile(root, fmt.Sprintf("content/tracks/%s/%s/data/surfaces.ini", cfg.Track, cfg.ConfigTrack))
		} else {
			s.addChecksumFile(root, fmt.Sprintf("content/tracks/%s/data/surfaces.ini", cfg.Track))
		}
		s.addTrackMatches(root, cfg.Track, "*.kn5")
		s.addTrackMatches(root, cfg.Track, "models*.ini")
	}

	for _, model := range checksumCarModels(cfg, entries) {
		acdPath := filepath.Join(root, "content", "cars", model, "data.acd")
		if info, err := os.Stat(acdPath); err == nil && !info.IsDir() {
			if sum, err := md5File(acdPath); err == nil {
				s.carChecksums[model] = append([]byte(nil), sum[:]...)
			}
			continue
		}
		folder := filepath.Join(root, "content", "cars", model, "data")
		if sum, err := md5Folder(folder); err == nil {
			s.carChecksums[model] = append([]byte(nil), sum[:]...)
		}
	}
}

func (s *Server) sendChecksumMismatch(car *Car, driverName string) {
	chat, err := protocol.MarshalChatMessage(&protocol.ChatMessage{
		SessionID: 0xFF,
		Text:      driverName + " checksum mismatch. Kicked",
	})
	if err != nil {
		s.logError("checksum chat", err)
		return
	}
	s.broadcastTCP(chat, nil)

	s.mu.RLock()
	target := car.Conn
	sessionID := car.SessionID
	s.mu.RUnlock()
	if target == nil {
		return
	}
	kick := []byte{protocol.MsgKick, sessionID, 3}
	if err := sendTCP(target, kick); err != nil {
		s.logError("checksum kick", err)
	}
}

func (s *Server) handleChecksumMessage(client *TCPClient, packet *protocol.Packet) error {
	if client == nil || client.Car == nil {
		return ErrNotConnected
	}
	car := client.Car
	s.mu.RLock()
	definitions := append([]checksumDefinition(nil), s.checksums...)
	model := car.Model
	driverName := car.Name
	expectedCar, carChecksumOK := s.carChecksums[model]
	expectedCar = append([]byte(nil), expectedCar...)
	s.mu.RUnlock()

	expectedRemaining := (len(definitions) + 1) * 16
	if packet.Reader.Remaining() != expectedRemaining {
		return fmt.Errorf("protocol: wrong checksum size %d, expected %d", packet.Reader.Remaining()+1, expectedRemaining+1)
	}
	received := make([][16]byte, 0, len(definitions)+1)
	for range definitions {
		sum, err := packet.Reader.ReadMD5()
		if err != nil {
			return err
		}
		received = append(received, sum)
	}
	carSum, err := packet.Reader.ReadMD5()
	if err != nil {
		return err
	}
	received = append(received, carSum)
	if err := packet.Finish(); err != nil {
		return err
	}

	s.mu.Lock()
	car.Checksums = received
	car.ChecksumsReceived = true
	s.mu.Unlock()

	for i, definition := range definitions {
		if received[i] != definition.MD5 {
			s.sendChecksumMismatch(car, driverName)
		}
	}

	// CompareChecksumCar treats an unknown car and an empty checksum as a
	// disabled check. A present value must be exactly one MD5 digest.
	carValid := !carChecksumOK || len(expectedCar) == 0
	if len(expectedCar) != 0 {
		carValid = len(expectedCar) == 16 && bytes.Equal(expectedCar, carSum[:])
	}
	if !carValid {
		s.sendChecksumMismatch(car, driverName)
	}
	return nil
}
