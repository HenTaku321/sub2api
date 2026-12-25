//go:build unit

package handler

import (
	"net/http"
	"testing"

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
			require.Equal(t, tc.capture, plans.CodexTemplateStatus() != nil)
		})
	}
}

func TestDubiasTemplateWebSocket(t *testing.T) {
	got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
		firstPayload: `{"type":"response.create","model":"gpt-5.4","stream":false,"input":[{"role":"user","content":"private material"}]}`,
		userAgent:    testStringPtr("codex_cli_rs/0.179.0"),
	})
	require.NotNil(t, got.dubiasTemplate)
	require.Equal(t, 1, got.dubiasTemplate.Messages)
}
