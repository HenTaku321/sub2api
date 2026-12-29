package service

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/MoeForge/moego/ojson"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const (
	OpenAICodexSessionMaskingExtraKey  = "openai_codex_session_masking"
	OpenAICodexSessionMaskSeedExtraKey = "openai_codex_session_mask_seed"
)

// Unlike the system-managed OAuth fingerprint seed, this setting is editable.
func normalizeCodexSessionMaskUpdates(extra map[string]any) error {
	if raw, exists := extra[OpenAICodexSessionMaskingExtraKey]; exists {
		if _, ok := raw.(bool); !ok {
			return infraerrors.BadRequest("INVALID_CODEX_SESSION_MASKING", "openai_codex_session_masking must be a boolean")
		}
	}
	if raw, exists := extra[OpenAICodexSessionMaskSeedExtraKey]; exists {
		seed, ok := raw.(string)
		seed = strings.TrimSpace(seed)
		if !ok || seed == "" || utf8.RuneCountInString(seed) > 128 || strings.ContainsAny(seed, "\x00\r\n") {
			return infraerrors.BadRequest("INVALID_CODEX_SESSION_MASK_SEED", "openai_codex_session_mask_seed must be a single line of 1 to 128 characters")
		}
		extra[OpenAICodexSessionMaskSeedExtraKey] = seed
	}
	return nil
}

// Called on a private copy of extra. Mint once at save time, never in the
// forwarding path. Omitting the seed on an edit must not rotate existing IDs.
func prepareCodexSessionMaskExtra(platform, accountType string, extra, previous map[string]any) error {
	if platform != PlatformOpenAI || accountType != AccountTypeAPIKey {
		delete(extra, OpenAICodexSessionMaskingExtraKey)
		delete(extra, OpenAICodexSessionMaskSeedExtraKey)
		return nil
	}
	if err := normalizeCodexSessionMaskUpdates(extra); err != nil {
		return err
	}
	if extra == nil || extra[OpenAICodexSessionMaskSeedExtraKey] != nil {
		return nil
	}
	if seed, _ := previous[OpenAICodexSessionMaskSeedExtraKey].(string); strings.TrimSpace(seed) != "" {
		extra[OpenAICodexSessionMaskSeedExtraKey] = seed
	} else if extra[OpenAICodexSessionMaskingExtraKey] == true {
		extra[OpenAICodexSessionMaskSeedExtraKey] = uuid.NewString()
	}
	return nil
}

// Unlike OAuth identity projection, this opt-in only aliases session IDs. Keep
// the scope local to one outbound attempt: retries must start from client IDs.
type codexSessionMask struct {
	prefix    string
	headerIDs [3]string
}

func newCodexSessionMask(c *gin.Context, account *Account) *codexSessionMask {
	if !account.IsOpenAICodexSessionMaskingEnabled() {
		return nil
	}
	keyID := getAPIKeyIDFromContext(c)
	m := &codexSessionMask{}
	if seed := account.codexSessionMaskSeed(); seed != "" {
		// Quote the user-editable seed so delimiters inside it cannot collide with the ID.
		m.prefix = fmt.Sprintf("sub2api:codex-session-mask:v2:key:%d:account:%d:seed:%q:", keyID, account.ID, seed)
	} else {
		// Pre-seed snapshots still mask consistently until the account is saved.
		m.prefix = fmt.Sprintf("sub2api:codex-session-mask:v1:key:%d:account:%d:", keyID, account.ID)
	}
	if c != nil && c.Request != nil {
		m.headerIDs = [3]string{
			strings.TrimSpace(c.GetHeader("session-id")),
			strings.TrimSpace(c.GetHeader("session_id")),
			codexTurnSessionID(c.Request.Header),
		}
	}
	return m
}

func codexTurnSessionID(headers http.Header) string {
	return gjson.Get(headers.Get(openAIWSTurnMetadataHeader), "session_id").Str
}

func (m *codexSessionMask) alias(id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return id
	}
	return deriveStableUUIDv4(m.prefix + trimmed)
}

