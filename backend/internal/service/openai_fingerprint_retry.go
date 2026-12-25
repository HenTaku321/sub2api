package service

import (
	"crypto/sha256"
	"errors"
	"slices"
	"sync"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/google/uuid"
)

// FingerprintRetry identifies exactly one failed challenge, never a new round.
type FingerprintRetry struct {
	RunID  string `json:"run_id"`
	Sample int    `json:"sample"`
}

func (r FingerprintRetry) Valid() bool {
	return r.Sample >= 1 && r.Sample <= fingerprintSamples && uuid.Validate(r.RunID) == nil
}

// Pin the original reference bank and challenges. Outputs contain only the
// bounded number sequences used for scoring, not the original response bodies.
type fingerprintRound struct {
	detector   *lmfpd.Detector
	codexInput *dubiasCodexInput
	jobs       [fingerprintSamples]fingerprintJob
	outputs    [fingerprintSamples]lmfpd.Output
	failed     [fingerprintSamples]bool
	completed  int
}

// Re-resolve the account and its credentials on every POST. Never retain the
// target (which contains the token), a request, or an account in the cache.
type fingerprintScope struct {
	adminID, accountID, credentialID       int64
	platform, protocol                     string
	endpoint, requestedModel, model        [sha256.Size]byte
	oauth, chat, codex, warmup, concurrent bool
}

func (t openAIFingerprintTarget) scope(account, credentials *Account) fingerprintScope {
	return fingerprintScope{
		adminID: t.adminID, accountID: account.ID, credentialID: credentials.ID, platform: account.Platform, protocol: t.protocol,
		endpoint:       sha256.Sum256([]byte(t.url)),
		requestedModel: sha256.Sum256([]byte(t.requestedModel)),
		model:          sha256.Sum256([]byte(t.model)),
		oauth:          credentials.IsOAuth(), chat: t.chat, codex: t.codex, warmup: t.warmup, concurrent: t.concurrent,
	}
}

const (
	fingerprintRetryTTL   = 15 * time.Minute
	fingerprintRetryLimit = 64
)

var (
	errFingerprintRetryUnavailable = errors.New("Dubias sample retry unavailable; run the full test again")
	errFingerprintRetryBusy        = errors.New("Another Dubias sample is being retried")
)

type fingerprintRetryEntry struct {
	scope   fingerprintScope
	round   fingerprintRound
	busy    bool
	expires time.Time
	timer   *time.Timer
}

type fingerprintRetryCache struct {
	mu   sync.Mutex
	runs map[string]*fingerprintRetryEntry
}

func (c *fingerprintRetryCache) remember(scope fingerprintScope, round *fingerprintRound) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runs == nil {
		c.runs = make(map[string]*fingerprintRetryEntry)
	}
	if len(c.runs) >= fingerprintRetryLimit {
		var oldest string
		for id, e := range c.runs {
			if !e.busy && (oldest == "" || e.expires.Before(c.runs[oldest].expires)) {
				oldest = id
			}
		}
		if oldest == "" {
			return ""
		}
		c.runs[oldest].timer.Stop()
		delete(c.runs, oldest)
	}
	id := uuid.NewString()
	e := &fingerprintRetryEntry{scope: scope, round: *round, expires: time.Now().Add(fingerprintRetryTTL)}
	c.runs[id] = e
	e.timer = time.AfterFunc(fingerprintRetryTTL, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !e.busy && !time.Now().Before(e.expires) {
			delete(c.runs, id)
		}
	})
	return id
}

// Only one handler may update a round. Do not hold the cache lock over I/O.
func (c *fingerprintRetryCache) acquire(scope fingerprintScope, r FingerprintRetry) (*fingerprintRound, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.runs[r.RunID]
	if !r.Valid() || e == nil || e.scope != scope || !time.Now().Before(e.expires) {
		return nil, errFingerprintRetryUnavailable
	}
	if e.busy {
		return nil, errFingerprintRetryBusy
	}
	if !e.round.failed[r.Sample-1] {
		return nil, errFingerprintRetryUnavailable
	}
	e.busy = true
	return &e.round, nil
}

func (c *fingerprintRetryCache) release(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.runs[id]
	if !slices.Contains(e.round.failed[:], true) {
		e.timer.Stop()
		delete(c.runs, id)
		return
	}
	e.busy = false
	e.expires = time.Now().Add(fingerprintRetryTTL)
	e.timer.Reset(fingerprintRetryTTL)
}
