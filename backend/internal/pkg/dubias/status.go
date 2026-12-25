package dubias

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

// UpdateStatus describes this process, independent of the build pinned by an older test.
type UpdateStatus struct {
	BuiltAt      time.Time `json:"built_at"`
	EmbeddedAt   time.Time `json:"embedded_at"`
	ModelCount   int       `json:"model_count"`
	Source       string    `json:"source"`
	Checking     bool      `json:"checking"`
	CheckedAt    time.Time `json:"checked_at,omitzero"`
	NextCheckAt  time.Time `json:"next_check_at,omitzero"`
	Error        string    `json:"error,omitempty"`
	CacheWarning bool      `json:"cache_warning,omitempty"`
}

func Status() UpdateStatus { return references.snapshot() }
func (s *store) snapshot() UpdateStatus {
	data, _ := assets.ReadFile("unified_bank.json")
	var bank manifest
	_ = json.Unmarshal(data, &bank)
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.EmbeddedAt = bank.BuiltAt
	st.BuiltAt = bank.BuiltAt
	if st.Source == "" {
		st.Source = "embedded"
		st.ModelCount = len(bank.Models)
	} else if s.detector != nil {
		st.BuiltAt, _ = time.Parse(time.RFC3339Nano, s.detector.BuiltAt())
	}
	return st
}

// The manual trigger and updater may both enter the same check.
func (s *store) setCheckingLocked(checking bool) {
	if s.status.Checking != checking {
		s.status.Checking = checking
		s.changes.Notify()
	}
}

// TriggerCheck coalesces concurrent callers into the single writer's check.
func TriggerCheck() bool { return references.trigger() }
func (s *store) trigger() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.check == nil {
		return false
	}
	if !s.status.Checking {
		s.setCheckingLocked(true)
		select {
		case s.check <- struct{}{}:
		default:
		}
	}
	return true
}

var statusCode = regexp.MustCompile(`HTTP [0-9]{3}`)

func publicUpdateError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if code := statusCode.FindString(err.Error()); code != "" {
		return code
	}
	if strings.Contains(err.Error(), "SHA-256") {
		return "checksum"
	}
	if strings.Contains(err.Error(), "bundle") || strings.Contains(err.Error(), "detector") {
		return "invalid_data"
	}
	return "download"
}
