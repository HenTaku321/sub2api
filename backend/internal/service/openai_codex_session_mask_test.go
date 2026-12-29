package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCodexSessionMaskOptIn(t *testing.T) {
	body := []byte(`{"prompt_cache_key":"orig","client_metadata":{"session_id":"orig"}}`)
	for _, account := range []*Account{
		nil,
		{Platform: PlatformOpenAI, Type: AccountTypeAPIKey},
		{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{"openai_codex_session_masking": false}},
		{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{"openai_codex_session_masking": "true"}},
		{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"openai_codex_session_masking": true}},
		{Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: map[string]any{"openai_codex_session_masking": true}},
	} {
		mask := newCodexSessionMask(nil, account)
		require.Nil(t, mask)
		out, err := mask.applyRaw(body)
		require.NoError(t, err)
		require.Same(t, &body[0], &out[0])
	}
}

func TestCodexSessionMaskSeedLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := &codexSeedDuplicateRepo{upstreamBillingProbeAccountRepo: &upstreamBillingProbeAccountRepo{}}
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	account, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name: "masked", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, SkipDefaultGroupBind: true,
		Extra: map[string]any{OpenAICodexSessionMaskingExtraKey: true},
	})
	require.NoError(t, err)
	seed := account.codexSessionMaskSeed()
	require.NotEmpty(t, seed)
	initial := newCodexSessionMask(nil, account)

	saved, err := svc.UpdateAccount(ctx, account.ID, &UpdateAccountInput{
		Extra: map[string]any{OpenAICodexSessionMaskingExtraKey: true, "other": "value"},
	})
	require.NoError(t, err)
	require.Equal(t, seed, saved.codexSessionMaskSeed())
	require.Equal(t, initial.alias("one"), newCodexSessionMask(nil, saved).alias("one"))
	rotated, err := svc.UpdateAccount(ctx, account.ID, &UpdateAccountInput{
		Extra: map[string]any{OpenAICodexSessionMaskingExtraKey: true, OpenAICodexSessionMaskSeedExtraKey: "  custom:种子  "},
	})
	require.NoError(t, err)
	require.Equal(t, "custom:种子", rotated.Extra[OpenAICodexSessionMaskSeedExtraKey])
	next := newCodexSessionMask(nil, rotated)
	require.NotEqual(t, initial.alias("one"), next.alias("one"))
	require.NotEqual(t, initial.alias("two"), next.alias("two"))
	require.NotEqual(t, next.alias("one"), next.alias("two"))
	require.Equal(t, next.alias("one"), newCodexSessionMask(nil, rotated).alias("one"))

	disabled, err := svc.UpdateAccount(ctx, account.ID, &UpdateAccountInput{
		Extra: map[string]any{OpenAICodexSessionMaskingExtraKey: false},
	})
	require.NoError(t, err)
	require.Nil(t, newCodexSessionMask(nil, disabled))
	require.Equal(t, rotated.codexSessionMaskSeed(), disabled.codexSessionMaskSeed())
	reenabled, err := svc.UpdateAccount(ctx, account.ID, &UpdateAccountInput{
		Extra: map[string]any{OpenAICodexSessionMaskingExtraKey: true},
	})
	require.NoError(t, err)
	require.Equal(t, next.alias("one"), newCodexSessionMask(nil, reenabled).alias("one"))

	duplicate, err := svc.DuplicateAccount(ctx, account.ID, "admin:1", "")
	require.NoError(t, err)
	require.True(t, duplicate.IsOpenAICodexSessionMaskingEnabled())
	require.NotEmpty(t, duplicate.codexSessionMaskSeed())
	require.NotEqual(t, rotated.codexSessionMaskSeed(), duplicate.codexSessionMaskSeed())

	for _, invalid := range []any{"  ", "a\nb", strings.Repeat("a", 129), nil, 42} {
		_, err := svc.UpdateAccount(ctx, account.ID, &UpdateAccountInput{
			Extra: map[string]any{OpenAICodexSessionMaskingExtraKey: true, OpenAICodexSessionMaskSeedExtraKey: invalid},
		})
		require.Error(t, err)
	}
	unchanged, err := svc.GetAccount(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, "custom:种子", unchanged.codexSessionMaskSeed())
}

