//go:build unit

package admin

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type dubiasAccounts struct{ fingerprintAccountRepo }

func (r *dubiasAccounts) GetByIDs(ctx context.Context, ids []int64) ([]*service.Account, error) {
	accounts := make([]*service.Account, 0, len(ids))
	for _, id := range ids {
		account, err := r.GetByID(ctx, id)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	return accounts, nil
}

type idleScheduledPlans struct {
	service.ScheduledTestPlanRepository
}

func (idleScheduledPlans) ListDue(context.Context, time.Time) ([]*service.ScheduledTestPlan, error) {
	return nil, nil
}

type dubiasQueueStub struct {
	service.DubiasRepository
	err error
}

func (r *dubiasQueueStub) Queue(context.Context, int64) error { return r.err }

func TestDubiasChanges(t *testing.T) {
	repo := &dubiasQueueStub{err: service.ErrDubiasConflict}
	svc := service.NewDubiasService(repo, nil)
	router := gin.New()
	NewScheduledTestHandler(&service.ScheduledTestService{Dubias: svc}).RegisterDubias(router.Group("/dubias"))
	get := func(ctx context.Context, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/dubias/changes"+query, nil))
		return w
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	first := get(ctx, "")
	require.Equal(t, http.StatusOK, first.Code)
	require.Equal(t, "no-store", first.Header().Get("Cache-Control"))
	initial := gjson.GetBytes(first.Body.Bytes(), "data")
	require.Equal(t, "0", initial.Get("plans").String())
	require.True(t, initial.Get("references").Exists())
	query := "?plans=0&references=" + initial.Get("references").String()

	// A rejected write must leave the cursor current. Cancelling a matching
	// request should release the waiter without writing a snapshot.
	_, changed := svc.PlanChanges()
	require.ErrorIs(t, svc.Queue(ctx, 1), service.ErrDubiasConflict)
	aborted, abort := context.WithCancel(ctx)
	abort()
	require.Empty(t, get(aborted, query).Body.String())

	// The same cursor must work both for a waiting browser and for a browser
	// that missed the notification between requests.
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- get(ctx, query) }()
	repo.err = nil
	require.NoError(t, svc.Queue(ctx, 1))
	select {
	case <-changed:
	default:
		t.Fatal("queue did not wake listeners")
	}
	for _, w := range []*httptest.ResponseRecorder{<-done, get(ctx, query)} {
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "1", gjson.GetBytes(w.Body.Bytes(), "data.plans").String())
		require.Equal(t, initial.Get("references").Raw, gjson.GetBytes(w.Body.Bytes(), "data.references").Raw)
	}
}

