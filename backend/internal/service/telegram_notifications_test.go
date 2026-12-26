//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type dubiasSettingsRepo struct {
	*stubSettingRepo
	updatedAt time.Time
}

func (r *dubiasSettingsRepo) Get(ctx context.Context, key string) (*Setting, error) {
	value, err := r.GetValue(ctx, key)
	if value == "" {
		return nil, ErrSettingNotFound
	}
	return &Setting{Value: value, UpdatedAt: r.updatedAt}, err
}

type dubiasTransport func(*http.Request) (*http.Response, error)

func (f dubiasTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTelegramNotificationTestAndDelivery(t *testing.T) {
	ctx := t.Context()
	repo := &dubiasSettingsRepo{stubSettingRepo: newStubSettingRepo()}
	n := NewTelegramNotifications(repo, reversibleEncryptor{}, &config.Config{})
	var messages []string
	var paths []string
	n.telegram.transport = dubiasTransport(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "https", r.URL.Scheme)
		require.Equal(t, "api.telegram.org", r.URL.Host)
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "application/json", r.Header.Get("Content-Type"))
		data, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.True(t, gjson.GetBytes(data, "link_preview_options.is_disabled").Bool())
		require.NotContains(t, string(data), "secret")
		paths = append(paths, r.URL.Path)
		messages = append(messages, string(data))
		return newJSONResponse(200, `{"ok":true}`), nil
	})
	settings, err := n.Settings(ctx)
	require.NoError(t, err)
	require.False(t, settings.Enabled || settings.BotTokenConfigured || settings.EncryptionKeyConfigured)
	update := TelegramNotificationUpdate{BotToken: "123:secret_ABC-123", TelegramNotificationOptions: settings.TelegramNotificationOptions}
	update.ChatID = "-10012345"
	require.Equal(t, "SECRET_ENCRYPTION_KEY_NOT_CONFIGURED", infraerrors.Reason(n.Save(ctx, update)))
	require.NoError(t, n.Test(ctx, update))
	require.Empty(t, repo.values)
	require.Contains(t, messages[0], "测试通知")
	n.keyConfigured = true
	require.NoError(t, n.Save(ctx, update))
	update.BotToken, update.ChatID = "", "@new_chat"
	require.NoError(t, n.Test(ctx, update))
	require.Equal(t, paths[0], paths[1])
	require.Equal(t, "@new_chat", gjson.Get(messages[1], "chat_id").String())
	settings, err = n.Settings(ctx)
	require.NoError(t, err)
	require.Equal(t, "-10012345", settings.ChatID)
	require.True(t, settings.BotTokenConfigured)
	failed := newDubiasNotice(&DubiasPlan{ID: 4, AccountID: 3, AccountName: "relay", ModelID: "probe"}, DubiasRun{
		Status: "failed", Started: time.Now(), Error: "secret raw upstream error",
		Diagnostic: &TestDiagnostic{HTTP: 429, Stage: "http", Code: "secret code", RequestID: "secret id", Message: "secret message"},
	})
	delay, err := n.deliver(ctx, failed)
	require.NoError(t, err)
	require.Zero(t, delay)
	update.Enabled = true
	require.NoError(t, n.Save(ctx, update))
	repo.updatedAt = failed.at.Add(time.Second)
	_, err = n.deliver(ctx, failed)
	require.NoError(t, err)
	require.Len(t, messages, 2, "do not reroute old messages to a new destination")
	failed.at = repo.updatedAt.Add(time.Second)
	delay, err = n.deliver(ctx, failed)
	require.NoError(t, err)
	require.Positive(t, delay)
	require.Len(t, messages, 3)
	require.Equal(t, "/bot123:secret_ABC-123/sendMessage", paths[2])
	require.Contains(t, messages[2], "HTTP 429")
	require.Contains(t, messages[2], "relay #3")
	update.ClearBotToken = true
	require.ErrorIs(t, n.Save(ctx, update), errTelegramToken)
	update.Enabled = false
	require.NoError(t, n.Save(ctx, update))
	require.NotContains(t, repo.values[settingKeyTelegramNotifications], "secret")
	require.ErrorIs(t, n.Test(ctx, TelegramNotificationUpdate{}), errTelegramToken)
}

