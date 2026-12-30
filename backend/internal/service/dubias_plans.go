package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/pkg/dubias"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
)

type DubiasOptions struct {
	// Set only for a single-generation HTML plan. Empty selects Flying Burger.
	EffectPrompt *string `json:"effect_prompt,omitempty"`
	Cron         string  `json:"cron_expression"`
	Enabled      bool    `json:"enabled"`
	UseCodex     bool    `json:"use_codex"`
	Warmup       bool    `json:"fingerprint_warmup"`
	Concurrent   bool    `json:"fingerprint_concurrent"`
	MaxResults   int     `json:"max_results"`
}
type DubiasPlan struct {
	ID          int64  `json:"id"`
	AccountID   int64  `json:"account_id"`
	AccountName string `json:"account_name"`
	Platform    string `json:"platform,omitempty"`
	ModelID     string `json:"model_id"`
	DubiasOptions
	NextRun    time.Time       `json:"next_run_at"`
	Queued     bool            `json:"queued"`
	Running    bool            `json:"running"`
	Lease      string          `json:"-"`
	Latest     *DubiasRun      `json:"latest,omitempty"`
	LastScored *DubiasBaseline `json:"last_scored,omitempty"`
}
type DubiasRanking struct {
	Decision string                 `json:"decision"`
	Used     int                    `json:"used_outputs"`
	FamilyID string                 `json:"family_id"`
	Family   string                 `json:"family"`
	BuiltAt  string                 `json:"built_at"`
	Results  []lmfpd.AnalysisResult `json:"results"`
}
type DubiasBaseline struct {
	Model    string `json:"model"`
	Name     string `json:"display_name"`
	FamilyID string `json:"family_id"`
	Family   string `json:"family"`
	BuiltAt  string `json:"built_at"`
}
type DubiasRun struct {
	Effect        *ModelEffectResult  `json:"effect,omitempty"`
	EffectPrompt  *string             `json:"effect_prompt,omitempty"`
	CodexContext  *DubiasContext      `json:"codex_context,omitempty"`
	Started       time.Time           `json:"started_at"`
	Duration      int64               `json:"elapsed_ms"`
	Status        string              `json:"status"`
	Error         string              `json:"error,omitempty"`
	Diagnostic    *TestDiagnostic     `json:"diagnostic,omitempty"`
	Samples       []fingerprintSample `json:"samples"`
	Ranking       *DubiasRanking      `json:"ranking,omitempty"`
	Previous      *DubiasBaseline     `json:"previous,omitempty"`
	ModelChanged  bool                `json:"model_changed,omitempty"`
	FamilyChanged bool                `json:"family_changed,omitempty"`
	BankChanged   bool                `json:"bank_changed,omitempty"`
}

var ErrDubiasConflict = errors.New("plan already exists, queued, running or unavailable")

type DubiasRepository interface {
	List(context.Context, string, int, int, bool) ([]DubiasPlan, int64, error)
	Create(context.Context, []int64, string, DubiasOptions, time.Time) error
	Update(context.Context, int64, DubiasOptions, time.Time) error
	Delete(context.Context, int64) error
	Queue(context.Context, int64) error
	History(context.Context, int64, int, int) ([]DubiasRun, int64, error)
	Claim(context.Context) (*DubiasPlan, error)
	Finish(context.Context, *DubiasPlan, DubiasRun, time.Time) error
}

// Each worker claims a single plan at a time. The database also fences other instances.
type DubiasService struct {
	Notifications *TelegramNotifications
	repo          DubiasRepository
	tests         *AccountTestService
	wake          chan struct{}
	changes       dubias.ChangeSignal
	cancel        context.CancelFunc
	workers       sync.WaitGroup
}

func NewDubiasService(repo DubiasRepository, tests *AccountTestService) *DubiasService {
	return &DubiasService{repo: repo, tests: tests, wake: make(chan struct{}, 4)}
}
func (s *DubiasService) List(ctx context.Context, search string, page, size int, effects bool) ([]DubiasPlan, int64, error) {
	return s.repo.List(ctx, strings.TrimSpace(search), page, size, effects)
}
func (s *DubiasService) History(ctx context.Context, id int64, page, size int) ([]DubiasRun, int64, error) {
	return s.repo.History(ctx, id, page, size)
}
func (s *DubiasService) PlanChanges() (uint64, <-chan struct{}) { return s.changes.Watch() }

