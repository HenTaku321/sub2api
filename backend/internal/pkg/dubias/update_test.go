package dubias

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// Reuse the embedded detector, replacing the timestamp without shifting the
// binary header. Keep a real SDK load, scoring and multi-part download in CI.
func newBundle(t *testing.T) (bank, compressed []byte, builtAt string) {
	t.Helper()
	bank, err := assets.ReadFile("unified_bank.json")
	require.NoError(t, err)
	var meta struct {
		BuiltAt string          `json:"built_at"`
		Models  json.RawMessage `json:"models"`
	}
	require.NoError(t, json.Unmarshal(bank, &meta))
	old, err := time.Parse(time.RFC3339Nano, meta.BuiltAt)
	require.NoError(t, err)
	builtAt = old.AddDate(1, 0, 0).Format("2006") + meta.BuiltAt[4:]
	z, err := assets.ReadFile("shared_detector.bin.zst")
	require.NoError(t, err)
	data, err := decompress(z)
	require.NoError(t, err)
	data = bytes.Replace(data, []byte(meta.BuiltAt), []byte(builtAt), 1)
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest))
	require.NoError(t, err)
	defer enc.Close()
	compressed = enc.EncodeAll(data, nil)
	file := detectorFile{Parts: []string{"detector.0.zst", "detector.1.zst"}, Bytes: len(compressed), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	bank, err = json.Marshal(map[string]any{
		"schema": "lmfpd-data-v1", "detector_schema": "shared-detector-v2", "built_at": builtAt,
		"models": meta.Models, "files": map[string]detectorFile{"shared_detector.bin": file},
	})
	require.NoError(t, err)
	return bank, compressed, builtAt
}

func TestRefreshAndRestore(t *testing.T) {
	bank, compressed, builtAt := newBundle(t)
	var chunks, failures atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/unavailable/bundle.json":
			failures.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/bundle.json":
			_, _ = w.Write(bank)
		case "/chunks/detector.0.zst":
			chunks.Add(1)
			_, _ = w.Write(compressed[:len(compressed)/2])
		case "/chunks/detector.1.zst":
			chunks.Add(1)
			_, _ = w.Write(compressed[len(compressed)/2:])
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	u := updater{store: &store{}, cachePath: filepath.Join(t.TempDir(), "dubias", "references.bin"), sources: []string{server.URL + "/unavailable/", server.URL + "/"}}
	ctx := t.Context()
	pinned, err := u.store.load(ctx)
	require.NoError(t, err)
	before := pinned.BuiltAt()
	initial := u.store.snapshot()
	beforeInstall, _ := u.store.changes.Watch()
	require.Equal(t, "embedded", initial.Source)
	require.Equal(t, initial.EmbeddedAt, initial.BuiltAt)
	require.Positive(t, initial.ModelCount)
	finished := make(chan error, 1)
	go func() { finished <- u.refresh(ctx) }()
	for {
		select {
		case err := <-finished:
			require.NoError(t, err)
		case <-time.After(time.Millisecond):
			d, err := u.store.load(ctx)
			require.NoError(t, err)
			require.Contains(t, []string{before, builtAt}, d.BuiltAt())
			continue
		}
		break
	}
	current, err := u.store.load(ctx)
	require.NoError(t, err)
	require.Equal(t, before, pinned.BuiltAt())
	require.Equal(t, builtAt, current.BuiltAt())
	online := u.store.snapshot()
	afterInstall, _ := u.store.changes.Watch()
	require.Greater(t, afterInstall, beforeInstall)
	require.Equal(t, "online", online.Source)
	require.True(t, online.BuiltAt.After(initial.BuiltAt))
	require.Equal(t, initial.EmbeddedAt, online.EmbeddedAt)
	require.Equal(t, initial.ModelCount, online.ModelCount)
	require.EqualValues(t, 1, failures.Load())
	require.NoError(t, u.refresh(ctx))
	require.EqualValues(t, 2, chunks.Load(), "equal builds should not download chunks again")

	restarted := updater{store: &store{}, cachePath: u.cachePath}
	require.NoError(t, restarted.restore(ctx))
	d, err := restarted.store.load(ctx)
	require.NoError(t, err)
	require.Equal(t, builtAt, d.BuiltAt())
	restored := restarted.store.snapshot()
	require.Equal(t, "cache", restored.Source)
	require.Equal(t, online.BuiltAt, restored.BuiltAt)
	require.Equal(t, online.ModelCount, restored.ModelCount)
	require.NoError(t, os.Truncate(u.cachePath, int64(len(bank)+10)))
	restarted.store = &store{}
	require.Error(t, restarted.restore(ctx))
	d, err = restarted.store.load(ctx)
	require.NoError(t, err)
	require.Equal(t, before, d.BuiltAt())
}