func TestCodexSessionMaskHTTP(t *testing.T) {
	const turn = `{"session_id":"parent","thread_id":"parent","turn_id":"turn","counter":9007199254740993}`
	const request = `{"model":"gpt-5.1","stream":false,"input":[{"role":"user","content":"parent"}],"prompt_cache_key":"parent","client_metadata":{"session_id":"child","thread_id":"parent","x-codex-turn-metadata":"{\"session_id\":\"child\",\"window_id\":\"parent\"}"}}`
	forward := func(accountID, keyID int64, passthrough, enabled bool, seed string) string {
		t.Helper()
		account := &Account{
			ID: accountID, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
			Credentials: map[string]any{"api_key": "synthetic-key"},
			Extra: map[string]any{
				"openai_passthrough":               passthrough,
				OpenAICodexSessionMaskingExtraKey:  enabled,
				OpenAICodexSessionMaskSeedExtraKey: seed,
			},
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Set("api_key", &APIKey{ID: keyID})
		c.Request.Header.Set("User-Agent", "codex_cli_rs/0.180.0")
		for _, name := range []string{"session-id", "session_id", "thread-id", "x-client-request-id", "x-codex-window-id", "conversation_id"} {
			c.Request.Header.Set(name, "parent")
		}
		c.Request.Header.Set(openAIWSTurnMetadataHeader, turn)
		originalHeaders := c.Request.Header.Clone()
		body := []byte(request)
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"resp_test","model":"gpt-5.1","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)),
		}}
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream, toolCorrector: NewCodexToolCorrector()}
		_, err := svc.Forward(context.Background(), c, account, body)
		require.NoError(t, err)
		require.Equal(t, originalHeaders, c.Request.Header)
		require.Equal(t, request, string(body))
		require.NotNil(t, upstream.lastReq)
		h := upstream.lastReq.Header
		out := upstream.lastBody
		parent := h.Get("session-id")
		child := gjson.GetBytes(out, "client_metadata.session_id").String()
		if enabled {
			require.Len(t, parent, 36)
			require.Len(t, child, 36)
		} else {
			require.Equal(t, "parent", parent)
			require.Equal(t, "child", child)
		}
		require.NotEqual(t, parent, child)
		require.Equal(t, parent, h.Get("session_id"))
		require.Equal(t, parent, gjson.GetBytes(out, "prompt_cache_key").String())
		require.Equal(t, parent, gjson.Get(h.Get(openAIWSTurnMetadataHeader), "session_id").String())
		require.Equal(t, "9007199254740993", gjson.Get(h.Get(openAIWSTurnMetadataHeader), "counter").Raw)
		inner := gjson.GetBytes(out, "client_metadata.x-codex-turn-metadata").String()
		require.Equal(t, child, gjson.Get(inner, "session_id").String())
		require.Equal(t, "parent", gjson.Get(inner, "window_id").String())
		for _, name := range []string{"thread-id", "x-client-request-id", "x-codex-window-id", "conversation_id"} {
			require.Equal(t, "parent", h.Get(name), name)
		}
		require.Equal(t, "parent", gjson.GetBytes(out, "input.0.content").String())
		require.Equal(t, "parent", gjson.GetBytes(out, "client_metadata.thread_id").String())
		require.Equal(t, int64(len(out)), upstream.lastReq.ContentLength)
		return parent
	}
	forward(11, 77, true, false, "first")
	alias := forward(11, 77, false, true, "first")
	require.Equal(t, alias, forward(11, 77, true, true, "first"))
	require.NotEqual(t, alias, forward(12, 77, false, true, "first"))
	require.NotEqual(t, alias, forward(11, 78, false, true, "first"))
	rotated := forward(11, 77, false, true, "replacement")
	require.NotEqual(t, alias, rotated)
	require.Equal(t, rotated, forward(11, 77, true, true, "replacement"))
}