// Publish only committed changes. Worker wakeups (including idle cron ticks)
// are independent of the browser broadcast.
func (s *DubiasService) afterWrite(err error) error {
	if err == nil {
		s.changes.Notify()
	}
	return err
}
func (s *DubiasService) Delete(ctx context.Context, id int64) error {
	return s.afterWrite(s.repo.Delete(ctx, id))
}
func (s *DubiasService) Queue(ctx context.Context, id int64) error {
	if err := s.repo.Queue(ctx, id); err != nil {
		return err
	}
	s.changes.Notify()
	s.notify()
	return nil
}
func (s *DubiasService) Version(ctx context.Context) (string, string) {
	version := CodexCanonicalClientVersion()
	if s.tests == nil {
		return version, "embedded"
	}
	if svc := s.tests.settingService; svc != nil && svc.settingRepo != nil {
		vals, err := svc.settingRepo.GetMultiple(ctx, []string{SettingKeyOpenAICodexClientVersion, SettingKeyOpenAICodexClientVersionSynced})
		if err == nil {
			if version == NormalizeCodexClientVersion(vals[SettingKeyOpenAICodexClientVersion]) {
				return version, "manual"
			}
			if version == NormalizeCodexClientVersion(vals[SettingKeyOpenAICodexClientVersionSynced]) {
				return version, "synced"
			}
		}
	}
	return version, "embedded"
}
func (o DubiasOptions) next() (time.Time, error) {
	if o.MaxResults < 1 || o.MaxResults > 1000 {
		return time.Time{}, infraerrors.BadRequest("INVALID_DUBIAS_PLAN", "invalid history limit (1-1000)")
	}
	if len(o.Cron) > 100 || len(strings.Fields(o.Cron)) != 5 {
		return time.Time{}, infraerrors.BadRequest("INVALID_DUBIAS_PLAN", "expected five cron fields")
	}
	next, err := computeNextRun(o.Cron, time.Now())
	if err != nil || next.IsZero() {
		return time.Time{}, infraerrors.BadRequest("INVALID_DUBIAS_PLAN", "invalid cron schedule")
	}
	return next, nil
}
func (s *DubiasService) Save(ctx context.Context, id int64, ids []int64, model string, o DubiasOptions) error {
	if o.EffectPrompt != nil {
		if !validEffectPrompt(*o.EffectPrompt) || o.Concurrent || (id == 0 && !isEffectTextModel(model)) {
			return infraerrors.BadRequest("INVALID_EFFECT_PLAN", "expected a text model, one generation and a prompt of at most 4000 characters")
		}
	}
	next, err := o.next()
	if err != nil {
		return err
	}
	if id > 0 {
		return s.afterWrite(s.repo.Update(ctx, id, o, next))
	}
	model = strings.TrimSpace(model)
	if len(ids) < 1 || len(ids) > 100 || model == "" || len(model) > 160 || isOpenAIImageModel(model) || strings.ContainsAny(model, "\x00\r\n") {
		return infraerrors.BadRequest("INVALID_DUBIAS_PLAN", "select 1-100 accounts and a text model")
	}
	seen := make(map[int64]bool, len(ids))
	for _, accountID := range ids {
		if accountID <= 0 || seen[accountID] {
			return infraerrors.BadRequest("INVALID_DUBIAS_PLAN", "invalid or duplicate account")
		}
		seen[accountID] = true
	}
	accounts, err := s.tests.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return err
	}
	if len(accounts) != len(ids) {
		return infraerrors.BadRequest("INVALID_DUBIAS_PLAN", "missing or duplicate account")
	}
	for _, a := range accounts {
		mapped := a.GetMappedModel(model)
		if o.EffectPrompt != nil && a.IsOpenAI() {
			mapped = resolveOpenAIAccountUpstreamModelForRequest(a, model, false)
		}
		if !supportsTextProbePlatform(a) || a.IsSyntheticUITest() || !a.IsModelSupported(model) ||
			(o.EffectPrompt != nil && !isEffectTextModel(mapped)) || (a.IsOpenAI() && isOpenAIImageModel(mapped)) ||
			(a.IsGemini() && strings.Contains(strings.ToLower(mapped), "image")) {
			return infraerrors.BadRequest("INVALID_DUBIAS_PLAN", fmt.Sprintf("account #%d does not support this text model", a.ID))
		}
	}
	return s.afterWrite(s.repo.Create(ctx, ids, model, o, next))
}
func (s *DubiasService) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *DubiasService) tick() {
	for i := 0; i < cap(s.wake); i++ {
		s.notify()
	}
}
func (s *DubiasService) start() {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	if s.Notifications != nil {
		s.workers.Go(func() { s.Notifications.Run(ctx) })
	}
	for i := 0; i < cap(s.wake); i++ {
		s.workers.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-s.wake:
				}
				for ctx.Err() == nil {
					p, err := s.repo.Claim(ctx)
					if err != nil {
						slog.Warn("dubias claim failed", "error", err)
						break
					}
					if p == nil {
						break
					}
					s.changes.Notify()
					s.execute(ctx, p)
				}
			}
		})
	}
	s.tick()
}
func (s *DubiasService) stop() {
	if s.cancel != nil {
		s.cancel()
		s.workers.Wait()
	}
}
func (s *DubiasService) execute(parent context.Context, p *DubiasPlan) {
	ctx, cancel := context.WithTimeout(parent, 25*time.Minute)
	defer cancel()
	run := s.tests.runDubias(ctx, p)
	next, err := p.next()
	if err != nil {
		slog.Error("invalid Dubias schedule", "plan", p.ID)
		return
	}
	// A timed-out request still needs to persist the timeout and release its lease.
	write, done := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer done()
	if err := s.afterWrite(s.repo.Finish(write, p, run, next)); err != nil {
		slog.Error("dubias result not saved", "plan", p.ID, "error", err)
		return
	}
	s.Notifications.EnqueueDubias(p, run)
}
func (r *DubiasRun) consume(e TestEvent) {
	switch data := e.Data.(type) {
	case effectResultData:
		r.Effect = &ModelEffectResult{ProbeID: data.ProbeID, Model: e.Model, Source: e.Text}
	case DubiasContext:
		r.CodexContext = &data
	case fingerprintSample:
		if e.Type == "fingerprint_sample" {
			r.Samples = append(r.Samples, data)
		}
	case *DubiasRanking:
		r.Ranking = data
	case *TestDiagnostic:
		r.Diagnostic = data
		r.Error = e.Error
	}
}
func (r *DubiasRun) compare(p *DubiasPlan) {
	v := r.Ranking
	if r.Status == "failed" || v == nil || v.Decision != "scored" || len(v.Results) == 0 {
		return
	}
	best := v.Results[0]
	if prev := p.LastScored; prev != nil {
		r.Previous = prev
		r.ModelChanged = prev.Model != best.Model
		r.FamilyChanged = prev.FamilyID != v.FamilyID
		r.BankChanged = prev.BuiltAt != v.BuiltAt
	}
	p.LastScored = &DubiasBaseline{Model: best.Model, Name: best.DisplayName, FamilyID: v.FamilyID, Family: v.Family, BuiltAt: v.BuiltAt}
}

