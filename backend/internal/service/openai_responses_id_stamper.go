package service

import (
	"strings"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// IsOpenAIResponsesFillMissingIDEnabled reports whether this account opts in
// to backfilling a missing/empty response.id on Responses SSE lifecycle events
// (e.g. response.completed) for strict clients like Codex. Default: false.
func (a *Account) IsOpenAIResponsesFillMissingIDEnabled() bool {
	if a == nil || a.Extra == nil {
		return false
	}
	v, ok := a.Extra["openai_responses_fill_missing_id"]
	if !ok {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

// responsesIDStamper tracks the upstream response.id across a Responses stream
// and backfills it on lifecycle events whose response object lacks a non-empty
// string id (absent, null, or blank).
type responsesIDStamper struct {
	enabled    bool
	responseID string
}

func newResponsesIDStamper(account *Account) responsesIDStamper {
	return responsesIDStamper{
		enabled: account != nil && account.IsOpenAIResponsesFillMissingIDEnabled(),
	}
}

func (s *responsesIDStamper) learn(value gjson.Result) {
	if s.responseID == "" && value.Type == gjson.String {
		if id := strings.TrimSpace(value.String()); id != "" {
			s.responseID = id
		}
	}
}

func (s *responsesIDStamper) value() string {
	if s.responseID == "" {
		s.responseID = "resp_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	return s.responseID
}

// Stamp observes response.id on Responses lifecycle events and, when enabled,
// injects a fallback id whenever response.id is missing, null, or empty.
func (s *responsesIDStamper) Stamp(payload []byte, eventType string) ([]byte, bool) {
	if !s.enabled {
		return payload, false
	}
	if !strings.HasPrefix(strings.TrimSpace(eventType), "response.") {
		return payload, false
	}
	response := gjson.GetBytes(payload, "response")
	if !response.IsObject() {
		return payload, false
	}
	idVal := response.Get("id")
	if idVal.Type == gjson.String && strings.TrimSpace(idVal.String()) != "" {
		s.learn(idVal)
		return payload, false
	}
	stamped, err := sjson.SetBytes(payload, "response.id", s.value())
	if err != nil {
		return payload, false
	}
	return stamped, true
}