func TestCodexSessionMaskCacheKeys(t *testing.T) {
	account := passthroughLifecycleAccount()
	account.Extra["openai_codex_session_masking"] = true
	mask := newCodexSessionMask(nil, account)
	for _, input := range []string{
		`{"prompt_cache_key":"independent","input":"orig"}`,
		`{"client_metadata":{"session_id":123,"x-codex-turn-metadata":"not-json"},"prompt_cache_key":123}`,
		`{"input":[{"session_id":"orig"}],"previous_response_id":"orig"}`,
	} {
		out, err := mask.applyRaw([]byte(input))
		require.NoError(t, err)
		require.Equal(t, input, string(out))
	}
	body := []byte(`{"client_metadata":{"session_id":"orig"},"prompt_cache_key":"orig","previous_response_id":"orig"}`)
	out, err := mask.applyRaw(body)
	require.NoError(t, err)
	require.Equal(t, "orig", gjson.GetBytes(out, "previous_response_id").String())
	require.Equal(t, mask.alias("orig"), gjson.GetBytes(out, "prompt_cache_key").String())
	retry, err := mask.applyRaw(body)
	require.NoError(t, err)
	require.Equal(t, out, retry)
	custom, err := mask.applyRaw([]byte(`{"client_metadata":{"session_id":"orig"},"prompt_cache_key":"custom"}`))
	require.NoError(t, err)
	require.Equal(t, "custom", gjson.GetBytes(custom, "prompt_cache_key").String())
	require.Equal(t, mask.alias("orig"), gjson.GetBytes(custom, "client_metadata.session_id").String())
}

func TestCodexSessionMaskWSRetryAndPool(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := passthroughLifecycleAccount()
	account.Extra["openai_codex_session_masking"] = true
	account.Extra[OpenAICodexSessionMaskSeedExtraKey] = "before"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	c.Request.Header.Set("session_id", "parent")
	c.Set("api_key", &APIKey{ID: 11})
	mask := newCodexSessionMask(c, account)
	source := map[string]any{"session_id": "child"}
	request := map[string]any{"client_metadata": source, "prompt_cache_key": "parent"}
	for range 2 {
		payload := svc.buildOpenAIWSCreatePayload(request, account)
		mask.applyWSMetadata(payload, `{"session_id":"parent"}`)
		require.Equal(t, mask.alias("parent"), payload["prompt_cache_key"])
		cm := payload["client_metadata"].(map[string]any)
		require.Equal(t, mask.alias("child"), cm["session_id"])
		require.Equal(t, mask.alias("parent"), gjson.Get(cm[openAIWSTurnMetadataHeader].(string), "session_id").String())
	}
	require.Equal(t, map[string]any{"session_id": "child"}, source)
	require.Equal(t, "parent", request["prompt_cache_key"])

	headers := c.Request.Header.Clone()
	mask.applyHeaders(headers)
	key := normalizeOpenAIWSHandshakeCompatibility(account, headers)
	c.Set("api_key", &APIKey{ID: 12})
	other := c.Request.Header.Clone()
	newCodexSessionMask(c, account).applyHeaders(other)
	require.NotEqual(t, key, normalizeOpenAIWSHandshakeCompatibility(account, other))
	require.NotEqual(t, normalizeOpenAIWSHandshakeCompatibility(account, nil), normalizeOpenAIWSHandshakeCompatibility(passthroughLifecycleAccount(), nil))

	before := normalizeOpenAIWSHandshakeCompatibility(account, nil)
	account.Extra[OpenAICodexSessionMaskSeedExtraKey] = "after"
	require.NotEqual(t, before, normalizeOpenAIWSHandshakeCompatibility(account, nil), "rotate even for body-only session IDs")
	c.Set("api_key", &APIKey{ID: 11})
	newHeaders := c.Request.Header.Clone()
	newCodexSessionMask(c, account).applyHeaders(newHeaders)
	require.NotEqual(t, headers.Get("session_id"), newHeaders.Get("session_id"))
	require.NotEqual(t, key, normalizeOpenAIWSHandshakeCompatibility(account, newHeaders))
}

