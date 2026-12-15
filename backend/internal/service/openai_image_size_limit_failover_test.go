//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIImageSizeLimitClassification(t *testing.T) {
	const rejection = `model "gpt-6.3-astra" rejects images larger than 1048576 bytes (got 2170364 bytes)`
	svc := &OpenAIGatewayService{}
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	for _, tc := range []struct {
		name, body, want string
	}{
		{"plain_text", rejection, rejection},
		{"nested", `{"response":{"error":{"message":"Image file size exceeds 1.5 MiB"}}}`, "Image file size exceeds 1.5 MiB"},
		{"payload", `{"error":{"message":"Image payload must not exceed 10 MB"}}`, "Image payload must not exceed 10 MB"},
		{"detail", `{"detail":"Maximum image size is 4MB"}`, "Maximum image size is 4MB"},
		{"parameter", openAIInvalidFunctionParametersBody, ""},
		{"dimensions", `{"error":{"message":"Rejects images larger than 1024x1024 pixels (got 2170364 bytes)"}}`, ""},
		{"count", `{"error":{"message":"Maximum number of images is 10"}}`, ""},
		{"format", `{"error":{"message":"Unsupported image format (got 2048 bytes)"}}`, ""},
		{"echo", `{"error":{"message":"Invalid parameter"},"input":"Image too large, limit 1 MB"}`, ""},
		{"object", `{"detail":{"input":"Image too large, limit 1 MB"}}`, ""},
		{"context", `{"error":{"code":"context_length_exceeded","message":"Image too large, limit 1 MB"}}`, ""},
		{"policy", `{"error":{"code":"cyber_policy","message":"Image too large, limit 1 MB"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			msg := extractUpstreamErrorMessage(body)
			require.Equal(t, tc.want != "", svc.shouldFailoverOpenAIUpstreamResponse(account, http.StatusBadRequest, msg, body))
			require.Equal(t, tc.want != "", shouldFailoverOpenAIPassthroughResponse(account, http.StatusBadRequest, body))
			if tc.want != "" {
				failure := svc.newOpenAIAccountFailoverError(account, http.StatusBadRequest, nil, body, msg, false, false)
				require.True(t, failure.IsOpenAIImageSizeLimit())
				require.Equal(t, tc.want, failure.ClientMessage)
			}
		})
	}
	require.Empty(t, openAIImageSizeLimitMessage(http.StatusRequestEntityTooLarge, rejection, nil))
}

func TestOpenAIImageSizeLimitSkipsAccountRetryAndCooldown(t *testing.T) {
	for _, scope := range []string{TempUnschedScopeAccount, TempUnschedScopeModel} {
		t.Run(scope, func(t *testing.T) {
			repo := &tempUnschedScopeRepoStub{}
			svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: repo, cfg: &config.Config{}}}
			account := newTempUnschedScopeAccount(scope, map[string]any{
				"error_code": float64(400), "keywords": []any{"rejects images larger than"},
			})
			account.Credentials["api_key"] = "mock-account-key"
			account.Credentials["base_url"] = "https://example.test"
			account.Credentials["pool_mode"] = true
			account.Credentials["same_account_retry_enabled"] = true
			account.Credentials["pool_mode_retry_count"] = float64(2)
			account.Credentials["pool_mode_retry_status_codes"] = []any{float64(400)}
			account.Credentials["custom_error_codes_enabled"] = true
			account.Credentials["custom_error_codes"] = []any{float64(400)}
			body := []byte(`{"error":{"message":"example.test rejects images larger than 1048576 bytes (mock-account-key)"}}`)
			require.True(t, account.ShouldRetryOnSameAccount(http.StatusBadRequest))
			require.NotEmpty(t, matchTempUnschedulableRules(account, http.StatusBadRequest, body))
			c, _ := newOpenAIUpstreamErrorTestContext(t)
			failure := svc.failoverOpenAIUpstreamHTTPError(context.Background(), c, account, &http.Response{StatusCode: http.StatusBadRequest}, body, extractUpstreamErrorMessage(body), "gpt-6.3-astra")
			require.NotNil(t, failure)
			account.ApplySameAccountRetryPolicy(failure)
			require.True(t, failure.ShouldRetryNextAccount())
			require.False(t, failure.RetryableOnSameAccount)
			require.False(t, failure.ShouldReportAccountScheduleFailure())
			require.Equal(t, http.StatusBadRequest, failure.ClientStatusCode)
			require.Equal(t, "[upstream] rejects images larger than 1048576 bytes ([redacted])", failure.ClientMessage)
			require.False(t, svc.isOpenAIAccountRuntimeBlocked(account))
			require.Zero(t, repo.errorCalls)
			require.Zero(t, repo.tempCalls)
			require.Empty(t, repo.modelRateLimitCalls)
		})
	}
}