func TestDubiasTemplateStatusOnlyExposesSummary(t *testing.T) {
	gw := &service.OpenAIGatewayService{}
	tests := &service.AccountTestService{}
	tests.SetOpenAIGatewayService(gw)
	router := gin.New()
	svc := service.NewDubiasService(nil, tests)
	NewScheduledTestHandler(&service.ScheduledTestService{Dubias: svc}).RegisterDubias(router.Group("/dubias"))
	status := func() gjson.Result {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/dubias/status", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.NotContains(t, w.Body.String(), "canary")
		return gjson.Get(w.Body.String(), "data")
	}
	initial := status()
	require.Equal(t, service.CodexCanonicalClientVersion(), initial.Get("codex_version").String())
	require.Equal(t, "embedded", initial.Get("codex_source").String())
	require.Equal(t, "null", initial.Get("codex_template").Raw)
	require.Equal(t, "waiting", initial.Get("codex_template_reason").String())
	gw.ObserveDubiasResponses("canary-client", []byte(`{"input":"canary"}`), &service.OpenAIForwardResult{})
	require.Equal(t, "unmatched", status().Get("codex_template_reason").String())
	gw.ObserveDubiasResponses("codex_cli_rs/0.179.0", []byte(`{"previous_response_id":"canary"}`), &service.OpenAIForwardResult{})
	require.Equal(t, "incremental", status().Get("codex_template_reason").String())
	revision, changed := svc.CodexTemplateChanges()
	gw.ObserveDubiasResponses("codex_cli_rs/0.179.0", []byte(`{"input":[{"role":"user","content":"canary-text"}]}`),
		&service.OpenAIForwardResult{Usage: service.OpenAIUsage{InputTokens: 200}})
	select {
	case <-changed:
	default:
		t.Fatal("capture did not notify status listeners")
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/dubias/changes", nil))
	require.Equal(t, revision+1, gjson.GetBytes(w.Body.Bytes(), "data.template").Uint())
	ready := status()
	require.Empty(t, ready.Get("codex_template_reason").String())
	summary := ready.Get("codex_template")
	require.Len(t, summary.Map(), 4)
	require.NotEmpty(t, summary.Get("captured_at").String())
	require.EqualValues(t, 1, summary.Get("messages").Int())
	require.EqualValues(t, 200, summary.Get("input_tokens").Int())
	require.Positive(t, summary.Get("fill_tokens").Int())
}

// Exercise the actual handler, runner and PostgreSQL storage with an isolated
// schema. Only the account lookup and the outbound HTTP transport are fixtures.
func TestDubiasPlanHTTPToHistory(t *testing.T) {
	dsn := os.Getenv("DUBIAS_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set DUBIAS_TEST_POSTGRES to a test PostgreSQL keyword DSN")
	}
	root, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer root.Close()
	schema := "dubias_http_" + uuid.NewString()[:8]
	_, err = root.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	defer root.Exec("DROP SCHEMA " + schema + " CASCADE")
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE accounts(id bigint PRIMARY KEY, name text, deleted_at timestamptz,platform text DEFAULT 'openai');
		INSERT INTO accounts VALUES(1,'alpha'),(2,'beta')`)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("255_dubias_plans.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	migration, err = migrations.FS.ReadFile("260_model_effect_plans.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)

	upstream := &syncUpstreamHTTPUpstream{}
	for range 2 {
		upstream.responses = append(upstream.responses, &http.Response{
			StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"output_text":"short reply"}`)),
		})
	}
	upstream.responses = append(upstream.responses, &http.Response{
		StatusCode: 429, Header: http.Header{"Retry-After": {"30"}},
		Body: io.NopCloser(strings.NewReader(`{"error":{"code":"rate_limit","message":"quota reached"}}`)),
	})
	upstream.responses = append(upstream.responses, &http.Response{
		StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"output_text":"<html><body>saved scene</body></html>","status":"completed"}`)),
	})
	cfg := &config.Config{}
	tests := service.NewAccountTestService(&dubiasAccounts{}, nil, nil, nil, nil, upstream, cfg, nil)
	scheduled := service.ProvideScheduledTestService(idleScheduledPlans{}, nil, repository.NewDubiasRepository(db), tests, nil)
	router := gin.New()
	NewScheduledTestHandler(scheduled).RegisterDubias(router.Group("/dubias"))
	request := func(method, path, body string, status int) gjson.Result {
		t.Helper()
		req := httptest.NewRequest(method, "/dubias"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		return gjson.GetBytes(w.Body.Bytes(), "data")
	}
	status := request("GET", "/status", "", 200)
	require.NotEmpty(t, status.Get("codex_version").String())
	require.Equal(t, "unavailable", status.Get("codex_template_reason").String())
	require.Positive(t, status.Get("references.model_count").Int())
	const batch = `{"account_ids":[1,2],"model_id":"gpt-5.4"}`
	request("POST", "/plans", batch, 200)
	request("POST", "/plans", batch, 409)
	page := request("GET", "/plans?search=alpha", "", 200)
	require.EqualValues(t, 1, page.Get("total").Int())
	plan := page.Get("items.0")
	require.True(t, plan.Get("use_codex").Bool())
	require.True(t, plan.Get("enabled").Bool())
	require.Equal(t, "0 0 * * *", plan.Get("cron_expression").String())
	require.EqualValues(t, 100, plan.Get("max_results").Int())
	path := "/plans/" + plan.Get("id").String()
	request("PUT", path, `{"enabled":false}`, 200)
	request("POST", path+"/run", "", 200)
	request("POST", path+"/run", "", 409)
	runner := service.ProvideScheduledTestRunnerService(idleScheduledPlans{}, scheduled, tests, nil, nil, db, cfg)
	defer runner.Stop()
	var count int
	require.Eventually(t, func() bool {
		return db.QueryRow("SELECT count(*) FROM dubias_results").Scan(&count) == nil && count == 1
	}, 5*time.Second, 10*time.Millisecond)
	require.Len(t, upstream.requests, 3)
	run := request("GET", path+"/results", "", 200).Get("items.0")
	require.Equal(t, "failed", run.Get("status").String())
	require.EqualValues(t, 429, run.Get("diagnostic.http_status").Int())
	require.Equal(t, "30", run.Get("diagnostic.retry_after").String())
	require.EqualValues(t, 2, run.Get("diagnostic.completed").Int())
	require.Len(t, run.Get("samples").Array(), 3)
	require.Equal(t, "rate_limit", run.Get("samples.2.diagnostic.code").String())
	require.NotContains(t, run.Raw, "short reply")
	plan = request("GET", "/plans?search=alpha", "", 200).Get("items.0")
	require.False(t, plan.Get("enabled").Bool())
	require.False(t, plan.Get("running").Bool())
	require.Equal(t, "rate_limit", plan.Get("latest.diagnostic.code").String())
	request("DELETE", path, "", 200)
	require.Zero(t, request("GET", path+"/results", "", 200).Get("total").Int())
	// The same account/model may also have an independent visual plan.
	request("POST", "/plans", `{"account_ids":[2],"model_id":"gpt-5.4","effect_prompt":"","fingerprint_concurrent":true}`, 400)
	request("POST", "/plans", `{"account_ids":[2],"model_id":"gpt-5.4","effect_prompt":"","enabled":false}`, 200)
	page = request("GET", "/plans?mode=effect", "", 200)
	require.EqualValues(t, 1, page.Get("total").Int())
	require.True(t, page.Get("items.0.effect_prompt").Exists())
	require.EqualValues(t, 1, request("GET", "/plans", "", 200).Get("total").Int())
	path = "/plans/" + page.Get("items.0.id").String()
	request("PUT", path, `{"enabled":false}`, 409)
	request("POST", path+"/run", "", 200)
	require.Eventually(t, func() bool {
		return db.QueryRow("SELECT count(*) FROM dubias_results").Scan(&count) == nil && count == 1
	}, 5*time.Second, 10*time.Millisecond)
	runner.Stop()
	require.Len(t, upstream.requests, 4)
	run = request("GET", path+"/results", "", 200).Get("items.0")
	require.Equal(t, "success", run.Get("status").String(), run.Raw)
	require.Contains(t, run.Get("effect.source").String(), "saved scene")
	require.NotContains(t, request("GET", "/plans?mode=effect", "", 200).Raw, "saved scene")
	// Six fingerprint changes plus four visual changes (create/queue/claim/finish).
	// Failed writes and idle scheduler ticks must not advance the browser cursor.
	require.EqualValues(t, 10, request("GET", "/changes", "", 200).Get("plans").Int())
}

func TestDubiasRequiresUnrestrictedAdmin(t *testing.T) {
	router := gin.New()
	NewScheduledTestHandler(nil).RegisterDubias(router.Group("/dubias"))
	for _, route := range []struct{ method, path string }{
		{"GET", "/dubias/status"}, {"GET", "/dubias/changes"},
	} {
		req := httptest.NewRequest(route.method, route.path, nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(adminaccess.WithPrincipal(req.Context(), &adminaccess.Principal{})))
		require.Equal(t, http.StatusForbidden, w.Code)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/dubias/notifications", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
}

type dubiasNotificationRepo struct {
	service.SettingRepository
	row *service.Setting
}

func (r *dubiasNotificationRepo) Get(_ context.Context, key string) (*service.Setting, error) {
	if r.row == nil || r.row.Key != key {
		return nil, service.ErrSettingNotFound
	}
	return r.row, nil
}

func (r *dubiasNotificationRepo) Set(_ context.Context, key, value string) error {
	r.row = &service.Setting{Key: key, Value: value, UpdatedAt: time.Now()}
	return nil
}

func TestTelegramNotificationAPIProtectsToken(t *testing.T) {
	cfg := &config.Config{Totp: config.TotpConfig{EncryptionKey: strings.Repeat("ab", 32), EncryptionKeyConfigured: true}}
	encryptor, err := repository.NewAESEncryptor(cfg)
	require.NoError(t, err)
	repo := &dubiasNotificationRepo{}
	n := service.NewTelegramNotifications(repo, encryptor, cfg)
	router := gin.New()
	NewTelegramNotificationHandler(n).Register(router.Group("/notifications"))
	restricted := httptest.NewRequest(http.MethodGet, "/notifications/telegram", nil)
	restricted = restricted.WithContext(adminaccess.WithPrincipal(restricted.Context(), &adminaccess.Principal{}))
	restrictedRecorder := httptest.NewRecorder()
	router.ServeHTTP(restrictedRecorder, restricted)
	require.Equal(t, http.StatusForbidden, restrictedRecorder.Code)
	request := func(method, body string, status int) gjson.Result {
		t.Helper()
		path := "/notifications/telegram"
		if method == "POST" {
			path += "/test"
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		require.Equal(t, status, w.Code, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NotContains(t, w.Body.String(), "canary")
		require.NotContains(t, w.Body.String(), "encrypted_bot_token")
		require.NotContains(t, w.Body.String(), `"bot_token":`)
		return gjson.GetBytes(w.Body.Bytes(), "data")
	}
	require.False(t, request("GET", "", 200).Get("enabled").Bool())
	request("POST", `{"bot_token":"canary/invalid","chat_id":"-12"}`, 400)
	request("PUT", `{"bot_token":"123:canary","enabled":true,"chat_id":"-12"}`, 400)
	request("PUT", `{"enabled":true,"chat_id":"-12","events":{"success":true}}`, 400)
	request("PUT", "null", 400)
	request("PUT", `{"bot_token":"`+strings.Repeat("a", 5000)+`"}`, 400)
	require.Nil(t, repo.row)
	request("PUT", `{"bot_token":"123:canary","enabled":true,"chat_id":"-12","events":{"success":true}}`, 200)
	require.NotContains(t, repo.row.Value, "canary")
	stored := gjson.Get(repo.row.Value, "encrypted_bot_token").String()
	plain, err := encryptor.Decrypt(stored)
	require.NoError(t, err)
	require.Equal(t, "123:canary", plain)
	settings := request("GET", "", 200)
	require.True(t, settings.Get("bot_token_configured").Bool())
	require.True(t, settings.Get("events.success").Bool())
	request("PUT", `{"enabled":true,"bot_token":"","chat_id":"@channel","events":{"model_changed":true}}`, 200)
	require.Equal(t, stored, gjson.Get(repo.row.Value, "encrypted_bot_token").String())
	require.True(t, request("GET", "", 200).Get("events.model_changed").Bool())
	request("PUT", `{"enabled":false,"clear_bot_token":true}`, 200)
	require.False(t, request("GET", "", 200).Get("bot_token_configured").Bool())
	require.NotContains(t, repo.row.Value, stored)
}
