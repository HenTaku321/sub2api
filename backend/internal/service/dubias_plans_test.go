//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func dubiasTestAccount() *Account {
	return &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "private-test-key", "base_url": "https://relay.example/v1"}}
}

func TestDubiasRunKeepsPartialSamplesOn429(t *testing.T) {
	account := dubiasTestAccount()
	svc, _ := newFingerprintTestService(account)
	previous := &DubiasBaseline{Model: "previous"}
	p := &DubiasPlan{AccountID: account.ID, ModelID: "gpt-5.4", LastScored: previous, DubiasOptions: DubiasOptions{Warmup: true, UseCodex: true}}
	calls := 0
	svc.httpUpstream = fingerprintConcurrentUpstream{request: func(req *http.Request, _ string) (*http.Response, error) {
		calls++
		if calls == 1 {
			return newJSONResponse(200, `{"output_text":"private warmup answer","usage":{"input_tokens":4644,"input_tokens_details":{"cached_tokens":0}}}`), nil
		}
		if calls < 4 {
			return newJSONResponse(200, `{"output_text":"private sample answer"}`), nil
		}
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		prompt := gjson.GetBytes(payload, "input.2.content.0.text").String()
		if prompt == "" {
			t.Error("expected a Codex input message")
		}
		msg := "Quota reached: private-test-key private warmup answer " + prompt + " https://relay.example/sensitive"
		response, _ := json.Marshal(map[string]any{"error": map[string]any{"message": msg, "code": "rate_limit_exceeded", "type": "rate_limit_error"}, "extra": "sensitive body"})
		resp := newJSONResponse(429, string(response))
		resp.Header.Set("Retry-After", "30")
		resp.Header.Set("X-Request-ID", "req-1234")
		resp.Header.Set("X-RateLimit-Reset-Requests", "20s")
		resp.Header.Set("Set-Cookie", "sensitive-cookie")
		return resp, nil
	}}
	run := svc.runDubias(t.Context(), p)
	require.Equal(t, 4, calls)
	require.Equal(t, "failed", run.Status)
	require.Contains(t, run.Error, "Dubias (3/3): upstream returned HTTP 429: Quota reached")
	require.Len(t, run.Samples, 4)
	require.NotNil(t, run.Samples[3].Diagnostic)
	require.Equal(t, "rate_limit_exceeded", run.Samples[3].Diagnostic.Code)
	require.Equal(t, 4644, *run.Samples[0].InputTokens)
	require.Zero(t, *run.Samples[0].CachedTokens)
	d := run.Diagnostic
	require.NotNil(t, d)
	require.Equal(t, "http", d.Stage)
	require.Equal(t, 429, d.HTTP)
	require.Equal(t, 3, d.Sample)
	require.Equal(t, 2, d.Completed)
	require.Equal(t, "req-1234", d.RequestID)
	require.Equal(t, "30", d.RetryAfter)
	require.Equal(t, "20s", d.Reset)
	require.Equal(t, "rate_limit_exceeded", d.Code)
	require.Equal(t, "rate_limit_error", d.ErrorType)
	require.Equal(t, "Quota reached: *** *** *** ***", d.Message)
	require.Empty(t, d.secrets)
	encoded, err := json.Marshal(run)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "private")
	require.NotContains(t, string(encoded), "sensitive")
	require.Same(t, previous, p.LastScored)
	repo := svc.accountRepo.(*openAIAccountTestRepo)
	require.Zero(t, repo.rateLimitedID)
	require.Zero(t, repo.setErrorID)
	require.Zero(t, repo.clearedErrorID)
	require.Empty(t, repo.updatedExtra)
}

