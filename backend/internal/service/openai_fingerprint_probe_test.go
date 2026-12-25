//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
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

func TestAccountFingerprintDeepSeekProtocols(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, base, url, stream, input, authHeader, authValue string
	}{
		{"default", "", "", "https://api.deepseek.com/v1/chat/completions", "chat", "messages.0.content", "Authorization", "Bearer test-key"},
		{"chat", APIProtocolChatCompletions, "https://relay.example/v1", "https://relay.example/v1/chat/completions", "chat", "messages.0.content", "Authorization", "Bearer test-key"},
		{"adaptive", APIProtocolAdaptive, "https://chat.example/v1", "https://chat.example/v1/chat/completions", "chat", "messages.0.content", "Authorization", "Bearer test-key"},
		{"responses", APIProtocolResponses, "https://relay.example", "https://relay.example/responses", "responses", "input.0.content.0.text", "Authorization", "Bearer test-key"},
		{"anthropic", APIProtocolAnthropic, "https://relay.example/anthropic", "https://relay.example/anthropic/v1/messages", "anthropic", "messages.0.content", "x-api-key", "test-key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newTestContext()
			modelID, wantModel := "alias", "deepseek-v4-pro"
			account := &Account{ID: 1, Platform: PlatformDeepseek, Type: AccountTypeAPIKey,
				Credentials: map[string]any{
					"api_key": " test-key ", "api_protocol": tc.protocol, "base_url": tc.base,
					"model_mapping": map[string]any{"alias": "deepseek-v4-pro[1m]"},
				},
			}
			if tc.protocol == APIProtocolAdaptive {
				account.Credentials["base_url"] = "https://legacy.example"
				account.Credentials["api_base_urls"] = map[string]any{
					APIProtocolChatCompletions: tc.base,
					APIProtocolResponses:       "https://responses.example",
					APIProtocolAnthropic:       "https://anthropic.example",
				}
			}
			if tc.name == "default" {
				modelID, wantModel = "", "deepseek-flash"
			}
			makeResponse := adaptiveCNChatTestResponse
			switch tc.stream {
			case "responses":
				makeResponse = adaptiveCNResponsesTestResponse
			case "anthropic":
				makeResponse = adaptiveCNAnthropicTestResponse
			}
			svc, upstream := newFingerprintTestService(account, makeResponse(), makeResponse(), makeResponse(), makeResponse())
			require.NoError(t, svc.TestAccountConnection(c, account.ID, modelID, "", AccountTestModeFingerprint, AccountTestOptions{UseCodex: true, FingerprintWarmup: true}))
			require.Len(t, upstream.requests, 4)
			for i, req := range upstream.requests {
				require.Equal(t, http.MethodPost, req.Method)
				require.Equal(t, tc.url, req.URL.String())
				require.Equal(t, tc.authValue, req.Header.Get(tc.authHeader))
				body, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				payload := gjson.ParseBytes(body)
				require.Equal(t, wantModel, payload.Get("model").String())
				require.True(t, payload.Get("stream").Bool())
				require.NotEmpty(t, payload.Get(tc.input).String())
				require.False(t, payload.Get("instructions").Exists())
				switch tc.stream {
				case "chat":
					require.True(t, payload.Get("stream_options.include_usage").Bool())
					if i > 0 {
						require.Equal(t, "chat ok", payload.Get("messages.1.content").String())
						require.NotEmpty(t, payload.Get("messages.1.reasoning_content").String())
					}
				case "responses":
					require.Equal(t, "false", payload.Get("store").Raw)
					if i > 0 {
						require.Equal(t, "output_text", payload.Get("input.1.content.0.type").String())
						require.Equal(t, "responses ok", payload.Get("input.1.content.0.text").String())
					}
				}
			}
			sse := rec.Body.String()
			require.Equal(t, 4, strings.Count(sse, `"type":"fingerprint_sample"`))
			require.Contains(t, sse, `"type":"fingerprint_result"`)
			require.Contains(t, sse, `"type":"test_complete"`)
			require.NotContains(t, sse, `"type":"fingerprint_context"`)
		})
	}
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

func TestAccountFingerprintRandomWarmup(t *testing.T) {
	_, first, _ := strings.Cut(fingerprintWarmupPrompt(), "\n")
	_, second, _ := strings.Cut(fingerprintWarmupPrompt(), "\n")
	require.NotEmpty(t, first)
	require.NotEqual(t, first, second, "the body should vary independently of the first line")
}

