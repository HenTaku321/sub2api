//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccountRetryAntigravityDoesNotStackQuickRetries(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		upstream := &mockSmartRetryUpstream{responses: []*http.Response{{StatusCode: 503, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":503,"status":"UNAVAILABLE"}}`))}}, errors: []error{nil}}
		account := &Account{ID: 1, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Credentials: map[string]any{"same_account_retry_enabled": enabled}}
		result, err := (&AntigravityGatewayService{}).antigravityRetryLoop(antigravityRetryLoopParams{
			ctx: context.Background(), account: account, accessToken: "synthetic", action: "generateContent", body: []byte(`{"request":{}}`), httpUpstream: upstream,
		})
		require.NoError(t, err)
		require.Equal(t, http.StatusServiceUnavailable, result.resp.StatusCode)
		result.resp.Body.Close()
	}
}