func TestTelegramNotificationRejectsUnsafeInputAndHidesTransportErrors(t *testing.T) {
	const token = "123:secret_ABC-123"
	for _, tc := range []struct {
		status       int
		body, reason string
	}{
		{0, "", "TELEGRAM_SEND_FAILED"},
		{200, `{"ok":false,"description":"secret"}`, "TELEGRAM_SEND_FAILED"},
		{200, "non-JSON secret", "TELEGRAM_SEND_FAILED"},
		{307, "", "TELEGRAM_SEND_FAILED"},
		{401, token, "TELEGRAM_TOKEN_INVALID"},
		{403, token, "TELEGRAM_CHAT_INVALID"},
		{429, token, "TELEGRAM_RATE_LIMITED"},
	} {
		calls := 0
		client := telegramClient{transport: dubiasTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if tc.status == 0 || calls > 1 {
				return nil, errors.New(req.URL.String())
			}
			resp := newJSONResponse(tc.status, tc.body)
			resp.Header.Set("Location", "https://example.test/")
			return resp, nil
		})}
		require.ErrorIs(t, client.send(t.Context(), token+"/other", "123", "test"), errTelegramToken)
		require.ErrorIs(t, client.send(t.Context(), token, "123\n456", "test"), errTelegramChat)
		err := client.send(t.Context(), token, "123", "test")
		require.Equal(t, tc.reason, infraerrors.Reason(err))
		require.NotContains(t, err.Error(), "secret")
		require.NotContains(t, err.Error(), "api.telegram.org")
		require.Equal(t, 1, calls)
	}
}

func TestTelegramNotificationFiltersAndSummary(t *testing.T) {
	probability := 0.875
	p := &DubiasPlan{ID: 1, AccountID: 8, AccountName: "demo", ModelID: "alias"}
	r := DubiasRun{Status: "scored", Started: time.Now(), Ranking: &DubiasRanking{
		Decision: "scored", Used: 3, FamilyID: "new", Family: "New Family", BuiltAt: "2026-12-15",
		Results: []lmfpd.AnalysisResult{{Model: "model-b", DisplayName: "Model B", Probability: &probability}},
	}}
	changes := TelegramNotificationOptions{Enabled: true, Events: TelegramNotificationEvents{ModelChanged: true}}
	r.compare(p)
	first := newDubiasNotice(p, r)
	require.False(t, first.matches(changes))
	results := TelegramNotificationOptions{Enabled: true, Events: TelegramNotificationEvents{Success: true}}
	require.True(t, first.matches(results))
	p.LastScored = &DubiasBaseline{Model: "model-a", Name: "Model A", FamilyID: "old", Family: "Old Family", BuiltAt: "2026-12-12"}
	r.compare(p)
	changed := newDubiasNotice(p, r)
	require.True(t, changed.matches(changes))
	changes.Events = TelegramNotificationEvents{FamilyChanged: true}
	require.True(t, changed.matches(changes))
	changes.Events = TelegramNotificationEvents{BankChanged: true}
	require.True(t, changed.matches(changes))
	for _, want := range []string{"Model A → Model B", "Old Family → New Family", "2026-12-12 → 2026-12-15", "87.50%", "3/3", "alias"} {
		require.Contains(t, changed.text, want)
	}
	for _, status := range []string{"partial", "not_model", "unscorable"} {
		r.Status = status
		notice := newDubiasNotice(p, r)
		require.False(t, notice.matches(changes) || notice.matches(results))
		require.True(t, notice.matches(TelegramNotificationOptions{Enabled: true, Events: TelegramNotificationEvents{Incomplete: true}}))
		require.NotContains(t, notice.text, "%")
		require.NotContains(t, notice.text, "→")
	}
}

type dubiasNotifyPlanRepo struct {
	DubiasRepository
	finishErr error
}

func (r *dubiasNotifyPlanRepo) Claim(context.Context) (*DubiasPlan, error) { return nil, nil }

func (r *dubiasNotifyPlanRepo) Finish(context.Context, *DubiasPlan, DubiasRun, time.Time) error {
	return r.finishErr
}