func TestNativeFingerprintRequestAndStreamParsing(t *testing.T) {
	messages := []openAITestMessage{{Role: "user", Content: "challenge"}}
	service := &AccountTestService{cfg: &config.Config{}}

	antAccount := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "anthropic-key", "base_url": "https://api.anthropic.com"}}
	antReq, err := service.newAnthropicFingerprintRequest(context.Background(), antAccount,
		openAIFingerprintTarget{url: "https://api.anthropic.com/v1/messages?beta=true", token: "anthropic-key", model: "claude-sonnet", protocol: APIProtocolAnthropic}, messages)
	require.NoError(t, err)
	require.Equal(t, "https://api.anthropic.com/v1/messages?beta=true", antReq.URL.String())
	require.Equal(t, "anthropic-key", antReq.Header.Get("x-api-key"))
	antBody, err := io.ReadAll(antReq.Body)
	require.NoError(t, err)
	require.Equal(t, "challenge", gjson.GetBytes(antBody, "messages.0.content").String())
	require.True(t, gjson.GetBytes(antBody, "stream").Bool())
	antSample := fingerprintSample{}
	text, err := parseAnthropicFingerprintReply([]byte("event: message_start\ndata: {\"type\":\"message_start\"}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"17, 285\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"input_tokens\":12}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"), &antSample, newTestDiagnostic("response"))
	require.NoError(t, err)
	require.Equal(t, "17, 285", text)
	require.Equal(t, 12, *antSample.InputTokens)

	gemAccount := &Account{ID: 2, Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "gemini-key", "base_url": "https://generativelanguage.googleapis.com"}}
	gemReq, err := service.newGeminiFingerprintRequest(context.Background(), gemAccount,
		openAIFingerprintTarget{model: "gemini-2.5-flash", protocol: PlatformGemini}, messages)
	require.NoError(t, err)
	require.Equal(t, "POST", gemReq.Method)
	require.Equal(t, "gemini-key", gemReq.Header.Get("x-goog-api-key"))
	require.Contains(t, gemReq.URL.Path, "gemini-2.5-flash:streamGenerateContent")
	gemBody, err := io.ReadAll(gemReq.Body)
	require.NoError(t, err)
	require.Equal(t, "user", gjson.GetBytes(gemBody, "contents.0.role").String())
	require.Equal(t, "challenge", gjson.GetBytes(gemBody, "contents.0.parts.0.text").String())
	gemSample := fingerprintSample{}
	text, err = parseGeminiFingerprintReply([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"17, 285\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":12}}\n\n"), &gemSample, newTestDiagnostic("response"))
	require.NoError(t, err)
	require.Equal(t, "17, 285", text)
	require.Equal(t, 12, *gemSample.InputTokens)
}

func TestSupportsDubiasPlatformAccountTypes(t *testing.T) {
	for _, tc := range []struct {
		platform, accountType string
		want                  bool
	}{
		{PlatformOpenAI, AccountTypeOAuth, true},
		{PlatformOpenAI, AccountTypeSetupToken, true},
		{PlatformOpenAI, AccountTypeAPIKey, true},
		{PlatformAnthropic, AccountTypeOAuth, true},
		{PlatformAnthropic, AccountTypeAPIKey, true},
		{PlatformAnthropic, AccountTypeServiceAccount, false},
		{PlatformGemini, AccountTypeOAuth, true},
		{PlatformGemini, AccountTypeAPIKey, true},
		{PlatformGemini, AccountTypeServiceAccount, true},
		{PlatformGemini, AccountTypeSetupToken, false},
		{PlatformGrok, AccountTypeAPIKey, false},
		{PlatformDeepseek, AccountTypeAPIKey, true},
		{PlatformDeepseek, AccountTypeOAuth, false},
	} {
		t.Run(tc.platform+"/"+tc.accountType, func(t *testing.T) {
			account := &Account{Platform: tc.platform, Type: tc.accountType}
			require.Equal(t, tc.want, supportsDubiasPlatform(account))
		})
	}
}

type fingerprintConcurrentUpstream struct {
	HTTPUpstream
	request func(*http.Request, string) (*http.Response, error)
}

func (u fingerprintConcurrentUpstream) DoWithTLS(req *http.Request, proxy string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.request(req, proxy)
}