func TestRejectedUpdatesKeepCurrentReferences(t *testing.T) {
	bank, compressed, builtAt := newBundle(t)
	u := updater{store: &store{}, cachePath: filepath.Join(t.TempDir(), "cache")}
	ctx := t.Context()
	pinned, err := u.store.load(ctx)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(u.cachePath, []byte("unchanged"), 0600))
	var m manifest
	require.NoError(t, json.Unmarshal(bank, &m))
	file := m.Files["shared_detector.bin"]
	replace := func(old, replacement string) []byte {
		require.True(t, bytes.Contains(bank, []byte(old)))
		return bytes.Replace(bank, []byte(old), []byte(replacement), 1)
	}
	for _, tc := range []struct {
		name                    string
		manifest                []byte
		wantError, wantDownload bool
	}{
		{"older", replace(builtAt, "2000-01-01T00:00:00Z"), false, false},
		{"bad date", replace(builtAt, "invalid"), true, false},
		{"schema", replace(m.Schema, "unknown"), true, false},
		{"part path", replace(file.Parts[1], "../outside.zst"), true, false},
		{"oversized", replace(fmt.Sprint(file.Bytes), fmt.Sprint(maxCompressedSize+1)), true, false},
		{"truncated", replace(fmt.Sprint(file.Bytes), fmt.Sprint(file.Bytes+1)), true, true},
		{"extra bytes", replace(fmt.Sprint(file.Bytes), fmt.Sprint(file.Bytes-1)), true, true},
		{"sha256", replace(file.SHA256, strings.Repeat("a", 64)), true, true},
		{"mismatched detector", replace(builtAt, "2100-04-01T00:00:00Z"), true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var download atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/bundle.json":
					_, _ = w.Write(tc.manifest)
				case "/chunks/" + file.Parts[0]:
					download.Store(true)
					_, _ = w.Write(compressed[:1])
				default:
					_, _ = w.Write(compressed[1:])
				}
			}))
			defer server.Close()
			err := u.refreshFrom(ctx, server.URL+"/")
			require.Equal(t, tc.wantError, err != nil, "refresh: %v", err)
			require.Equal(t, tc.wantDownload, download.Load())
			current, err := u.store.load(ctx)
			require.NoError(t, err)
			require.Same(t, pinned, current)
			cache, err := os.ReadFile(u.cachePath)
			require.NoError(t, err)
			require.Equal(t, "unchanged", string(cache))
		})
	}
}

func TestBackgroundRefreshAndStop(t *testing.T) {
	var checks atomic.Int32
	second := make(chan struct{})
	cancelled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if checks.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		close(second)
		<-r.Context().Done()
		close(cancelled)
	}))
	defer server.Close()
	u := updater{store: &store{}, cachePath: filepath.Join(t.TempDir(), "references.bin"), sources: []string{server.URL + "/"}}
	stop := u.start(10 * time.Millisecond)
	defer stop()
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("missing scheduled retry")
	}
	// The HTTP request is still waiting. A test can load the bundled data.
	_, err := u.store.load(context.Background())
	require.NoError(t, err)
	stop()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("pending request was not cancelled")
	}
	require.EqualValues(t, 2, checks.Load())
}

func TestManualCheckCoalescesAndRestoresDailyInterval(t *testing.T) {
	var checks atomic.Int32
	entered, resume := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch checks.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			close(entered)
			select {
			case <-r.Context().Done():
				return
			case <-resume:
			}
			_, _ = w.Write([]byte(`{"schema":"lmfpd-data-v1","detector_schema":"shared-detector-v2","built_at":"2001-01-01T00:00:00Z"}`))
		default:
			t.Error("duplicate refresh")
		}
	}))
	defer server.Close()
	u := updater{store: &store{}, cachePath: filepath.Join(t.TempDir(), "references.bin"), sources: []string{server.URL + "/"}}
	require.False(t, u.store.trigger())
	stop := u.start(24 * time.Hour)
	defer stop()
	finished := func() bool { return !u.store.snapshot().Checking }
	require.Eventually(t, finished, 5*time.Second, time.Millisecond)
	failed := u.store.snapshot()
	require.Equal(t, "HTTP 503", failed.Error)
	require.Equal(t, time.Hour, failed.NextCheckAt.Sub(failed.CheckedAt))
	before, _ := u.store.changes.Watch()
	require.True(t, u.store.trigger())
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("manual check was not started")
	}
	for range 12 {
		require.True(t, u.store.trigger())
	}
	require.True(t, u.store.snapshot().Checking)
	checking, changed := u.store.changes.Watch()
	require.Equal(t, before+1, checking, "coalesce notifications for duplicate checks")
	close(resume)
	require.Eventually(t, finished, 5*time.Second, time.Millisecond)
	select {
	case <-changed:
	default:
		t.Fatal("check completion did not wake listeners")
	}
	after, _ := u.store.changes.Watch()
	require.Equal(t, checking+1, after)
	checked := u.store.snapshot()
	require.Empty(t, checked.Error)
	require.Equal(t, 24*time.Hour, checked.NextCheckAt.Sub(checked.CheckedAt))
	require.Equal(t, failed.BuiltAt, checked.BuiltAt)
	stop()
	require.False(t, u.store.trigger())
	require.EqualValues(t, 2, checks.Load())
}

func TestOfficialBundle(t *testing.T) {
	if os.Getenv("DUBIAS_LIVE_TEST") != "1" {
		t.Skip("opt-in check against the SDK's data sources")
	}
	u := updater{store: &store{}, cachePath: filepath.Join(t.TempDir(), "references.bin"), sources: lmfpd.DefaultDataURLs}
	require.NoError(t, u.refresh(t.Context()))
	d, err := u.store.load(t.Context())
	require.NoError(t, err)
	t.Logf("Active reference build: %s", d.BuiltAt())
}
