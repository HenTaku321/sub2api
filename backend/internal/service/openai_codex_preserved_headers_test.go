package service

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Exercise the final outbound request, including authentication replacement and
// compact negotiation, rather than only checking whitelist membership.
func TestOpenAICodexPreservedHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	account := &Account{ID: 788, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	body := []byte(`{"model":"gpt-6-astra","input":[],"stream":true,"store":false}`)
	for _, passthrough := range []bool{false, true} {
		for _, compact := range []bool{false, true} {
			t.Run(fmt.Sprintf("passthrough=%v/compact=%v", passthrough, compact), func(t *testing.T) {
				for _, suffix := range []string{"first", "second"} {
					path := "/v1/responses"
					if compact {
						path += "/compact"
					}
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
					expected := map[string][]string{
						"session-id":          {"session-" + suffix},
						"thread-id":           {"thread-" + suffix},
						"x-client-request-id": {"request-" + suffix},
						"session_id":          {"legacy-" + suffix},
						"User-Agent":          {"codex-tui/0.167.2"},
						"originator":          {"codex-tui"},
					}
					for key, values := range expected {
						for _, value := range values {
							c.Request.Header.Add(key, value)
						}
					}
					c.Request.Header.Add("Accept", "text/event-stream")
					c.Request.Header.Add("Accept", "application/json;q=0.5")
					c.Request.Header.Set("Authorization", "Bearer downstream-secret")
					c.Request.Header.Set("Cookie", "unrelated=private")
					c.Request.Header.Set("X-Api-Key", "downstream-key")
					c.Request.Header.Set("X-Unrelated", "not-allowed")
					var req *http.Request
					var err error
					if passthrough {
						req, err = svc.buildUpstreamRequestOpenAIPassthrough(c.Request.Context(), c, account, body, "upstream-test-token")
					} else {
						req, err = svc.buildUpstreamRequest(c.Request.Context(), c, account, body, "upstream-test-token", true, "", true)
					}
					require.NoError(t, err)
					for key, values := range expected {
						require.Equal(t, values, req.Header.Values(key), key)
					}
					if compact {
						require.Equal(t, []string{"application/json"}, req.Header.Values("Accept"))
					} else {
						require.Equal(t, c.Request.Header.Values("Accept"), req.Header.Values("Accept"))
					}
					require.Equal(t, "Bearer upstream-test-token", req.Header.Get("Authorization"))
					for _, key := range []string{"Cookie", "X-Api-Key", "X-Unrelated"} {
						require.Empty(t, req.Header.Values(key), key)
					}
					actual, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					require.NoError(t, req.Body.Close())
					require.Equal(t, body, actual)
				}
			})
		}
	}
}