const dubiasRunKey = "dubias_result"

func (s *AccountTestService) runDubias(ctx context.Context, p *DubiasPlan) (r DubiasRun) {
	r = DubiasRun{Started: time.Now(), Status: "failed", Samples: []fingerprintSample{}}
	defer func() {
		if recover() != nil {
			r.Status = "failed"
			r.Error = "Dubias test interrupted"
		}
		r.Duration = time.Since(r.Started).Milliseconds()
	}()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/admin/dubias", nil)
	c.Set(accountTestBackgroundKey, true)
	c.Set(dubiasRunKey, &r)
	mode := AccountTestModeFingerprint
	if p.EffectPrompt != nil {
		mode = AccountTestModeEffect
		r.EffectPrompt = p.EffectPrompt
	}
	err := s.TestAccountConnection(c, p.AccountID, p.ModelID, "", mode, AccountTestOptions{
		EffectPrompt: p.EffectPrompt,
		UseCodex:     p.UseCodex, FingerprintWarmup: p.Warmup, FingerprintConcurrent: p.Concurrent,
	})
	sort.Slice(r.Samples, func(i, j int) bool { return r.Samples[i].Sample < r.Samples[j].Sample })
	if ctx.Err() != nil {
		r.Error = ctx.Err().Error()
	} else if p.EffectPrompt != nil {
		r.finishEffect(err)
	} else if err != nil || r.Ranking == nil {
		if r.Error == "" && err != nil {
			r.Error = (&TestDiagnostic{}).clean(err.Error())
		}
		if r.Error == "" {
			r.Error = "Dubias test failed"
		}
	} else {
		r.Status = r.Ranking.Decision
		r.compare(p)
	}
	return r
}
