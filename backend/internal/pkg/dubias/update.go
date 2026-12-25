package dubias

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
)

const (
	maxManifestSize   = 1 << 20
	maxCompressedSize = 16 << 20
	maxDetectorSize   = 32 << 20
)

var chunkName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}\.zst$`)

type manifest struct {
	Models         []json.RawMessage       `json:"models"`
	Schema         string                  `json:"schema"`
	DetectorSchema string                  `json:"detector_schema"`
	BuiltAt        time.Time               `json:"built_at"`
	Files          map[string]detectorFile `json:"files"`
}

type detectorFile struct {
	Parts  []string `json:"parts"`
	Bytes  int      `json:"bytes"`
	SHA256 string   `json:"sha256"`
}

type updater struct {
	store     *store
	cachePath string
	sources   []string
}

// StartAutoUpdate starts a single background writer for the server lifetime.
// Its stop function cancels pending downloads and waits for it to exit.
func StartAutoUpdate(dataDir string) func() {
	u := updater{
		store:     &references,
		cachePath: filepath.Join(dataDir, "dubias", "references.bin"),
		sources:   lmfpd.DefaultDataURLs,
	}
	return u.start(24 * time.Hour)
}

func (u updater) start(interval time.Duration) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	check := make(chan struct{}, 1)
	u.store.mu.Lock()
	u.store.check = check
	u.store.setCheckingLocked(true)
	u.store.mu.Unlock()
	go func() {
		defer close(done)
		defer func() {
			u.store.mu.Lock()
			u.store.check = nil
			u.store.setCheckingLocked(false)
			u.store.mu.Unlock()
		}()
		if err := u.restore(ctx); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("[Dubias] ignoring reference cache: %v", err)
		}
		for ctx.Err() == nil {
			u.store.mu.Lock()
			u.store.setCheckingLocked(true)
			// A manual request arriving at the timer boundary belongs to this
			// check too. Drain it while holding the same lock as trigger().
			select {
			case <-check:
			default:
			}
			u.store.mu.Unlock()
			err := u.refresh(ctx)
			delay := interval
			if err != nil && ctx.Err() == nil {
				log.Printf("[Dubias] keeping current references: %v", err)
				delay = min(time.Hour, interval)
			}
			u.store.mu.Lock()
			st := &u.store.status
			st.CheckedAt = time.Now()
			st.NextCheckAt = st.CheckedAt.Add(delay)
			st.Error = ""
			if err != nil {
				st.Error = publicUpdateError(err)
			}
			u.store.setCheckingLocked(false)
			u.store.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-check:
			case <-time.After(delay):
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func (u updater) refresh(ctx context.Context) error {
	var failures []error
	for _, source := range u.sources {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := u.refreshFrom(ctx, source); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", source, err))
			continue
		}
		return nil
	}
	return errors.Join(failures...)
}

func (u updater) refreshFrom(ctx context.Context, source string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var bank bytes.Buffer
	if err := download(ctx, source+"bundle.json", &bank, maxManifestSize); err != nil {
		return err
	}
	file, err := u.newerFile(bank.Bytes())
	if err != nil || file == nil {
		return err
	}
	var compressed bytes.Buffer
	compressed.Grow(file.Bytes)
	for _, part := range file.Parts {
		if err := download(ctx, source+"chunks/"+part, &compressed, file.Bytes-compressed.Len()); err != nil {
			return err
		}
	}
	if err := u.install(ctx, file, bank.Bytes(), compressed.Bytes(), "online"); err != nil {
		return err
	}
	if err := writeCache(u.cachePath, bank.Bytes(), compressed.Bytes()); err != nil {
		u.store.mu.Lock()
		u.store.status.CacheWarning = true
		u.store.mu.Unlock()
		log.Printf("[Dubias] updated in memory but could not save reference cache: %v", err)
	}
	return nil
}

var dataClient = &http.Client{
	Timeout: 90 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		origin := via[0].URL
		if len(via) >= 5 || req.URL.Scheme != origin.Scheme || req.URL.Host != origin.Host {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func download(ctx context.Context, url string, dst io.Writer, limit int) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := dataClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	n, err := io.Copy(dst, io.LimitReader(res.Body, int64(limit)+1))
	if err != nil {
		return err
	}
	if n == 0 || n > int64(limit) {
		return errors.New("unexpected download size")
	}
	return nil
}

// Check both cached and remote manifests against the active or bundled build.
// A nil file means that no chunks need to be downloaded or decoded.
func (u updater) newerFile(bank []byte) (*detectorFile, error) {
	var bundle manifest
	if err := json.Unmarshal(bank, &bundle); err != nil {
		return nil, err
	}
	if bundle.Schema != "lmfpd-data-v1" || bundle.DetectorSchema != "shared-detector-v2" || bundle.BuiltAt.IsZero() {
		return nil, errors.New("unsupported Dubias bundle or missing build date")
	}
	current, err := u.store.builtAt()
	if err != nil || !bundle.BuiltAt.After(current) {
		return nil, err
	}
	file := bundle.Files["shared_detector.bin"]
	if len(file.SHA256) != sha256.Size*2 || file.Bytes <= 0 || file.Bytes > maxCompressedSize || len(file.Parts) == 0 || len(file.Parts) > 32 {
		return nil, errors.New("invalid Dubias detector metadata")
	}
	for _, part := range file.Parts {
		if !chunkName.MatchString(part) {
			return nil, errors.New("invalid Dubias detector chunk name")
		}
	}
	return &file, nil
}

func (u updater) install(ctx context.Context, file *detectorFile, bank, compressed []byte, source string) error {
	if len(compressed) != file.Bytes {
		return errors.New("Dubias detector size mismatch")
	}
	data, err := decompress(compressed)
	if err != nil {
		return err
	}
	// The manifest gives the compressed length but hashes the decoded bytes.
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), file.SHA256) {
		return errors.New("Dubias detector SHA-256 mismatch")
	}
	d, err := loadLocal(ctx, bank, data)
	if err != nil {
		return err
	}
	// Exercise the ranker, too. Loading alone cannot catch invalid weights.
	sample := lmfpd.Output{Text: strings.Repeat("17, 285, 104, 337, ", 75), ExpectedCount: 300}
	result, err := d.Analyze([]lmfpd.Output{sample, sample, sample}, true)
	if err != nil || len(result.Results) == 0 {
		return errors.New("Dubias detector failed scoring check")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var meta manifest
	if err := json.Unmarshal(bank, &meta); err != nil {
		return err
	}
	u.store.mu.Lock()
	u.store.detector = d
	u.store.status.Source = source
	u.store.status.ModelCount = len(meta.Models)
	u.store.status.CacheWarning = false
	u.store.changes.Notify()
	u.store.mu.Unlock()
	log.Printf("[Dubias] activated reference build %s", d.BuiltAt())
	return nil
}
