package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// TestDiagnostic is safe to send to the admin UI and retain in plan history.
// Never attach a response body, URL, raw transport error or full header map.
type TestDiagnostic struct {
	Stage      string `json:"stage"`
	Sample     int    `json:"sample,omitempty"`
	Completed  int    `json:"completed"`
	HTTP       int    `json:"http_status,omitempty"`
	ErrorType  string `json:"error_type,omitempty"`
	Code       string `json:"code,omitempty"`
	Message    string `json:"message,omitempty"`
	RequestID  string `json:"request_id,omitempty"`
	RetryAfter string `json:"retry_after,omitempty"`
	Reset      string `json:"reset,omitempty"`
	Elapsed    int64  `json:"elapsed_ms"`
	started    time.Time
	secrets    []string
}

const diagnosticKey = "account_test_diagnostic"

func newTestDiagnostic(stage string, secrets ...string) *TestDiagnostic {
	return &TestDiagnostic{Stage: stage, started: time.Now(), secrets: secrets}
}

// A relay can echo rejected input, including the effective credential after
// account header overrides. Only use these values for redaction.
func (d *TestDiagnostic) protectRequest(req *http.Request) {
	for key, values := range req.Header {
		name := strings.ToLower(key)
		if strings.Contains(name, "auth") || strings.Contains(name, "key") || strings.Contains(name, "token") || strings.Contains(name, "cookie") || strings.Contains(name, "signature") {
			for _, value := range values {
				d.secrets = append(d.secrets, value)
				if _, token, ok := strings.Cut(value, " "); ok {
					d.secrets = append(d.secrets, token)
				}
			}
		}
	}
}

func (d *TestDiagnostic) Error() string {
	msg := d.Message
	if msg == "" {
		msg = d.Code
	}
	if d.HTTP >= 300 {
		return strings.TrimSuffix(fmt.Sprintf("upstream returned HTTP %d: %s", d.HTTP, msg), ": ")
	}
	if msg == "" {
		return "upstream request failed"
	}
	return msg
}

var testSecret = regexp.MustCompile(`(?i)(?:bearer|basic)\s+\S+|\b(?:sk-|sess-|eyJ)[a-zA-Z0-9._-]+|https?://\S+`)
var testPayload = regexp.MustCompile(`(?i)(?:^|[\s{,])['"]?(?:input|prompt|messages|instructions|content|output_text|request_body|cookie|set-cookie)['"]?\s*[:=]`)

func (d *TestDiagnostic) clean(v string) string {
	if v == "" {
		return ""
	}
	if loc := testPayload.FindStringIndex(v); loc != nil {
		v = v[:loc[0]] + " ***"
	}
	for _, secret := range d.secrets {
		if secret == "" {
			continue
		}
		v = strings.ReplaceAll(v, secret, "***")
		if strings.Contains(v, `\`) && strings.ContainsAny(secret, "\n\r\t\\\"") {
			escaped, _ := json.Marshal(secret)
			v = strings.ReplaceAll(v, string(escaped[1:len(escaped)-1]), "***")
		}
		// Also catch a truncated echo of a longer prompt or reply.
		if len(secret) > 32 {
			if at := strings.Index(v, secret[:32]); at >= 0 {
				v = v[:at] + "***"
			}
		}
	}
	v = testSecret.ReplaceAllString(v, "***")
	v = logredact.RedactText(v, "authorization", "api_key", "api-key", "cookie", "password", "token", "secret", "session_key", "private_key")
	// PostgreSQL JSONB rejects even escaped NULs. Keep the rest of the run.
	v = strings.Join(strings.FieldsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	return strings.ToValidUTF8(truncateString(v, 512), "")
}

func (d *TestDiagnostic) response(resp *http.Response) {
	d.HTTP = resp.StatusCode
	h := resp.Header
	d.RequestID = d.clean(h.Get("X-Request-ID"))
	if d.RequestID == "" {
		d.RequestID = d.clean(h.Get("Request-ID"))
	}
	d.RetryAfter = d.clean(h.Get("Retry-After"))
	for _, k := range []string{"X-RateLimit-Reset-Requests", "X-RateLimit-Reset", "X-RateLimit-Reset-Tokens"} {
		if v := h.Get(k); v != "" {
			d.Reset = d.clean(v)
			break
		}
	}
	if d.HTTP == http.StatusOK {
		d.Stage = "stream"
	} else {
		d.Stage = "http"
	}
}

func (d *TestDiagnostic) parse(body []byte) {
	if !gjson.ValidBytes(body) {
		return
	}
	root := gjson.ParseBytes(body)
	field := func(paths ...string) string {
		for _, path := range paths {
			v := root.Get(path)
			if v.Type == gjson.String || v.Type == gjson.Number {
				if s := d.clean(v.String()); s != "" {
					return s
				}
			}
		}
		return ""
	}
	d.ErrorType = field("response.error.type", "error.type", "type")
	d.Code = field("response.error.code", "error.code", "code", "response.incomplete_details.reason", "incomplete_details.reason")
	d.Message = field("response.error.message", "error.message", "message", "error")
	if d.RequestID == "" {
		d.RequestID = field("request_id", "error.request_id", "response.error.request_id", "response.request_id")
	}
	if d.RetryAfter == "" {
		d.RetryAfter = field("error.retry_after", "retry_after", "error.resets_in_seconds", "response.error.retry_after", "response.error.resets_in_seconds")
	}
	if d.Reset == "" {
		d.Reset = field("error.resets_at", "resets_at", "reset_at", "response.error.resets_at")
	}
}

func (d *TestDiagnostic) httpError(prefix string) string {
	msg := fmt.Sprintf("%s returned %d", prefix, d.HTTP)
	if d.Message != "" {
		return msg + ": " + d.Message
	}
	return msg
}

func (d *TestDiagnostic) transport(err error) error {
	d.Stage = "network"
	d.Message = "upstream request failed"
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		d.Code = "timeout"
		d.Message = "upstream request timed out: context deadline exceeded"
	case errors.Is(err, context.Canceled):
		return context.Canceled
	}
	return d
}

func readTestErrorBody(r io.Reader) []byte {
	b, _ := io.ReadAll(io.LimitReader(r, 64<<10))
	return b
}

func (s *AccountTestService) sendDiagnostic(c *gin.Context, d *TestDiagnostic, msg string) error {
	d.Elapsed = time.Since(d.started).Milliseconds()
	d.secrets = nil
	if msg == "" {
		msg = d.Error()
	}
	logAccountTestError(c, msg)
	s.sendEvent(c, TestEvent{Type: "error", Error: msg, Data: d})
	return errors.New(msg)
}

func (s *AccountTestService) streamTestError(c *gin.Context, raw, fallback string) error {
	d, _ := c.Get(diagnosticKey)
	diag, _ := d.(*TestDiagnostic)
	if diag == nil {
		diag = newTestDiagnostic("stream")
	}
	diag.parse([]byte(raw))
	if diag.Message == "" {
		diag.Message = fallback
	}
	return s.sendDiagnostic(c, diag, "")
}