func TestCodexSessionMaskWebSocket(t *testing.T) {
	const frame = `{"type":"response.create","model":"gpt-5.1","stream":false,"prompt_cache_key":"root-session","client_metadata":{"session_id":"root-session","x-codex-turn-metadata":"{\"session_id\":\"root-session\",\"thread_id\":\"thread\"}"}}`
	const done = `{"type":"response.completed","response":{"id":"resp_one","model":"gpt-5.1","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`
	for _, mode := range []string{OpenAIWSIngressModeCtxPool, OpenAIWSIngressModePassthrough, OpenAIWSIngressModeHTTPBridge} {
		t.Run(mode, func(t *testing.T) {
			cfg := passthroughLifecycleConfig()
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
			account := passthroughLifecycleAccount()
			account.Extra["openai_codex_session_masking"] = true
			account.Extra[OpenAICodexSessionMaskSeedExtraKey] = "ws-test"
			account.Extra["openai_apikey_responses_websockets_v2_mode"] = mode
			upstream := newStagedPassthroughConn()
			svc := newPassthroughLifecycleService(cfg, upstream)
			capture := &openAIWSCaptureDialer{conn: &openAIWSCaptureConn{events: [][]byte{[]byte(done)}}}
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(capture)
			defer pool.Close()
			svc.openaiWSPool = pool
			bridge := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader("data: " + done + "\n\ndata: [DONE]\n\n")),
			}}
			svc.httpUpstream = bridge
			server, serverErr := startPassthroughLifecycleServer(t, context.Background(), svc, account)
			defer server.Close()
			client := dialOpenAIWSExecutionScopeClient(t, server.URL, "thread")
			defer client.CloseNow()
			want := newCodexSessionMask(nil, account).alias("root-session")
			check := func(out []byte) {
				t.Helper()
				require.Equal(t, want, gjson.GetBytes(out, "client_metadata.session_id").String())
				require.Equal(t, want, gjson.GetBytes(out, "prompt_cache_key").String())
				inner := gjson.GetBytes(out, "client_metadata.x-codex-turn-metadata").String()
				require.Equal(t, want, gjson.Get(inner, "session_id").String())
				require.Equal(t, "thread", gjson.Get(inner, "thread_id").String())
			}
			writeOpenAIWSExecutionScopeRequest(t, client, frame)
			if mode == OpenAIWSIngressModePassthrough {
				check(requirePassthroughUpstreamWrite(t, upstream, 3*time.Second))
				upstream.Send(done)
				readOpenAIWSExecutionScopeEvent(t, client)
				writeOpenAIWSExecutionScopeRequest(t, client, frame)
				check(requirePassthroughUpstreamWrite(t, upstream, 3*time.Second))
				upstream.Send(strings.Replace(done, "resp_one", "resp_two", 1))
			}
			readOpenAIWSExecutionScopeEvent(t, client)
			_ = client.Close(coderws.StatusNormalClosure, "done")
			select {
			case err := <-serverErr:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("websocket proxy did not stop")
			}
			switch mode {
			case OpenAIWSIngressModeCtxPool:
				check(captureOpenAIWSWrite(t, capture.conn, 0))
				require.Equal(t, want, capture.lastHeaders.Get("session-id"))
				require.Equal(t, want, capture.lastHeaders.Get("session_id"))
				require.Equal(t, want, gjson.Get(capture.lastHeaders.Get(openAIWSTurnMetadataHeader), "session_id").String())
			case OpenAIWSIngressModeHTTPBridge:
				check(bridge.lastBody)
				require.Equal(t, want, bridge.lastReq.Header.Get("session-id"))
			}
		})
	}
}
