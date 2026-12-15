//go:build unit

package handler

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIResponsesImageSizeLimitFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const image = "data:image/png;base64,AA=="
	const request = `{"model":"gpt-6-astra","stream":%t,"input":[{"role":"user","content":[{"type":"input_image","image_url":"` + image + `"}]}]}`
	rejection := func(limit int) *http.Response {
		body := fmt.Sprintf(`{"error":{"message":"model \"gpt-6-astra\" rejects images larger than %d bytes (got 2170364 bytes)","type":"invalid_request_error","code":"image_too_large","param":"input[0]"}}`, limit)
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}
	}
	for _, tc := range []struct {
		name        string
		passthrough bool
		rejectBoth  bool
		keepalive   bool
	}{
		{"native", false, false, false},
		{"passthrough", true, false, false},
		{"exhausted", false, true, false},
		{"passthrough_exhausted", true, true, false},
		{"after_keepalive", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			second := astra200()
			if tc.rejectBoth {
				second = rejection(2097152)
			}
			upstream := newAstraProCapturedUpstream(rejection(1048576), second)
			h := newOpenAIResponsesFailoverTestHandler(t, upstream, func(accounts []service.Account) {
				for i := range accounts {
					accounts[i].Type = service.AccountTypeAPIKey
					accounts[i].Credentials = map[string]any{
						"api_key":                      "test-key",
						"pool_mode":                    true,
						"same_account_retry_enabled":   true,
						"pool_mode_retry_count":        float64(2),
						"pool_mode_retry_status_codes": []any{float64(400)},
						"custom_error_codes_enabled":   true,
						"custom_error_codes":           []any{float64(429)},
					}
					accounts[i].Extra = map[string]any{"openai_passthrough": tc.passthrough, "openai_responses_supported": true}
				}
			})
			c, rec := newAstraProFailoverContext(t, fmt.Sprintf(request, tc.keepalive))
			if tc.keepalive {
				_, err := c.Writer.WriteString(": keepalive\n\n")
				require.NoError(t, err)
				c.Writer.Flush()
			}

			h.Responses(c)

			_, ids, bodies := upstream.snapshot()
			require.Equal(t, []int64{1, 2}, ids)
			for _, body := range bodies {
				require.Equal(t, image, gjson.GetBytes(body, "input.0.content.0.image_url").String())
			}
			switch {
			case !tc.rejectBoth:
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, "completed", gjson.GetBytes(rec.Body.Bytes(), "status").String())
			case tc.keepalive:
				require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed\n"))
				require.Contains(t, rec.Body.String(), `"code":"image_too_large"`)
				require.Contains(t, rec.Body.String(), "2097152 bytes (got 2170364 bytes)")
			default:
				require.Equal(t, http.StatusBadRequest, rec.Code)
				response := gjson.GetBytes(rec.Body.Bytes(), "error")
				require.Equal(t, `model "gpt-6-astra" rejects images larger than 2097152 bytes (got 2170364 bytes)`, response.Get("message").String())
				require.Equal(t, "image_too_large", response.Get("code").String())
				require.Equal(t, "input[0]", response.Get("param").String())
			}
		})
	}
}

func TestOpenAIImageSizeLimitErrorRules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const safeMessage = "[upstream] rejects images larger than 1 MB"
	failure := &service.UpstreamFailoverError{
		StatusCode:    http.StatusBadRequest,
		Reason:        service.GatewayFailureReason("openai_image_size_limit"),
		ResponseBody:  []byte(`{"error":{"message":"example.test rejects images larger than 1 MB"}}`),
		ClientMessage: safeMessage,
	}
	for _, passthrough := range []bool{false, true} {
		rule := newBodyLimitPassthroughRule(http.StatusUnprocessableEntity, "Please resize your image")
		rule.ErrorCodes = []int{http.StatusBadRequest}
		rule.PassthroughBody = passthrough
		h := newBodyLimitPassthroughHandler(t, rule)
		c, rec := newAstraProFailoverContext(t, "{}")
		h.handleFailoverExhausted(c, failure, false)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		want := *rule.CustomMessage
		if passthrough {
			want = safeMessage
		}
		require.Equal(t, want, gjson.GetBytes(rec.Body.Bytes(), "error.message").String())
	}
	c, rec := newAstraProFailoverContext(t, "{}")
	(&OpenAIGatewayHandler{}).handleAnthropicFailoverExhausted(c, failure, false)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "error", gjson.GetBytes(rec.Body.Bytes(), "type").String())
	require.Equal(t, safeMessage, gjson.GetBytes(rec.Body.Bytes(), "error.message").String())
}
