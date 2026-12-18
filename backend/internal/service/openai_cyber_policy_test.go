package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMarkAndGetOpsCyberPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	require.Nil(t, GetOpsCyberPolicy(c), "no mark initially")

	MarkOpsCyberPolicy(c, CyberPolicyMark{
		Code:           "cyber_policy",
		Message:        "This request was flagged for cyber policy.",
		Body:           `{"error":{"code":"cyber_policy"}}`,
		UpstreamStatus: 400,
	})

	got := GetOpsCyberPolicy(c)
	require.NotNil(t, got)
	require.Equal(t, "cyber_policy", got.Code)
	require.Equal(t, 400, got.UpstreamStatus)
}

func TestMarkOpsCyberPolicyFirstWins(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	MarkOpsCyberPolicy(c, CyberPolicyMark{Code: "cyber_policy", Message: "first"})
	MarkOpsCyberPolicy(c, CyberPolicyMark{Code: "cyber_policy", Message: "second"})
	require.Equal(t, "first", GetOpsCyberPolicy(c).Message, "first mark wins, later marks ignored")
}

func TestMarkOpsCyberPolicyNilContext(t *testing.T) {
	MarkOpsCyberPolicy(nil, CyberPolicyMark{Code: "cyber_policy"})
	require.Nil(t, GetOpsCyberPolicy(nil))
}

// TestClearOpsCyberPolicy_AllowsRemark verifies F1: after Clear, Get returns nil
// and a subsequent Mark takes effect (per-turn lifecycle in WS connections).
func TestClearOpsCyberPolicy_AllowsRemark(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	MarkOpsCyberPolicy(c, CyberPolicyMark{Message: "first", UpstreamStatus: 200})
	require.NotNil(t, GetOpsCyberPolicy(c))

	ClearOpsCyberPolicy(c)
	require.Nil(t, GetOpsCyberPolicy(c), "mark must be invisible after Clear")

	MarkOpsCyberPolicy(c, CyberPolicyMark{Message: "second", UpstreamStatus: 400})
	got := GetOpsCyberPolicy(c)
	require.NotNil(t, got, "re-mark after Clear must take effect")
	require.Equal(t, "second", got.Message)
}

func TestDetectOpenAICyberPolicy(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		hit     bool
		msg     string
	}{
		{"top-level error", `{"error":{"code":"cyber_policy","message":"flagged"}}`, true, "flagged"},
		{"response-wrapped", `{"response":{"error":{"code":"cyber_policy","message":"  bad  "}}}`, true, "bad"},
		{"case-insensitive", `{"error":{"code":"Cyber_Policy"}}`, true, ""},
		{"flat SSE error", `{"type":"error","code":"cyber_policy","message":"blocked"}`, true, "blocked"},
		{"mixed envelope", `{"error":{"code":"server_error"},"response":{"error":{"code":"cyber_policy","message":"blocked"}}}`, true, "blocked"},
		{"content_policy not cyber", `{"error":{"code":"content_policy","message":"x"}}`, false, ""},
		{"normal delta", `{"type":"response.output_text.delta","delta":"cyber"}`, false, ""},
		{"normal message", `{"message":"cyber","input":"cyber","error":null}`, false, ""},
		{"empty", ``, false, ""},
		{"upstream_error", `{"error":{"code":"upstream_error"}}`, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hit, code, msg := detectOpenAICyberPolicy([]byte(tc.payload))
			require.Equal(t, tc.hit, hit)
			if tc.hit {
				require.Equal(t, "cyber_policy", code)
				require.Equal(t, tc.msg, msg)
			}
		})
	}
}

func TestRelayCyberClassification(t *testing.T) {
	for _, tc := range []struct{ payload, code string }{
		{`{"error":{"type":"safety_error","message":"high-risk cyber activity"}}`, cyberWarning},
		{`{"error":{"type":"CyBerSecurity"}}`, cyberWarning},
		{`{"code":"cyber_policy","message":"This session is blocked by cyber-security policy"}`, cyberSessionBlocked},
		{`{"message":"该会话已被网络安全策略屏蔽，请开启新会话"}`, cyberSessionBlocked},
		{`{"error":"Cyber alert"}`, cyberWarning},
		{`{"error":{"code":"Cyber_Policy"}}`, "cyber_policy"},
		{"CYBER", cyberWarning},
		{`{"error":{"message":"invalid field"},"input":"cyber"}`, ""},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		require.Equal(t, tc.code != "", markOpenAICyberPolicyEvent(c, []byte(tc.payload), 403, nil))
		m := GetOpsCyberPolicy(c)
		require.Equal(t, tc.code == "cyber_policy", m.IsPolicyHit())
		if m != nil {
			require.Equal(t, tc.code, m.Code)
		}
	}
}

func TestRelayCyberFrameTypes(t *testing.T) {
	for _, payload := range []string{`{"error":"Cyber alert"}`, `{"type":"CYBER_security"}`, `{"type":"error","message":"网络安全策略屏蔽"}`} {
		kind, _, _ := parseOpenAIWSEventEnvelope([]byte(payload))
		require.Equal(t, "error", kind)
	}
	for _, payload := range []string{`{"message":"Cyber alert"}`, "Cyber warning"} {
		frame := normalizedCyberFrame([]byte(payload), "error")
		hit, code, _ := detectOpenAICyberPolicy(frame)
		require.True(t, hit)
		require.Equal(t, cyberWarning, code)
		require.Equal(t, payload, string(normalizedCyberFrame([]byte(payload), "response.output_text.delta")))
	}
}

func TestRelayCyberNativeProvider(t *testing.T) {
	for _, tc := range []struct {
		body      string
		status    int
		violation bool
	}{
		{`{"error":{"code":"cyber_policy","message":"rejected"}}`, 400, true},
		{`{"error":{"code":"cyber_policy","message":"该会话已被网络安全策略屏蔽"}}`, 403, false},
		{"This session is blocked by cyber-security policy", 403, false},
		{"Cyber warning", 400, false},
		{"ordinary upstream error", 0, false},
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
		resp := &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(tc.body))}
		require.Equal(t, tc.status != 0, stopRelayCyber(c, &Account{ID: 1}, resp, writeAnthropicError))
		if tc.status == 0 {
			b, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, tc.body, string(b))
			require.Nil(t, GetOpsCyberPolicy(c))
			continue
		}
		require.Equal(t, tc.status, rec.Code)
		require.Equal(t, tc.violation, GetOpsCyberPolicy(c).IsPolicyHit())
	}
}
