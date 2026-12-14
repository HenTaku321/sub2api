// Package dubias loads the bundled reference data for admin account tests.
package dubias

import (
	"context"
	"embed"
	"os"
	"path/filepath"
	"sync"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/klauspost/compress/zstd"
)

//go:embed unified_bank.json shared_detector.bin.zst LICENSE
var assets embed.FS

var (
	mu       sync.Mutex
	detector *lmfpd.Detector
)

// Load initializes the concurrency-safe detector on first use. The SDK's
// offline loader only accepts a directory. Never fall back to network sources.
func Load(ctx context.Context) (*lmfpd.Detector, error) {
	mu.Lock()
	defer mu.Unlock()
	if detector != nil {
		return detector, nil
	}
	dir, err := os.MkdirTemp("", "sub2api-dubias-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	bank, err := assets.ReadFile("unified_bank.json")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "unified_bank.json"), bank, 0600); err != nil {
		return nil, err
	}
	compressed, err := assets.ReadFile("shared_detector.bin.zst")
	if err != nil {
		return nil, err
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(32<<20))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	data, err := dec.DecodeAll(compressed, nil)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "shared_detector.bin"), data, 0600); err != nil {
		return nil, err
	}
	detector, err = lmfpd.Load(ctx, lmfpd.LoadOptions{Sources: []string{dir}})
	return detector, err
}
