//go:build unit

package handler

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDubiasTemplateHTTP(t *testing.T) {
	const body = `{"model":"gpt-6-astra","stream":false,"input":[{"role":"user","content":"private material"}],"reasoning":{"mode":"pro","effort":"max"}}`
	for _, tc := range []struct {
		name, path, ua string
		fail, capture  bool
	}{
		{"successful", "/v1/responses", "codex_cli_rs/0.179.0", false, true},
		{"non-codex", "/v1/responses", "browser", false, false},
		{"subpath", "/v1/responses/other", "codex_cli_rs/0.179.0", false, false},
		{"failed", "/v1/responses", "codex_cli_rs/0.179.0", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newAstraProCapturedUpstream(astra200())
			if tc.fail {
				upstream = newAstraProCapturedUpstream(astra403(), astra403())
			}
			h := newOpenAIResponsesFailoverTestHandler(t, upstream)
			tests := &service.AccountTestService{}
			tests.SetOpenAIGatewayService(h.gatewayService)
			plans := service.NewDubiasService(nil, tests)
			c, rec := newAstraProFailoverContext(t, body)
			c.Request.URL.Path = tc.path
			c.Request.Header.Set("User-Agent", tc.ua)
			h.Responses(c)
			if tc.fail {
				require.NotEqual(t, http.StatusOK, rec.Code)
			} else if tc.name != "subpath" {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
			status, _ := plans.CodexTemplateStatus()
			require.Equal(t, tc.capture, status != nil)
		})
	}
}

func TestDubiasTemplateTextWithOptionalImageTool(t *testing.T) {
	const body = `{"model":"gpt-6-astra","stream":false,"tools":[{"type":"image_generation"}],"tool_choice":"auto","input":[{"role":"user","content":"hello"}]}`
	h := newOpenAIResponsesFailoverTestHandler(t, newAstraProCapturedUpstream(astra200()))
	tests := &service.AccountTestService{}
	tests.SetOpenAIGatewayService(h.gatewayService)
	c, rec := newAstraProFailoverContext(t, body)
	key, ok := middleware.GetAPIKeyFromContext(c)
	require.True(t, ok)
	key.Group.AllowImageGeneration = true
	c.Request.Header.Set("User-Agent", "codex-tui/0.180.0")
	h.Responses(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	status, reason := service.NewDubiasService(nil, tests).CodexTemplateStatus()
	require.NotNil(t, status, reason)
}

func TestDubiasTemplateDelegatedResponses(t *testing.T) {
	h := newCompositePoolMessagesHarness(t, []*service.Account{poolOpenAIAccount(44101, 41011, 0)})
	h.openAIUpstream.respond = func(compositePoolUpstreamCall, int) *http.Response {
		return openAIResponsesOKResponse("gpt-5.4", 5, 3)
	}
	tests := &service.AccountTestService{}
	tests.SetOpenAIGatewayService(h.handler.openAIGatewayService)
	const body = `{"model":"my-model","stream":false,"input":[{"role":"user","content":"hello"}]}`
	c, rec := h.newRequest(t, "/v1/responses", body, service.PlatformAnthropic, service.PlatformOpenAI)
	c.Request.Header.Set("User-Agent", "codex_cli_rs/0.180.0")
	h.handler.Responses(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	status, reason := service.NewDubiasService(nil, tests).CodexTemplateStatus()
	require.NotNil(t, status, reason)
	require.Equal(t, 5, status.InputTokens)
}

func TestDubiasTemplateWebSocket(t *testing.T) {
	got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
		firstPayload: `{"type":"response.create","model":"gpt-5.4","stream":false,"input":[{"role":"user","content":"private material"}]}`,
		userAgent:    testStringPtr("codex_cli_rs/0.179.0"),
	})
	require.NotNil(t, got.dubiasTemplate)
	require.Equal(t, 1, got.dubiasTemplate.Messages)
}
