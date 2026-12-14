//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func newFingerprintTestService(account *Account, responses ...*http.Response) (*AccountTestService, *queuedHTTPUpstream) {
	upstream := &queuedHTTPUpstream{responses: responses}
	repo := &openAIAccountTestRepo{mockAccountRepoForGemini: mockAccountRepoForGemini{
		accountsByID: map[int64]*Account{account.ID: account},
	}}
	return &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: &config.Config{}}, upstream
}

func TestAccountFingerprintWarmupAndRanking(t *testing.T) {
	c, rec := newTestContext()
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example/v1", "model_mapping": map[string]any{"alias": "gpt-5.4"}},
	}
	responses := []*http.Response{newJSONResponse(200, `{"status":"completed","output_text":"An accessibility review.","usage":{"input_tokens":1450,"input_tokens_details":{"cached_tokens":0}}}`)}
	// A synthetic alternating sequence exercises scoring regardless of the
	// randomly requested length. It makes no claim about model identity.
	numbers := strings.Repeat("17, 285, 104, 337, ", 84)
	for i := 0; i < 3; i++ {
		responses = append(responses, newJSONResponse(200, fmt.Sprintf(`data: {"type":"response.output_text.delta","delta":%q}

event: response.completed
data: {"response":{"status":"completed","usage":{"input_tokens":1550,"input_tokens_details":{"cached_tokens":1408}}}}

`, numbers)))
	}
	svc, upstream := newFingerprintTestService(account, responses...)
	require.NoError(t, svc.TestAccountConnection(c, 1, "alias", "ignored", "fingerprint", AccountTestOptions{FingerprintWarmup: true}))
	require.Len(t, upstream.requests, 4)
	var prefix string
	for i, req := range upstream.requests {
		require.Equal(t, "https://relay.example/v1/responses", req.URL.String())
		require.Equal(t, "Bearer test-key", req.Header.Get("Authorization"))
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		payload := gjson.ParseBytes(body)
		require.Equal(t, "gpt-5.4", payload.Get("model").String())
		require.True(t, payload.Get("stream").Bool())
		if i == 0 {
			require.Len(t, payload.Get("input").Array(), 1)
			prefix = payload.Get("input.0.content").String()
			require.NotEmpty(t, prefix)
			continue
		}
		require.Len(t, payload.Get("input").Array(), 3)
		require.Equal(t, prefix, payload.Get("input.0.content").String())
		require.Equal(t, "assistant", payload.Get("input.1.role").String())
		require.Equal(t, "An accessibility review.", payload.Get("input.1.content").String())
		require.NotEmpty(t, payload.Get("input.2.content").String())
		require.NotContains(t, string(body), numbers)
	}
	sse := rec.Body.String()
	require.NotContains(t, sse, numbers)
	require.NotContains(t, sse, "An accessibility review.")
	require.NotContains(t, sse, "test-key")
	require.Equal(t, 4, strings.Count(sse, `"type":"fingerprint_progress"`))
	require.Equal(t, 4, strings.Count(sse, `"type":"fingerprint_sample"`))
	require.Equal(t, 3, strings.Count(sse, `"candidate":`))
	require.Equal(t, 3, strings.Count(sse, `"cached_tokens":1408`))
	require.Contains(t, sse, `"cached_tokens":0`)
	require.Contains(t, sse, `"decision":"scored"`)
	require.Equal(t, 3, strings.Count(sse, `"probability":`))
	require.Equal(t, 1, strings.Count(sse, `"type":"test_complete"`))
}

