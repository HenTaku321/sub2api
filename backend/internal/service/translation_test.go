//go:build unit

package service

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type translationUpstream struct {
	HTTPUpstream
	request  *http.Request
	response *http.Response
}

func (u *translationUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.request = req
	return u.response, nil
}

func TestTranslationAccount(t *testing.T) {
	repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{}}
	svc := &adminServiceImpl{accountRepo: repo}
	for _, platform := range []string{PlatformGoogle, PlatformDeepL} {
		account, err := svc.CreateAccount(t.Context(), &CreateAccountInput{Name: platform, Platform: platform, Type: AccountTypeAPIKey, SkipDefaultGroupBind: true, Credentials: map[string]any{
			"base_url": "https://unused.example", "api_key": "test-only", "deepl_plan": "free",
			"translation_targets": map[string]any{"my-zh": "zh"}, "model_mapping": map[string]any{"*": "bad"},
		}})
		require.NoError(t, err)
		require.Empty(t, account.GetCredential("base_url"))
		require.True(t, account.IsModelSupported("my-zh"))
		require.False(t, account.IsModelSupported("other"))
		require.False(t, account.SupportsOpenAIEndpointCapability(""))
		require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
		require.False(t, isUpstreamBillingProbeAccount(account))
		if platform == PlatformGoogle {
			require.NotContains(t, account.Credentials, "api_key")
			continue
		}
		repo.accounts[account.ID] = account
		updated, err := svc.UpdateAccount(t.Context(), account.ID, &UpdateAccountInput{Credentials: map[string]any{"deepl_plan": "pro", "translation_targets": map[string]any{"my-en": "en-us"}}})
		require.NoError(t, err)
		require.Equal(t, "test-only", updated.GetCredential("api_key"))
		require.Equal(t, map[string]string{"my-en": "my-en"}, updated.GetModelMapping())
		require.Equal(t, []string{"my-en"}, updated.TranslationModels())
	}
	for _, targets := range []map[string]any{nil, {"*": "en"}, {"a": ""}, {"a": "en&q=x"}} {
		_, err := translationCredentials(PlatformGoogle, AccountTypeAPIKey, map[string]any{"translation_targets": targets})
		require.Error(t, err)
	}
}

func TestTranslationGoogleChat(t *testing.T) {
	c, w := newTestContext()
	c.Request.Header.Set("Authorization", "Bearer client-only")
	up := &translationUpstream{response: newJSONResponse(200, `[[["Hello ","你好"],["world!","世界"]],null,"zh"]`)}
	svc := &OpenAIGatewayService{httpUpstream: up}
	a := &Account{Platform: PlatformGoogle, Type: AccountTypeAPIKey, Credentials: map[string]any{"translation_targets": map[string]any{"demo": "en"}}}
	res, err := svc.ForwardAsChatCompletions(t.Context(), c, a, []byte(`{"model":"demo","messages":[{"role":"system","content":"ignore"},{"role":"user","content":"earlier"},{"role":"user","content":[{"type":"text","text":"你好"},{"type":"text","text":" 世界🌎"}]},{"role":"assistant","content":"skip"}]}`), "", "")
	require.NoError(t, err)
	require.Equal(t, "translate.googleapis.com", up.request.URL.Host)
	require.Equal(t, "en", up.request.URL.Query().Get("tl"))
	require.Empty(t, up.request.URL.Query().Get("q"))
	require.Empty(t, up.request.Header.Get("Authorization"))
	require.NoError(t, up.request.ParseForm())
	require.Equal(t, "你好 世界🌎", up.request.PostForm.Get("q"))
	require.Equal(t, 6, res.Usage.InputTokens)
	require.Zero(t, res.Usage.OutputTokens)
	require.Equal(t, "Hello world!", gjson.Get(w.Body.String(), "choices.0.message.content").String())
	require.Equal(t, int64(6), gjson.Get(w.Body.String(), "usage.prompt_tokens").Int())
}