func TestAccountFingerprintConcurrent(t *testing.T) {
	for _, tc := range []struct{ warmup, fail, codex bool }{
		{}, {warmup: true}, {fail: true}, {codex: true}, {warmup: true, codex: true},
		{warmup: true, fail: true, codex: true},
	} {
		t.Run(fmt.Sprintf("warmup=%t/fail=%t/codex=%t", tc.warmup, tc.fail, tc.codex), func(t *testing.T) {
			c, rec := newTestContext()
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
			proxy := &Proxy{ID: 1, Protocol: "http", Host: "proxy.example", Port: 1234}
			account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Proxy: proxy, ProxyID: &proxy.ID,
				Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example", credKeyHeaderOverrideEnabled: true, credKeyHeaderOverrides: map[string]any{"x-custom": "test-value"}},
			}
			svc, _ := newFingerprintTestService(account)
			var started atomic.Int32
			var warmup atomic.Pointer[string]
			allStarted := make(chan struct{})
			svc.httpUpstream = fingerprintConcurrentUpstream{request: func(req *http.Request, proxyURL string) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				if proxyURL != proxy.URL() || getHeaderRaw(req.Header, "x-custom") != "test-value" {
					t.Error("missing account transport settings")
				}
				payload := gjson.ParseBytes(body)
				input := payload.Get("input").Array()
				contentPath := "content"
				if tc.codex {
					contentPath = "content.0.text"
					if payload.Get("instructions").String() != defaultCodexSynthInstructions("gpt-5.4") || payload.Get("store").Raw != "false" || !payload.Get("stream").Bool() {
						t.Error("missing Codex Responses options")
					}
					for i, msg := range input {
						role, part := "user", "input_text"
						if i == 1 {
							role, part = "assistant", "output_text"
						}
						if msg.Get("type").String() != "message" || msg.Get("role").String() != role || msg.Get("content.0.type").String() != part || msg.Get(contentPath).String() == "" {
							t.Errorf("invalid Codex input message at index %d", i)
						}
					}
				}
				if tc.warmup && len(input) == 1 {
					prompt := input[0].Get(contentPath).String()
					if !warmup.CompareAndSwap(nil, &prompt) {
						t.Error("extra warmup")
					}
					return newJSONResponse(200, `{"output_text":"warmup finished"}`), nil
				}
				if tc.warmup {
					prefix := warmup.Load()
					if prefix == nil || len(input) != 3 || input[0].Get(contentPath).String() != *prefix || input[1].Get(contentPath).String() != "warmup finished" {
						t.Error("sample did not reuse the completed warmup")
					}
				} else if len(input) != 1 {
					t.Error("unexpected history")
				}
				n := started.Add(1)
				if n == 3 {
					close(allStarted)
				}
				// No request may finish until all three are in flight.
				select {
				case <-allStarted:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
				if tc.fail {
					if n == 1 {
						return newJSONResponse(429, ""), nil
					}
					return validFingerprintResponse(), nil
				}
				return newJSONResponse(200, `{"output_text":"short reply"}`), nil
			}}
			opts := AccountTestOptions{
				FingerprintWarmup: tc.warmup, FingerprintConcurrent: true, UseCodex: tc.codex,
			}
			err := svc.TestAccountConnection(c, account.ID, "gpt-5.4", "", "fingerprint", opts)
			require.EqualValues(t, 3, started.Load())
			require.NoError(t, err)
			if tc.fail {
				sse := rec.Body.String()
				require.Equal(t, 2, strings.Count(sse, `"candidate":`))
				require.Equal(t, 1, strings.Count(sse, `"error":"upstream returned HTTP 429"`))
				require.Contains(t, sse, `"decision":"partial"`)
				require.Contains(t, sse, `"used_outputs":2`)
				require.Contains(t, sse, `"type":"test_complete","success":true`)
				require.NotContains(t, sse, `"type":"error"`)
			}
			var samples []int64
			var failed int
			for _, line := range strings.Split(rec.Body.String(), "\n") {
				if data, ok := strings.CutPrefix(line, "data: "); ok {
					require.True(t, gjson.Valid(data))
					if gjson.Get(data, "type").String() == "fingerprint_sample" {
						n := gjson.Get(data, "data.sample").Int()
						samples = append(samples, n)
						if gjson.Get(data, "data.error").Exists() {
							failed = int(n)
						}
					}
				}
			}
			if tc.warmup {
				require.EqualValues(t, 0, samples[0])
				samples = samples[1:]
			}
			require.ElementsMatch(t, []int64{1, 2, 3}, samples)
			require.Equal(t, 1, strings.Count(rec.Body.String(), "fingerprint_result"))
			if tc.fail {
				opts.FingerprintRetry = &FingerprintRetry{RunID: fingerprintRetryID(t, rec.Body.String()), Sample: failed}
				c, rec = newTestContext()
				require.NoError(t, svc.TestAccountConnection(c, account.ID, "gpt-5.4", "", "fingerprint", opts))
				require.EqualValues(t, 4, started.Load())
				require.Contains(t, rec.Body.String(), `"decision":"scored"`)
			}
		})
	}
}

func TestAccountFingerprintFailedWarmupStopsConcurrentSamples(t *testing.T) {
	c, rec := newTestContext()
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}}
	svc, upstream := newFingerprintTestService(account, newJSONResponse(429, ""))
	err := svc.TestAccountConnection(c, 1, "gpt-5.4", "", "fingerprint", AccountTestOptions{FingerprintWarmup: true, FingerprintConcurrent: true})
	require.ErrorContains(t, err, "429")
	require.Len(t, upstream.requests, 1)
	require.NotContains(t, rec.Body.String(), "fingerprint_sample")
	require.NotContains(t, rec.Body.String(), "fingerprint_result")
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
