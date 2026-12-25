// Package dubias manages local reference data for admin account tests.
package dubias

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/klauspost/compress/zstd"
)

//go:embed unified_bank.json shared_detector.bin.zst LICENSE
var assets embed.FS

var references store

type store struct {
	mu       sync.Mutex
	detector *lmfpd.Detector
	status   UpdateStatus
	changes  ChangeSignal
	check    chan struct{}
}

// Load pins a read-only detector for one complete test. It never waits for HTTP.
func Load(ctx context.Context) (*lmfpd.Detector, error) {
	return references.load(ctx)
}

// Checking for updates shouldn't load a large detector on unused installations.
func (s *store) builtAt() (time.Time, error) {
	s.mu.Lock()
	d := s.detector
	s.mu.Unlock()
	if d != nil {
		return time.Parse(time.RFC3339Nano, d.BuiltAt())
	}
	bank, err := assets.ReadFile("unified_bank.json")
	if err != nil {
		return time.Time{}, err
	}
	var meta manifest
	err = json.Unmarshal(bank, &meta)
	return meta.BuiltAt, err
}

func (s *store) load(ctx context.Context) (*lmfpd.Detector, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detector != nil {
		return s.detector, nil
	}
	bank, err := assets.ReadFile("unified_bank.json")
	if err != nil {
		return nil, err
	}
	compressed, err := assets.ReadFile("shared_detector.bin.zst")
	if err != nil {
		return nil, err
	}
	data, err := decompress(compressed)
	if err != nil {
		return nil, err
	}
	s.detector, err = loadLocal(ctx, bank, data)
	return s.detector, err
}

func decompress(compressed []byte) ([]byte, error) {
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxDetectorSize))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	return dec.DecodeAll(compressed, nil)
}

// The SDK's offline loader accepts a directory and verifies that the model
// IDs, sample counts and build timestamp all match the detector.
func loadLocal(ctx context.Context, bank, data []byte) (d *lmfpd.Detector, err error) {
	dir, err := os.MkdirTemp("", "sub2api-dubias-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.WriteFile(filepath.Join(dir, "unified_bank.json"), bank, 0600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "shared_detector.bin"), data, 0600); err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("invalid Dubias detector: %v", r)
		}
	}()
	return lmfpd.Load(ctx, lmfpd.LoadOptions{Sources: []string{dir}})
}
