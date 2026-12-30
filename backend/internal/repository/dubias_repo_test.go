//go:build unit

package repository

import (
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Use an isolated schema, including for simultaneous claims.
func TestDubiasPostgres(t *testing.T) {
	dsn := os.Getenv("DUBIAS_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set DUBIAS_TEST_POSTGRES to a test PostgreSQL keyword DSN")
	}
	root, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer root.Close()
	schema := "dubias_test_" + uuid.New().String()[:8]
	_, err = root.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	defer root.Exec("DROP SCHEMA " + schema + " CASCADE")
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE accounts(id bigint primary key,name text,deleted_at timestamptz,platform text DEFAULT 'openai'); INSERT INTO accounts VALUES (1,'alpha'),(2,'beta')`)
	require.NoError(t, err)
	migration, err := os.ReadFile("../../migrations/255_dubias_plans.sql")
	require.NoError(t, err)
	effects, err := os.ReadFile("../../migrations/260_model_effect_plans.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = db.Exec(string(migration))
		require.NoError(t, err)
		_, err = db.Exec(string(effects))
		require.NoError(t, err)
	}
	ctx := t.Context()
	repo := NewDubiasRepository(db)
	o := service.DubiasOptions{Cron: "0 0 * * *", MaxResults: 1, UseCodex: true}
	next := time.Now().Add(time.Hour)
	require.NoError(t, repo.Create(ctx, []int64{1, 2}, "test", o, next))
	require.ErrorIs(t, repo.Create(ctx, []int64{1}, "test", o, next), service.ErrDubiasConflict)
	plans, total, err := repo.List(ctx, "alpha", 1, 10, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, plans, 1)
	id := plans[0].ID
	p, err := repo.Claim(ctx)
	require.NoError(t, err)
	require.Nil(t, p)
	require.NoError(t, repo.Queue(ctx, id))
	require.ErrorIs(t, repo.Queue(ctx, id), service.ErrDubiasConflict)
	var wg sync.WaitGroup
	claims := make(chan *service.DubiasPlan, 8)
	for range 8 {
		wg.Go(func() {
			job, err := repo.Claim(ctx)
			if err != nil {
				t.Error(err)
			}
			if job != nil {
				claims <- job
			}
		})
	}
	wg.Wait()
	require.Len(t, claims, 1)
	p = <-claims
	require.Equal(t, "alpha", p.AccountName)
	require.ErrorIs(t, repo.Delete(ctx, id), service.ErrDubiasConflict)
	p.LastScored = &service.DubiasBaseline{Model: "first"}
	require.NoError(t, repo.Finish(ctx, p, service.DubiasRun{Status: "scored"}, next))
	require.ErrorIs(t, repo.Finish(ctx, p, service.DubiasRun{}, next), service.ErrDubiasConflict)
	o.Enabled = true
	require.NoError(t, repo.Update(ctx, id, o, time.Now().Add(-time.Hour)))
	p, err = repo.Claim(ctx)
	require.NoError(t, err)
	require.NotNil(t, p)
	require.Equal(t, "first", p.LastScored.Model)
	require.NoError(t, repo.Finish(ctx, p, service.DubiasRun{Status: "failed"}, next))
	runs, total, err := repo.History(ctx, id, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "failed", runs[0].Status)
	plans, _, err = repo.List(ctx, "alpha", 1, 10, false)
	require.NoError(t, err)
	require.Equal(t, "failed", plans[0].Latest.Status)
	require.Equal(t, "first", plans[0].LastScored.Model)
	effect := o
	effect.EffectPrompt = new(string)
	require.NoError(t, repo.Create(ctx, []int64{1}, "test", effect, next))
	require.ErrorIs(t, repo.Create(ctx, []int64{1}, "test", effect, next), service.ErrDubiasConflict)
	require.ErrorIs(t, repo.Update(ctx, id, effect, next), service.ErrDubiasConflict)
	plans, total, err = repo.List(ctx, "alpha", 1, 10, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, effect.EffectPrompt, plans[0].EffectPrompt)
	effectID := plans[0].ID
	require.NotEqual(t, id, effectID)
	require.NoError(t, repo.Queue(ctx, effectID))
	p, err = repo.Claim(ctx)
	require.NoError(t, err)
	require.Equal(t, effect.EffectPrompt, p.EffectPrompt)
	result := service.DubiasRun{Status: "success", EffectPrompt: p.EffectPrompt, Effect: &service.ModelEffectResult{Source: "<html><body>ok</body></html>"}}
	require.NoError(t, repo.Finish(ctx, p, result, next))
	plans, _, err = repo.List(ctx, "alpha", 1, 10, true)
	require.NoError(t, err)
	require.Nil(t, plans[0].Latest.Effect)
	require.Nil(t, plans[0].Latest.EffectPrompt)
	runs, _, err = repo.History(ctx, effectID, 1, 10)
	require.NoError(t, err)
	require.Equal(t, result.Effect, runs[0].Effect)
	require.Equal(t, result.EffectPrompt, runs[0].EffectPrompt)
	require.NoError(t, repo.Delete(ctx, id))
	_, total, err = repo.History(ctx, id, 1, 10)
	require.NoError(t, err)
	require.Zero(t, total)
}
