//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func fingerprintRetryID(t *testing.T, sse string) string {
	t.Helper()
	for line := range strings.Lines(sse) {
		if data, ok := strings.CutPrefix(line, "data: "); ok && gjson.Get(data, "type").String() == "fingerprint_retry" {
			id := gjson.Get(data, "data.run_id").String()
			require.NotEmpty(t, id)
			return id
		}
	}
	t.Fatal("no retry handle in the fingerprint stream")
	return ""
}

func validFingerprintResponse() *http.Response {
	return newJSONResponse(200, fmt.Sprintf(`{"output_text":%q}`, strings.Repeat("17, 285, 104, 337, ", 84)))
}

func TestAccountFingerprintRetryOnlyFailedSample(t *testing.T) {
	account := dubiasTestAccount()
	svc, up := newFingerprintTestService(account,
		newJSONResponse(200, `{"output_text":"original warmup reply"}`),
		validFingerprintResponse(),
		newJSONResponse(200, `data: {"type":"response.failed","response":{"error":{"message":"unavailable"}}}`),
		validFingerprintResponse(), validFingerprintResponse(),
	)
	opt := AccountTestOptions{FingerprintWarmup: true, FingerprintAdminID: 8}
	c, rec := newTestContext()
	require.NoError(t, svc.TestAccountConnection(c, account.ID, "probe", "", AccountTestModeFingerprint, opt))
	require.Len(t, up.requests, 4)
	require.Contains(t, rec.Body.String(), `"used_outputs":2`)
	id := fingerprintRetryID(t, rec.Body.String())
	opt.FingerprintRetry = &FingerprintRetry{RunID: id, Sample: 2}

	for _, change := range []func(*AccountTestOptions){
		func(o *AccountTestOptions) { o.FingerprintRetry = &FingerprintRetry{RunID: id, Sample: 1} },
		func(o *AccountTestOptions) { o.FingerprintAdminID++ },
		func(o *AccountTestOptions) { o.FingerprintWarmup = false },
		func(o *AccountTestOptions) { o.UseCodex = true },
	} {
		wrong := opt
		change(&wrong)
		c, rec = newTestContext()
		require.ErrorIs(t, svc.TestAccountConnection(c, account.ID, "probe", "", AccountTestModeFingerprint, wrong), errFingerprintRetryUnavailable)
		require.Contains(t, rec.Body.String(), `"code":"fingerprint_retry_unavailable"`)
	}
	c, _ = newTestContext()
	require.ErrorIs(t, svc.TestAccountConnection(c, account.ID, "different", "", AccountTestModeFingerprint, opt), errFingerprintRetryUnavailable)
	c, _ = newTestContext()
	ctx, cancel := context.WithCancel(c.Request.Context())
	cancel()
	c.Request = c.Request.WithContext(ctx)
	require.Error(t, svc.TestAccountConnection(c, account.ID, "probe", "", AccountTestModeFingerprint, opt))
	require.Len(t, up.requests, 4)

	account.Credentials["api_key"] = "updated-test-key"
	c, rec = newTestContext()
	require.NoError(t, svc.TestAccountConnection(c, account.ID, "probe", "", AccountTestModeFingerprint, opt))
	require.Len(t, up.requests, 5)
	original, err := io.ReadAll(up.requests[2].Body)
	require.NoError(t, err)
	retried, err := io.ReadAll(up.requests[4].Body)
	require.NoError(t, err)
	require.JSONEq(t, string(original), string(retried))
	require.Equal(t, "original warmup reply", gjson.GetBytes(retried, "input.1.content").String())
	require.Equal(t, "Bearer updated-test-key", up.requests[4].Header.Get("Authorization"))
	sse := rec.Body.String()
	require.Equal(t, 1, strings.Count(sse, `"type":"fingerprint_sample"`))
	require.Contains(t, sse, `"sample":2`)
	require.Contains(t, sse, `"decision":"scored"`)
	require.Contains(t, sse, `"used_outputs":3`)
	require.Equal(t, 3, strings.Count(sse, `"probability":`))
	require.NotContains(t, sse, "original warmup reply")
	require.NotContains(t, sse, "updated-test-key")
	require.NotContains(t, sse, gjson.GetBytes(retried, "input.2.content").String())
	require.Empty(t, svc.fingerprintRetries.runs)
	c, _ = newTestContext()
	require.ErrorIs(t, svc.TestAccountConnection(c, account.ID, "probe", "", AccountTestModeFingerprint, opt), errFingerprintRetryUnavailable)
	require.Len(t, up.requests, 5)
}

func TestAccountFingerprintRetryFromAllFailed(t *testing.T) {
	svc, up := newFingerprintTestService(dubiasTestAccount(),
		newJSONResponse(503, ""), newJSONResponse(503, ""), newJSONResponse(503, ""),
		newJSONResponse(429, ""), validFingerprintResponse(), validFingerprintResponse(), validFingerprintResponse())
	c, rec := newTestContext()
	require.ErrorContains(t, svc.TestAccountConnection(c, 1, "probe", "", AccountTestModeFingerprint, AccountTestOptions{}), "503")
	id := fingerprintRetryID(t, rec.Body.String())
	retry := func(sample int) (string, error) {
		c, rec := newTestContext()
		err := svc.TestAccountConnection(c, 1, "probe", "", AccountTestModeFingerprint, AccountTestOptions{
			FingerprintRetry: &FingerprintRetry{RunID: id, Sample: sample},
		})
		return rec.Body.String(), err
	}
	sse, err := retry(3)
	require.ErrorContains(t, err, "429")
	require.Contains(t, sse, `"sample":3`)
	require.Len(t, up.requests, 4)
	for i, sample := range []int{3, 1, 2} {
		sse, err = retry(sample)
		require.NoError(t, err)
		require.Contains(t, sse, fmt.Sprintf(`"used_outputs":%d`, i+1))
		require.Equal(t, i == 2, strings.Contains(sse, `"decision":"scored"`))
		_, err = retry(sample)
		require.ErrorIs(t, err, errFingerprintRetryUnavailable)
		require.Len(t, up.requests, 5+i)
	}
	require.Empty(t, svc.fingerprintRetries.runs)
}

func TestFingerprintRetryIsolationAndExpiry(t *testing.T) {
	var cache fingerprintRetryCache
	scope := fingerprintScope{accountID: 1}
	round := &fingerprintRound{}
	round.failed[0] = true
	r := FingerprintRetry{RunID: cache.remember(scope, round), Sample: 1}
	_, err := cache.acquire(fingerprintScope{accountID: 2}, r)
	require.ErrorIs(t, err, errFingerprintRetryUnavailable)
	_, err = cache.acquire(scope, r)
	require.NoError(t, err)
	_, err = cache.acquire(scope, r)
	require.ErrorIs(t, err, errFingerprintRetryBusy)
	cache.release(r.RunID)
	e := cache.runs[r.RunID]
	e.timer.Stop()
	e.expires = time.Now().Add(-time.Second)
	_, err = cache.acquire(scope, r)
	require.ErrorIs(t, err, errFingerprintRetryUnavailable)
}
