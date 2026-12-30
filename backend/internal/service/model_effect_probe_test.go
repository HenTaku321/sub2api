//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestModelEffectPlan(t *testing.T) {
	const page = "<html><body>private output</body></html>"
	a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}, Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: true}}
	prompt := "private scene"
	p := &DubiasPlan{ID: 42, AccountID: 1, ModelID: "gpt-test", DubiasOptions: DubiasOptions{EffectPrompt: &prompt}}
	svc, up := newFingerprintTestService(a, newJSONResponse(200, fmt.Sprintf(`{"output_text":%q,"status":"completed"}`, page)))
	run := svc.runDubias(t.Context(), p)
	require.Len(t, up.requests, 1)
	require.Equal(t, "success", run.Status, run.Error)
	require.Nil(t, run.Ranking)
	require.Empty(t, run.Samples)
	require.Nil(t, p.LastScored)
	require.Equal(t, page, run.Effect.Source)
	require.Equal(t, p.ModelID, run.Effect.Model)
	body, err := io.ReadAll(up.requests[0].Body)
	require.NoError(t, err)
	require.Contains(t, string(body), prompt)
	require.Contains(t, string(body), run.Effect.ProbeID)
	require.NotContains(t, string(body), "Flying Burger")
	cfg := TelegramNotificationOptions{Enabled: true, Events: TelegramNotificationEvents{Success: true, Failure: true}}
	n := newDubiasNotice(p, run)
	require.NotContains(t, n.text, "private")
	require.False(t, n.matches(cfg))
	cfg.Events.EffectSuccess = true
	require.True(t, n.matches(cfg))
	svc, up = newFingerprintTestService(a, newJSONResponse(200, `{"output_text":"<html>unfinished"}`))
	run = svc.runDubias(t.Context(), p)
	require.Len(t, up.requests, 1)
	require.Equal(t, "failed", run.Status)
	require.NotEmpty(t, run.Error)
	require.Equal(t, "<html>unfinished", run.Effect.Source)
	n = newDubiasNotice(p, run)
	require.False(t, n.matches(cfg))
	cfg.Events.EffectFailure = true
	require.True(t, n.matches(cfg))
	p.UseCodex, p.Warmup = true, true
	p.EffectPrompt = new(string)
	svc, up = newFingerprintTestService(a, newJSONResponse(200, `{"output_text":"warmup reply","status":"completed"}`), newJSONResponse(200, fmt.Sprintf(`{"output_text":%q,"status":"completed"}`, page)))
	run = svc.runDubias(t.Context(), p)
	require.Equal(t, "success", run.Status, run.Error)
	require.Len(t, up.requests, 2)
	require.Empty(t, run.Samples)
	require.NotNil(t, run.CodexContext)
	body, err = io.ReadAll(up.requests[1].Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "warmup reply")
	require.Contains(t, string(body), "Flying Burger")
}

func TestModelEffectSingleGeneration(t *testing.T) {
	for _, tc := range []struct {
		platform, model, path, input, budget, reply string
	}{
		{PlatformOpenAI, "gpt-test", "/v1/responses", "input.0.content", "max_output_tokens", `{"output_text":"<html>ok</html>","status":"completed"}`},
		{PlatformOpenAI, "gpt-chat", "/v1/chat/completions", "messages.0.content", "max_completion_tokens", `{"choices":[{"message":{"content":"<html>ok</html>"},"finish_reason":"stop"}]}`},
		{PlatformDeepseek, "deepseek-v4-pro", "/v1/chat/completions", "messages.0.content", "max_tokens", `data: {"choices":[{"delta":{"content":"<html>ok</html>"},"finish_reason":"stop"}]}

`},
		{PlatformAnthropic, "claude-sonnet", "/v1/messages", "messages.0.content", "max_tokens", `{"type":"message","content":[{"type":"text","text":"<html>ok</html>"}],"stop_reason":"end_turn"}`},
		{PlatformGemini, "gemini-flash", "/v1beta/models/gemini-flash:streamGenerateContent", "contents.0.parts.0.text", "generationConfig.maxOutputTokens", `data: {"candidates":[{"content":{"parts":[{"thought":true,"text":"private"},{"text":"<html>ok</html>"}]},"finishReason":"STOP"}]}`},
	} {
		t.Run(tc.model, func(t *testing.T) {
			c, rec := newTestContext()
			a := &Account{ID: 1, Platform: tc.platform, Type: AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example", "model_mapping": map[string]any{"alias": tc.model}},
				Extra:       map[string]any{openai_compat.ExtraKeyResponsesSupported: tc.model != "gpt-chat"}}
			svc, upstream := newFingerprintTestService(a, newJSONResponse(200, tc.reply))
			err := svc.TestAccountConnection(c, 1, "alias", "ignored", " Effect ", AccountTestOptions{UseCodex: true, FingerprintWarmup: true, FingerprintConcurrent: true})
			require.NoError(t, err)
			require.Len(t, upstream.requests, 1)
			req := upstream.requests[0]
			require.Equal(t, tc.path, req.URL.Path)
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			if tc.platform != PlatformGemini {
				require.Equal(t, tc.model, gjson.GetBytes(body, "model").String())
			}
			require.Equal(t, int64(8192), gjson.GetBytes(body, tc.budget).Int())
			sse := rec.Body.String()
			require.NotContains(t, sse, "fingerprint")
			require.NotContains(t, sse, "private")
			require.NotContains(t, sse, "<html>")
			events := strings.Split(strings.TrimSpace(sse), "\n\n")
			require.Len(t, events, 3)
			result := gjson.Parse(strings.TrimPrefix(events[1], "data: "))
			require.Equal(t, "effect_result", result.Get("type").String())
			require.Equal(t, "<html>ok</html>", result.Get("text").String())
			require.Equal(t, tc.model, result.Get("model").String())
			id := result.Get("data.probe_id").String()
			require.Regexp(t, "^[a-z]{16}$", id)
			prompt := gjson.GetBytes(body, tc.input).String()
			require.Contains(t, prompt, "Flying Burger")
			require.Contains(t, prompt, `data-probe-id="`+id+`"`)
			require.NotContains(t, prompt, "ignored")
			require.Contains(t, events[2], "test_complete")
		})
	}
}