func TestAccountFingerprintChatNoWarmupInsufficientSamples(t *testing.T) {
	c, rec := newTestContext()
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example"},
		Extra:       map[string]any{openai_compat.ExtraKeyResponsesSupported: false},
	}
	const stream = `data: {"choices":[{"delta":{"content":"No numbers here"},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":100,"prompt_cache_hit_tokens":0}}

data: [DONE]

`
	svc, upstream := newFingerprintTestService(account, newJSONResponse(200, stream), newJSONResponse(200, stream), newJSONResponse(200, stream))
	require.NoError(t, svc.TestAccountConnection(c, account.ID, "gpt-5.4", "", "fingerprint"))
	require.Len(t, upstream.requests, 3)
	for _, req := range upstream.requests {
		require.Equal(t, "https://relay.example/v1/chat/completions", req.URL.String())
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.Len(t, gjson.GetBytes(body, "messages").Array(), 1)
		require.True(t, gjson.GetBytes(body, "stream_options.include_usage").Bool())
	}
	require.Contains(t, rec.Body.String(), `"decision":"unscorable"`)
	require.Contains(t, rec.Body.String(), `"cached_tokens":0`)
	require.NotContains(t, rec.Body.String(), `"probability"`)
}

func TestAccountFingerprintOAuthStopsOnError(t *testing.T) {
	c, rec := newTestContext()
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "test-token", "chatgpt_account_id": "test-account"},
	}
	svc, upstream := newFingerprintTestService(account, newJSONResponse(401, "sensitive upstream body"))
	err := svc.TestAccountConnection(c, 1, "gpt-5.6", "", "fingerprint")
	require.ErrorContains(t, err, "401")
	require.Len(t, upstream.requests, 1)
	req := upstream.requests[0]
	require.Equal(t, chatgptCodexAPIURL, req.URL.String())
	require.Equal(t, "test-account", req.Header.Get("chatgpt-account-id"))
	body, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, "gpt-5.6-sol", gjson.GetBytes(body, "model").String())
	require.Equal(t, "false", gjson.GetBytes(body, "store").Raw)
	require.NotContains(t, rec.Body.String(), "sensitive upstream body")
	require.NotContains(t, rec.Body.String(), "test_complete")
	require.Zero(t, svc.accountRepo.(*openAIAccountTestRepo).setErrorID)
}

func TestAccountFingerprintRejectsUnsupportedOrCancelledTest(t *testing.T) {
	for _, tc := range []struct {
		platform, model string
		cancel          bool
	}{
		{PlatformOpenAI, "gpt-image-2", false}, {PlatformGemini, "gemini", false}, {PlatformOpenAI, "gpt-5.4", true},
	} {
		c, _ := newTestContext()
		if tc.cancel {
			ctx, cancel := context.WithCancel(c.Request.Context())
			cancel()
			c.Request = c.Request.WithContext(ctx)
		}
		account := &Account{ID: 1, Platform: tc.platform, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "test-token"}}
		svc, upstream := newFingerprintTestService(account)
		require.Error(t, svc.TestAccountConnection(c, 1, tc.model, "", "fingerprint"))
		require.Empty(t, upstream.requests)
	}
}

func TestParseFingerprintReply(t *testing.T) {
	for _, tc := range []struct{ body, expected string }{
		{`{"choices":[{"message":{"content":"hello"},"finish_reason":"stop"}]}`, "hello"},
		{`data: {"type":"response.output_text.delta","delta":"123"}

data: {"type":"response.completed","response":{"output":[{"type":"reasoning"},{"type":"message","content":[{"type":"output_text","text":"123"}]}]}}`, "123"},
		{`data: {"type":"response.output_text.delta","delta":"123"}`, ""},
		{`data: {"type":"response.incomplete","response":{"output_text":"123"}}`, ""},
		{`{"choices":[{"message":{"content":"123"},"finish_reason":"length"}]}`, ""},
		{`{"error":{"message":"error"}}`, ""},
	} {
		var sample fingerprintSample
		text, err := parseFingerprintReply([]byte(tc.body), &sample)
		require.Equal(t, tc.expected, text)
		require.Equal(t, tc.expected == "", err != nil)
		require.Nil(t, sample.CachedTokens)
	}
}
