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
	_, err = db.Exec(`CREATE TABLE accounts(id bigint PRIMARY KEY, name text, deleted_at timestamptz);
		INSERT INTO accounts VALUES(1,'alpha'),(2,'beta')`)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("255_dubias_plans.sql")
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
	cfg := &config.Config{}
	tests := service.NewAccountTestService(&dubiasAccounts{}, nil, nil, nil, nil, upstream, cfg, nil)
	scheduled := service.ProvideScheduledTestService(idleScheduledPlans{}, nil, repository.NewDubiasRepository(db), tests)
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
	runner := service.ProvideScheduledTestRunnerService(idleScheduledPlans{}, scheduled, tests, nil, cfg)
	defer runner.Stop()
	var count int
	require.Eventually(t, func() bool {
		return db.QueryRow("SELECT count(*) FROM dubias_results").Scan(&count) == nil && count == 1
	}, 5*time.Second, 10*time.Millisecond)
	runner.Stop()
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
}

func TestDubiasRequiresUnrestrictedAdmin(t *testing.T) {
	router := gin.New()
	NewScheduledTestHandler(nil).RegisterDubias(router.Group("/dubias"))
	req := httptest.NewRequest("GET", "/dubias/status", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req.WithContext(adminaccess.WithPrincipal(req.Context(), &adminaccess.Principal{})))
	require.Equal(t, http.StatusForbidden, w.Code)
}