func TestModelEffectPassthroughKeepsRequestedModel(t *testing.T) {
	c, rec := newTestContext()
	a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "model_mapping": map[string]any{"gpt-test": "gpt-image-2"}},
		Extra:       map[string]any{"openai_passthrough": true, openai_compat.ExtraKeyResponsesSupported: true}}
	svc, upstream := newFingerprintTestService(a, newJSONResponse(200, `{"output_text":"<html>ok</html>","status":"completed"}`))
	require.NoError(t, svc.TestAccountConnection(c, a.ID, "gpt-test", "", "effect"))
	require.Len(t, upstream.requests, 1)
	body, err := io.ReadAll(upstream.requests[0].Body)
	require.NoError(t, err)
	require.Equal(t, "gpt-test", gjson.GetBytes(body, "model").String())
	require.Contains(t, rec.Body.String(), `"model":"gpt-test"`)
}

func TestModelEffectRejectsInvalidOutput(t *testing.T) {
	for _, tc := range []struct{ platform, reply string }{
		{PlatformOpenAI, fmt.Sprintf(`{"output_text":%q}`, strings.Repeat("a", maxEffectTextBytes+1))},
		{PlatformOpenAI, `data: {"type":"response.output_text.delta","delta":"partial"}`},
		{PlatformGemini, `data: {"candidates":[{"content":{"parts":[{"text":"partial"}]},"finishReason":"MAX_TOKENS"}]}`},
		{PlatformAnthropic, `data: {"type":"content_block_delta","delta":{"text":"partial"}}

data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"}}

data: {"type":"message_stop"}`},
		{PlatformAnthropic, `data: {"type":"message_stop"}`},
	} {
		c, rec := newTestContext()
		a := &Account{ID: 1, Platform: tc.platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}}
		svc, upstream := newFingerprintTestService(a, newJSONResponse(200, tc.reply))
		require.Error(t, svc.TestAccountConnection(c, 1, "text-model", "", "effect"))
		require.Len(t, upstream.requests, 1)
		require.Contains(t, rec.Body.String(), `"type":"error"`)
		require.NotContains(t, rec.Body.String(), "effect_result")
		require.NotContains(t, rec.Body.String(), "test_complete")
	}
}

func TestModelEffectRejectedBeforeGeneration(t *testing.T) {
	for _, model := range []string{"", "alias", "gpt-image-2", "unlisted", "cancel"} {
		c, _ := newTestContext()
		if model == "cancel" {
			ctx, cancel := context.WithCancel(c.Request.Context())
			cancel()
			c.Request = c.Request.WithContext(ctx)
		}
		a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
			"api_key": "test-key", "model_mapping": map[string]any{"alias": "gpt-image-2", "cancel": "text-model"},
		}}
		svc, upstream := newFingerprintTestService(a)
		require.Error(t, svc.TestAccountConnection(c, 1, model, "", "effect"))
		require.Empty(t, upstream.requests)
	}
}
