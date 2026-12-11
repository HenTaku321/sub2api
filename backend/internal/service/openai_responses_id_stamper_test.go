package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResponsesIDStamper_DisabledByDefault(t *testing.T) {
	acc := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	require.False(t, acc.IsOpenAIResponsesFillMissingIDEnabled())

	stamper := newResponsesIDStamper(acc)
	raw := []byte(`{"type":"response.completed","response":{"status":"completed","output":[]}}`)
	out, changed := stamper.Stamp(raw, "response.completed")
	require.False(t, changed)
	require.Equal(t, raw, out)
}

func TestResponsesIDStamper_ReusesUpstreamIDOrGeneratesFallback(t *testing.T) {
	acc := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Extra:    map[string]any{"openai_responses_fill_missing_id": true},
	}
	require.True(t, acc.IsOpenAIResponsesFillMissingIDEnabled())

	// Case 1: learn from response.created, reuse on response.completed
	s1 := newResponsesIDStamper(acc)
	created := []byte(`{"type":"response.created","response":{"id":"resp_upstream_123","status":"in_progress"}}`)
	_, changed := s1.Stamp(created, "response.created")
	require.False(t, changed)

	completed := []byte(`{"type":"response.completed","response":{"status":"completed","output":[]}}`)
	stamped, changed := s1.Stamp(completed, "response.completed")
	require.True(t, changed)
	require.Equal(t, "resp_upstream_123", gjson.GetBytes(stamped, "response.id").String())

	// Case 2: no upstream id ever seen -> generate resp_* fallback
	s2 := newResponsesIDStamper(acc)
	stamped2, changed2 := s2.Stamp(completed, "response.completed")
	require.True(t, changed2)
	id2 := gjson.GetBytes(stamped2, "response.id").String()
	require.True(t, strings.HasPrefix(id2, "resp_"))
	require.Greater(t, len(id2), len("resp_"))

	// Case 3: null or blank id is also backfilled with same stream id
	blank := []byte(`{"type":"response.completed","response":{"id":"","status":"completed"}}`)
	stamped3, changed3 := s2.Stamp(blank, "response.completed")
	require.True(t, changed3)
	require.Equal(t, id2, gjson.GetBytes(stamped3, "response.id").String())
}
