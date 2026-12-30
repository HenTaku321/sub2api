//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResponsesDedicatedCompactAccount(t *testing.T) {
	const ordinary = `{"model":"gpt-5.1","input":[{"role":"user","content":"hello"}]}`
	const stream = `{"model":"gpt-5.1","stream":true,"input":[{"role":"user","content":"hello"},{"type":"compaction_trigger"}]}`
	for _, tc := range []struct {
		name, path, body string
		wantID           int64
	}{
		{"legacy", "/v1/responses/compact", ordinary, 2},
		{"alias", "/responses/compact", ordinary, 2},
		{"stream", "/v1/responses", stream, 2},
		{"promoted", "/v1/responses", strings.Replace(stream, "true", "false", 1), 2},
		{"standalone", "/v1/responses/compact", ordinary, 2},
		{"normal", "/v1/responses", ordinary, 1},
		{"disabled", "/v1/responses/compact", ordinary, 1},
		{"paused", "/v1/responses/compact", ordinary, 0},
		{"upstream failure", "/v1/responses/compact", ordinary, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accounts := filteredAccounts(3)
			accounts[1].GroupIDs = []int64{99}
			if tc.name != "disabled" {
				accounts[0].Extra[service.OpenAICompactAccountIDExtraKey] = 2
			}
			accounts[1].Extra[service.OpenAICompactAccountIDExtraKey] = 3
			if tc.name == "paused" {
				accounts[1].Schedulable = false
			}
			cache := &filteredStickyCache{account: 1}
			if tc.name == "standalone" {
				cache.account = 0
			}
			originalBinding := cache.account
			f := &filteredFixture{cache: cache}
			status, contentType := 200, "application/json"
			answer := `{"id":"resp_example","status":"completed","model":"gpt-5.1","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`
			if tc.name == "stream" {
				contentType = "text/event-stream"
				answer = `data: {"type":"response.completed","response":` + answer + "}\n\n"
			}
			if tc.name == "upstream failure" {
				status = 502
				answer = `{"error":{"message":"gateway failed"}}`
			}
			upstream := newAstraProCapturedUpstream(&http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(answer))})
			h, _ := newRequestFilteredHandler(t, accounts, upstream, f)
			h.maxAccountSwitches = 3
			c, rec := newAstraProFailoverContext(t, tc.body)
			c.Request.URL.Path = tc.path
			c.Request.Header.Set("session_id", "compact-test")
			cache.key = "openai:" + h.gatewayService.GenerateSessionHash(c, []byte(tc.body))
			h.Responses(c)
			urls, ids, bodies := upstream.snapshot()
			require.Equal(t, originalBinding, cache.account)
			if tc.wantID == 0 {
				require.Empty(t, ids)
				require.Equal(t, 503, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "compact_account_unavailable")
				return
			}
			require.Equal(t, []int64{tc.wantID}, ids, rec.Body.String())
			if tc.name == "upstream failure" {
				require.GreaterOrEqual(t, rec.Code, 400)
				return
			}
			require.Equal(t, 200, rec.Code, rec.Body.String())
			require.Len(t, f.logs.created, 1)
			require.Equal(t, tc.wantID, (<-f.logs.created).AccountID)
			if tc.name == "stream" {
				require.True(t, gjson.GetBytes(bodies[0], "stream").Bool())
				require.True(t, service.HasCompactionTriggerInInput(bodies[0]))
				require.True(t, strings.HasSuffix(urls[0], "/responses"))
			} else if tc.name != "normal" {
				require.True(t, strings.HasSuffix(urls[0], "/responses/compact"))
			}
		})
	}
}