// Both the HTTP header and client_metadata carry turn metadata as JSON text.
func (m *codexSessionMask) turnMetadata(raw string) (string, string) {
	var fields map[string]any
	if raw == "" || decodeOpenAIJSONUseNumber([]byte(raw), &fields) != nil {
		return raw, ""
	}
	id, _ := fields["session_id"].(string)
	if strings.TrimSpace(id) == "" {
		return raw, ""
	}
	fields["session_id"] = m.alias(id)
	encoded, err := marshalCodexTurnMetadata(fields)
	if err != nil {
		return raw, ""
	}
	return string(encoded), id
}

func (m *codexSessionMask) applyHeaders(headers http.Header) {
	if m == nil {
		return
	}
	for _, name := range []string{"session-id", "session_id"} {
		values := headers.Values(name)
		for i, raw := range values {
			values[i] = m.alias(raw)
		}
	}
	values := headers.Values(openAIWSTurnMetadataHeader)
	for i, raw := range values {
		values[i], _ = m.turnMetadata(raw)
	}
}

// A fork may keep the parent header/cache key and name itself in the body.
// Never infer an ID from a standalone cache key, even if it looks like a UUID.
func (m *codexSessionMask) applyMetadata(metadata map[string]any, cacheKey string) string {
	match := cacheKey != "" && slices.Contains(m.headerIDs[:], cacheKey)
	for _, name := range []string{"session_id", "session-id"} {
		id, _ := metadata[name].(string)
		if id != "" {
			metadata[name] = m.alias(id)
			match = match || cacheKey == id
		}
	}
	if raw, ok := metadata[openAIWSTurnMetadataHeader].(string); ok {
		masked, id := m.turnMetadata(raw)
		metadata[openAIWSTurnMetadataHeader] = masked
		match = match || (id != "" && cacheKey == id)
	}
	if match {
		return m.alias(cacheKey)
	}
	return cacheKey
}

// buildOpenAIWSCreatePayload only clones the root. Copy the metadata before
// changing it so a reconnect never applies the alias twice.
func (m *codexSessionMask) applyWSMetadata(payload map[string]any, turnMetadata string) {
	var cm map[string]any
	switch original := payload["client_metadata"].(type) {
	case map[string]any:
		cm = maps.Clone(original)
	case map[string]string:
		cm = make(map[string]any, len(original))
		for name, value := range original {
			cm[name] = value
		}
	}
	if turnMetadata != "" && cm[openAIWSTurnMetadataHeader] == nil {
		if cm == nil {
			cm = make(map[string]any)
		}
		cm[openAIWSTurnMetadataHeader] = turnMetadata
	}
	if cm != nil {
		payload["client_metadata"] = cm
	}
	key, _ := payload["prompt_cache_key"].(string)
	if masked := m.applyMetadata(cm, key); masked != key {
		payload["prompt_cache_key"] = masked
	}
}

// Only read the known metadata strings. Batch edits so large input/tool arrays
// are copied once, not unmarshaled or rewritten in place.
func (m *codexSessionMask) applyRaw(body []byte) ([]byte, error) {
	if m == nil {
		return body, nil
	}
	doc := ojson.NewDoc(body)
	cm := doc.Get("client_metadata")
	metadata := make(map[string]any, 3)
	if cm.IsObject() {
		for _, name := range []string{"session_id", "session-id", openAIWSTurnMetadataHeader} {
			if value := cm.Get(name); value.Type == ojson.String {
				metadata[name] = value.Str
			}
		}
	}
	var key string
	if value := doc.Get("prompt_cache_key"); value.Type == ojson.String {
		key = value.Str
	}
	maskedKey := m.applyMetadata(metadata, key)
	changed := false
	for name, value := range metadata {
		if value != cm.Get(name).Str {
			if err := doc.Set("client_metadata."+name, value); err != nil {
				return nil, fmt.Errorf("mask client_metadata.%s: %w", name, err)
			}
			changed = true
		}
	}
	if maskedKey != key {
		if err := doc.Set("prompt_cache_key", maskedKey); err != nil {
			return nil, fmt.Errorf("mask session prompt_cache_key: %w", err)
		}
		changed = true
	}
	if !changed {
		return body, nil
	}
	return doc.Bytes(), nil
}