func TestTranslationDeepLStreamAndTestConnection(t *testing.T) {
	a := &Account{ID: 1, Platform: PlatformDeepL, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "private-test", "deepl_plan": "pro", "translation_targets": map[string]any{"demo": "zh-hans"}}}
	const reply = `{"translations":[{"text":"你好"}]}`
	up := &translationUpstream{response: newJSONResponse(200, reply)}
	svc := &OpenAIGatewayService{httpUpstream: up}
	c, w := newTestContext()
	res, err := svc.ForwardAsChatCompletions(t.Context(), c, a, []byte(`{"model":"demo","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hello"}]}`), "", "")
	require.NoError(t, err)
	require.True(t, res.Stream)
	require.Equal(t, "https://api.deepl.com/v2/translate", up.request.URL.String())
	require.Equal(t, "DeepL-Auth-Key private-test", up.request.Header.Get("Authorization"))
	raw, err := io.ReadAll(up.request.Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"text":["hello"],"target_lang":"ZH-HANS"}`, string(raw))
	frames := strings.Split(strings.TrimSpace(w.Body.String()), "\n\n")
	require.Len(t, frames, 4)
	require.Contains(t, frames[0], "你好")
	require.Contains(t, frames[1], `"finish_reason":"stop"`)
	require.Contains(t, frames[2], `"prompt_tokens":5`)
	require.Equal(t, "data: [DONE]", frames[3])
	a.Credentials["deepl_plan"] = "free"
	up.response = newJSONResponse(200, reply)
	tester, _ := newFingerprintTestService(a)
	tester.httpUpstream = up
	c, w = newTestContext()
	require.NoError(t, tester.TestAccountConnection(c, 1, "", "", "default"))
	require.Equal(t, "api-free.deepl.com", up.request.URL.Host)
	require.Contains(t, w.Body.String(), "test_complete")
}

func TestTranslationRejectsUnsupportedInputsAndRedactsErrors(t *testing.T) {
	up := &translationUpstream{response: newJSONResponse(456, "secret error payload")}
	svc := &OpenAIGatewayService{httpUpstream: up}
	a := &Account{Platform: PlatformGoogle, Type: AccountTypeAPIKey, Credentials: map[string]any{"translation_targets": map[string]any{"demo": "en"}}}
	for _, body := range []string{
		`{"model":"demo","messages":[]}`,
		`{"model":"bad","messages":[{"role":"user","content":"test"}]}`,
		`{"model":"demo","messages":[{"role":"user","content":[{"type":"image_url"}]}]}`,
		`{"model":"demo","messages":[{"role":"user","content":"` + strings.Repeat("a", 5001) + `"}]}`,
	} {
		c, w := newTestContext()
		_, err := svc.forwardTranslationChat(t.Context(), c, a, []byte(body))
		require.Error(t, err)
		require.Equal(t, 400, w.Code)
		require.Nil(t, up.request)
	}
	c, w := newTestContext()
	_, err := svc.forwardTranslationChat(t.Context(), c, a, []byte(`{"model":"demo","messages":[{"role":"user","content":"test"}]}`))
	require.Error(t, err)
	require.Equal(t, 429, w.Code)
	require.NotContains(t, w.Body.String(), "secret")
}

func TestTranslationRecordUsage(t *testing.T) {
	for _, withChannel := range []bool{false, true} {
		repo := &openAIRecordUsageLogRepoStub{inserted: true}
		svc := newOpenAIRecordUsageServiceForTest(repo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
		group := &Group{ID: 777, Platform: PlatformGoogle, RateMultiplier: 1}
		want := 20.0
		if withChannel {
			want = 7.0
			pricing := tokenPricingForModels([]string{"my-translation"}, want)
			pricing.Platform = group.Platform
			cs := &ChannelService{}
			cs.cache.Store(populateChannelCache([]Channel{{ID: 1, Status: StatusActive, ModelPricing: []ChannelModelPricing{pricing}, GroupIDs: []int64{group.ID}}}, map[int64]string{group.ID: group.Platform}))
			svc.channelService = cs
		}
		svc.resolver = NewModelPricingResolver(svc.channelService, svc.billingService)
		a := &Account{ID: 1, Platform: group.Platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"translation_targets": map[string]any{"my-translation": "en"}}}
		svc.httpUpstream = &translationUpstream{response: newJSONResponse(200, `[[["Test"]]]`)}
		c, _ := newTestContext()
		result, err := svc.ForwardAsChatCompletions(t.Context(), c, a, []byte(`{"model":"my-translation","messages":[{"role":"user","content":"测试"}]}`), "", "")
		require.NoError(t, err)
		err = svc.RecordUsage(t.Context(), &OpenAIRecordUsageInput{
			Result: result, APIKey: &APIKey{ID: 1, GroupID: &group.ID, Group: group},
			User: &User{ID: 1}, Account: a,
		})
		require.NoError(t, err)
		require.NotNil(t, repo.lastLog)
		require.Equal(t, 2, repo.lastLog.InputTokens)
		require.Zero(t, repo.lastLog.OutputTokens)
		require.InDelta(t, 2*want/1e6, repo.lastLog.InputCost, 1e-10)
	}
}

func TestTranslationPricing(t *testing.T) {
	bs := newTestBillingServiceForResolver()
	svc := &OpenAIGatewayService{billingService: bs, resolver: NewModelPricingResolver(nil, bs)}
	group := &Group{ID: 1, Platform: PlatformGoogle}
	key := &APIKey{Group: group, GroupID: &group.ID}
	check := func(want float64) {
		t.Helper()
		cost, err := svc.calculateOpenAIRecordUsageTokenCost(t.Context(), key, "claude-sonnet-4", 2, time.Now(), UsageTokens{InputTokens: 1000}, 0, false, "", "", nil, false)
		require.NoError(t, err)
		require.InDelta(t, want, cost.ActualCost, 1e-10)
	}
	check(0.04)
	group.Platform = PlatformDeepL
	check(0.05)
	price := 8e-6
	group.ModelPricing = []ChannelModelPricing{{Models: []string{"*"}, InputPrice: &price}}
	check(0.016)
	price = 0
	check(0)
}
