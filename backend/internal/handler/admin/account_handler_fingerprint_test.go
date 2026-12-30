package admin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fingerprintAccountRepo struct {
	service.AccountRepository
	reads int
}

func TestAccountHandlerRejectsInvalidFingerprintRetry(t *testing.T) {
	// Reject before account lookup. Never treat malformed retry data as a
	// request for a new (potentially billable) test.
	router := gin.New()
	router.POST("/api/v1/admin/accounts/:id/test", (&AccountHandler{}).Test)
	for _, body := range []string{
		`{"mode":"fingerprint","fingerprint_retry":`,
		`{"mode":"fingerprint","fingerprint_retry":null}`,
		`{"mode":"fingerprint","fingerprint_retry":{"sample":1}}`,
		`{"mode":"fingerprint","fingerprint_retry":{"run_id":"4db9584f-d210-4353-8614-165db3a56680","sample":0}}`,
		`{"mode":"fingerprint","fingerprint_retry":{"run_id":"4db9584f-d210-4353-8614-165db3a56680","sample":4}}`,
		`{"mode":"compact","fingerprint_retry":{"run_id":"4db9584f-d210-4353-8614-165db3a56680","sample":1}}`,
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/42/test", strings.NewReader(body))
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, body)
	}
}

func (r *fingerprintAccountRepo) GetByID(_ context.Context, id int64) (*service.Account, error) {
	r.reads++
	return &service.Account{
		ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example"},
		Extra:       map[string]any{openai_compat.ExtraKeyResponsesSupported: false},
	}, nil
}

func TestAccountHandlerFingerprintDoesNotRecoverAccount(t *testing.T) {
	upstream := &syncUpstreamHTTPUpstream{}
	for range 4 {
		upstream.responses = append(upstream.responses, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"output_text":"short reply","status":"completed"}`)),
		})
	}
	repo, recoveryRepo := &fingerprintAccountRepo{}, &fingerprintAccountRepo{}
	cfg := &config.Config{}
	h := &AccountHandler{
		accountTestService: service.NewAccountTestService(repo, nil, nil, nil, nil, upstream, cfg, nil),
		rateLimitService:   service.NewRateLimitService(recoveryRepo, nil, cfg, nil, nil),
	}
	router := gin.New()
	router.POST("/api/v1/admin/accounts/:id/test", h.Test)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/42/test", strings.NewReader(
		`{"model_id":"gpt-5.4","mode":" Fingerprint ","fingerprint_warmup":true,"use_codex":true}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	require.Len(t, upstream.requests, 4)
	for _, request := range upstream.requests {
		require.Equal(t, "https://relay.example/v1/responses", request.url)
	}
	require.Contains(t, rec.Body.String(), `"type":"fingerprint_result"`)
	require.Contains(t, rec.Body.String(), `"type":"test_complete"`)
	require.Zero(t, recoveryRepo.reads)

	upstream.responses = append(upstream.responses, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"<html>preview</html>"},"finish_reason":"stop"}]}`)),
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/42/test", strings.NewReader(
		`{"model_id":"gpt-5.4","mode":" Effect "}`))
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, upstream.requests, 5)
	require.Contains(t, rec.Body.String(), `"type":"effect_result"`)
	require.Contains(t, rec.Body.String(), `"type":"test_complete"`)
	require.Zero(t, recoveryRepo.reads)
}