func TestTelegramNotificationWorkerDoesNotBlockOrHoldUpShutdown(t *testing.T) {
	repo := &dubiasSettingsRepo{stubSettingRepo: newStubSettingRepo()}
	n := NewTelegramNotifications(repo, reversibleEncryptor{}, &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true}})
	require.NoError(t, n.Save(t.Context(), TelegramNotificationUpdate{
		BotToken: "123:test",
		TelegramNotificationOptions: TelegramNotificationOptions{
			Enabled: true, ChatID: "-123", Events: TelegramNotificationEvents{Success: true, ModelChanged: true},
		},
	}))
	sent := make(chan string, 1)
	stopped := make(chan struct{})
	n.telegram.transport = dubiasTransport(func(req *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(req.Body)
		sent <- gjson.GetBytes(body, "text").String()
		<-req.Context().Done()
		close(stopped)
		return nil, req.Context().Err()
	})
	svc, _ := newFingerprintTestService(dubiasTestAccount(), validFingerprintResponse(), validFingerprintResponse(), validFingerprintResponse())
	plans := ProvideScheduledTestService(nil, nil, &dubiasNotifyPlanRepo{}, svc, n).Dubias
	plans.start()
	t.Cleanup(plans.stop)
	plans.execute(t.Context(), &DubiasPlan{
		ID: 1, AccountID: 1, ModelID: "probe", LastScored: &DubiasBaseline{Model: "previous"},
		DubiasOptions: DubiasOptions{Cron: "0 0 * * *", MaxResults: 1},
	})
	select {
	case msg := <-sent:
		require.Contains(t, msg, "previous → ")
		require.NotContains(t, msg, "private-test-key")
	case <-time.After(2 * time.Second):
		t.Fatal("no message from notification worker")
	}
	require.Empty(t, n.queue)
	select {
	case <-stopped:
		t.Fatal("delivery should still be in flight after the plan returns")
	default:
	}
	plans.stop()
	select {
	case <-stopped:
	default:
		t.Fatal("worker did not cancel delivery on shutdown")
	}
}

func TestTelegramNotificationOnlyOnceAfterCommit(t *testing.T) {
	svc, _ := newFingerprintTestService(dubiasTestAccount(), validFingerprintResponse(), validFingerprintResponse(), validFingerprintResponse(), newJSONResponse(401, ""))
	n := NewTelegramNotifications(nil, nil, nil)
	repo := &dubiasNotifyPlanRepo{}
	plans := ProvideScheduledTestService(nil, nil, repo, svc, n).Dubias
	p := &DubiasPlan{ID: 4, AccountID: 1, ModelID: "probe", DubiasOptions: DubiasOptions{Cron: "0 0 * * *", MaxResults: 1}, LastScored: &DubiasBaseline{Model: "old", FamilyID: "old"}}
	plans.execute(t.Context(), p)
	require.Len(t, n.queue, 1)
	msg := <-n.queue
	require.True(t, msg.modelChanged && msg.familyChanged && msg.bankChanged)
	require.Equal(t, "scored", msg.status)
	require.Equal(t, p.ID, msg.planID)
	repo.finishErr = ErrDubiasConflict
	plans.execute(t.Context(), p)
	require.Empty(t, n.queue)
}

func TestTelegramNotificationManualPreservesSSESkipsRetryAndCancel(t *testing.T) {
	svc, _ := newFingerprintTestService(dubiasTestAccount(), validFingerprintResponse(), newJSONResponse(429, ""), validFingerprintResponse(), validFingerprintResponse(), newJSONResponse(401, ""))
	n := NewTelegramNotifications(nil, nil, nil)
	ProvideScheduledTestService(nil, nil, nil, svc, n)
	c, rec := newTestContext()
	require.NoError(t, svc.TestAccountConnection(c, 1, "probe", "", AccountTestModeFingerprint))
	require.Contains(t, rec.Body.String(), `"decision":"partial"`)
	require.Contains(t, rec.Body.String(), `"type":"test_complete"`)
	require.Len(t, n.queue, 1)
	msg := <-n.queue
	require.Equal(t, "partial", msg.status)
	require.Contains(t, msg.text, "手动检测")
	cfg := TelegramNotificationOptions{Enabled: true, Events: TelegramNotificationEvents{Incomplete: true}}
	require.False(t, msg.matches(cfg))
	cfg.IncludeManual = true
	require.True(t, msg.matches(cfg))
	retry := &FingerprintRetry{RunID: fingerprintRetryID(t, rec.Body.String()), Sample: 2}
	c, rec = newTestContext()
	require.NoError(t, svc.TestAccountConnection(c, 1, "probe", "", AccountTestModeFingerprint, AccountTestOptions{FingerprintRetry: retry}))
	require.Contains(t, rec.Body.String(), `"decision":"scored"`)
	require.Empty(t, n.queue)
	c, _ = newTestContext()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.Request = c.Request.WithContext(ctx)
	require.Error(t, svc.TestAccountConnection(c, 1, "probe", "", AccountTestModeFingerprint))
	require.Empty(t, n.queue)
	c, rec = newTestContext()
	require.Error(t, svc.TestAccountConnection(c, 1, "probe", "", AccountTestModeFingerprint))
	require.Contains(t, rec.Body.String(), `"type":"error"`)
	require.Len(t, n.queue, 1)
	require.Contains(t, (<-n.queue).text, "HTTP 401")
}