func TestDubiasPartialRankingKeepsSampleDiagnosticsAndBaseline(t *testing.T) {
	const failed = `data: {"type":"response.failed","response":{"error":{"code":"upstream_error","message":"Upstream service temporarily unavailable private-test-key"}}}`
	valid := fmt.Sprintf(`{"output_text":%q}`, strings.Repeat("17, 285, 104, 337, ", 84))
	for _, tc := range []struct {
		name   string
		bodies []string
		used   int
	}{
		{"last fails", []string{valid, valid, failed}, 2},
		{"continue after failures", []string{failed, failed, valid}, 1},
		{"short reply", []string{valid, `{"output_text":"short"}`, valid}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := &DubiasBaseline{Model: "previous"}
			plan := &DubiasPlan{AccountID: 1, ModelID: "gpt-5.4", LastScored: previous, DubiasOptions: DubiasOptions{Warmup: true}}
			responses := []*http.Response{newJSONResponse(200, `{"output_text":"warmup"}`)}
			for _, body := range tc.bodies {
				responses = append(responses, newJSONResponse(200, body))
			}
			svc, upstream := newFingerprintTestService(dubiasTestAccount(), responses...)
			run := svc.runDubias(t.Context(), plan)
			require.Len(t, upstream.requests, 4)
			require.Empty(t, svc.fingerprintRetries.runs)
			require.Len(t, run.Samples, 4)
			require.Equal(t, "partial", run.Status, run.Error)
			require.Empty(t, run.Error)
			require.Nil(t, run.Diagnostic)
			require.Equal(t, tc.used, run.Ranking.Used)
			require.Len(t, run.Ranking.Results, 3)
			for _, candidate := range run.Ranking.Results {
				require.Nil(t, candidate.Probability)
			}
			for i, body := range tc.bodies {
				sample := run.Samples[i+1]
				require.Equal(t, i+1, sample.Sample)
				if body != failed {
					require.Empty(t, sample.Error)
					continue
				}
				require.Equal(t, "Upstream service temporarily unavailable ***", sample.Error)
				d := sample.Diagnostic
				require.NotNil(t, d)
				require.Equal(t, sample.Elapsed, d.Elapsed)
				require.Equal(t, sample.Sample, d.Sample)
				require.Equal(t, "stream", d.Stage)
				require.Equal(t, 200, d.HTTP)
				require.Equal(t, "response.failed", d.ErrorType)
				require.Equal(t, "upstream_error", d.Code)
				require.Empty(t, d.secrets)
			}
			require.Same(t, previous, plan.LastScored)
			require.False(t, run.ModelChanged || run.FamilyChanged || run.BankChanged)
		})
	}
}

func TestDubiasRunComparesOnlyValidScores(t *testing.T) {
	p := &DubiasPlan{AccountID: 1, ModelID: "gpt-5.4"}
	execute := func(reply string) DubiasRun {
		body := fmt.Sprintf(`{"output_text":%q}`, reply)
		svc, _ := newFingerprintTestService(dubiasTestAccount(), newJSONResponse(200, body), newJSONResponse(200, body), newJSONResponse(200, body))
		return svc.runDubias(t.Context(), p)
	}
	first := execute(strings.Repeat("17, 285, 104, 337, ", 84))
	require.Equal(t, "scored", first.Status, first.Error)
	require.Len(t, first.Ranking.Results, 3)
	require.Nil(t, first.Previous)
	require.Equal(t, first.Ranking.Results[0].Model, p.LastScored.Model)
	baseline := p.LastScored
	short := execute("No numbers here")
	require.Equal(t, "unscorable", short.Status)
	require.Same(t, baseline, p.LastScored)
	require.False(t, short.ModelChanged)
	// Reuse the actual ranking to avoid assuming a stable identity across random challenges.
	for _, tc := range []struct{ model, family, bank bool }{{}, {true, false, false}, {true, true, true}, {false, false, true}} {
		prev := *baseline
		if tc.model {
			prev.Model = "other-model"
		}
		if tc.family {
			prev.FamilyID = "other-family"
		}
		if tc.bank {
			prev.BuiltAt = "old"
		}
		p.LastScored = &prev
		run := DubiasRun{Status: "scored", Ranking: first.Ranking}
		run.compare(p)
		require.Equal(t, &prev, run.Previous)
		require.Equal(t, tc.model, run.ModelChanged)
		require.Equal(t, tc.family, run.FamilyChanged)
		require.Equal(t, tc.bank, run.BankChanged)
		require.Equal(t, baseline, p.LastScored)
	}
}

func TestDubiasStreamAndTransportDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, body, code, stage string
		chat                    bool
	}{
		{"failed", "event: response.failed\ndata: " + `{"response":{"error":{"type":"rate_limit_error","code":"quota","message":"slow down private-test-key","retry_after":12}}}`, "quota", "stream", false},
		{"chat", `data: {"error":{"message":"slow down private-test-key","code":"quota"}}`, "quota", "stream", true},
		{"incomplete", `data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`, "max_output_tokens", "stream", false},
		{"timeout", "", "timeout", "network", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := dubiasTestAccount()
			account.Extra = map[string]any{openai_compat.ExtraKeyResponsesSupported: !tc.chat}
			svc, _ := newFingerprintTestService(account)
			svc.httpUpstream = fingerprintConcurrentUpstream{request: func(*http.Request, string) (*http.Response, error) {
				if tc.body == "" {
					return nil, fmt.Errorf("private URL and token: %w", context.DeadlineExceeded)
				}
				return newJSONResponse(200, tc.body), nil
			}}
			c, w := newTestContext()
			err := svc.TestAccountConnection(c, 1, "gpt-5.4", "", AccountTestModeDefault)
			require.Error(t, err)
			require.NotContains(t, w.Body.String(), "private")
			require.Contains(t, w.Body.String(), `"stage":"`+tc.stage+`"`)
			require.Contains(t, w.Body.String(), `"code":"`+tc.code+`"`)
			run := svc.runDubias(t.Context(), &DubiasPlan{AccountID: 1, ModelID: "gpt-5.4"})
			require.Equal(t, "failed", run.Status)
			require.Len(t, run.Samples, 3)
			require.Nil(t, run.Ranking)
			require.NotNil(t, run.Diagnostic)
			require.Equal(t, tc.stage, run.Diagnostic.Stage)
			require.Equal(t, tc.code, run.Diagnostic.Code)
			require.NotContains(t, run.Error, "private")
			if tc.name == "failed" {
				require.Equal(t, "12", run.Diagnostic.RetryAfter)
			}
		})
	}
}

func TestDubiasDiagnosticRedaction(t *testing.T) {
	d := newTestDiagnostic("http", "first secret\nsecond secret")
	request, err := http.NewRequest("POST", "https://example.test", nil)
	require.NoError(t, err)
	request.Header.Set("X-API-Key", "secret-header")
	d.protectRequest(request)
	for _, v := range []string{`first secret\nsecond secret`, "secret-header", "sk-secret", "Bearer secret", "api_key=secret", `{"prompt":"secret data"}`, "Cookie: a=secret; b=secret", "https://secret.example/"} {
		require.NotContains(t, d.clean(v), "secret", v)
	}
	require.Equal(t, "bad request", d.clean("bad\x00request"))
	d.parse([]byte("not json with secret body"))
	require.Empty(t, d.Message)
}

func TestDubiasScheduleValidation(t *testing.T) {
	o := DubiasOptions{Cron: "0 0 * * *", MaxResults: 100}
	next, err := o.next()
	require.NoError(t, err)
	require.True(t, next.After(time.Now()))
	for _, invalid := range []DubiasOptions{{Cron: "* * * * *", MaxResults: 0}, {Cron: "* * * * *", MaxResults: 1001}, {Cron: "* * * * * *", MaxResults: 1}, {Cron: "0 0 31 2 *", MaxResults: 1}} {
		_, err := invalid.next()
		require.Error(t, err)
	}
	svc, _ := newFingerprintTestService(dubiasTestAccount())
	plans := NewDubiasService(nil, svc)
	for _, ids := range [][]int64{nil, {1, 1}, {0}, {1, 2}, make([]int64, 101)} {
		require.Error(t, plans.Save(t.Context(), 0, ids, "gpt-5.4", o))
	}
	require.Error(t, plans.Save(t.Context(), 0, []int64{1}, "gpt-image-2", o))
}
