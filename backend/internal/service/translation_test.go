//go:build unit

package service

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type translationUpstream struct {
	HTTPUpstream
	request  *http.Request
	response *http.Response
	requests []*http.Request
	replies  []*http.Response
}

func (u *translationUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.request = req
	u.requests = append(u.requests, req)
	if len(u.replies) > 0 {
		u.response, u.replies = u.replies[0], u.replies[1:]
	}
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
		require.Equal(t, 5000, account.Credentials["translation_max_chars"])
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
		ids := []int64{}
		_, err = svc.UpdateAccount(t.Context(), account.ID, &UpdateAccountInput{GroupIDs: &ids})
		require.ErrorContains(t, err, "only be set at creation")
		_, err = svc.BulkUpdateAccounts(t.Context(), &BulkUpdateAccountsInput{AccountIDs: []int64{account.ID}, GroupIDs: &ids, SkipMixedChannelCheck: true})
		require.ErrorContains(t, err, "only be set at creation")
		updated, err := svc.UpdateAccount(t.Context(), account.ID, &UpdateAccountInput{Credentials: map[string]any{"deepl_plan": "pro", "translation_max_chars": float64(1200), "translation_targets": map[string]any{"my-en": "en-us"}}})
		require.NoError(t, err)
		require.Equal(t, 1200, updated.Credentials["translation_max_chars"])
		require.Equal(t, "test-only", updated.GetCredential("api_key"))
		require.Equal(t, map[string]string{"my-en": "my-en"}, updated.GetModelMapping())
		require.Equal(t, []string{"my-en"}, updated.TranslationModels())
	}
	for _, targets := range []map[string]any{nil, {"*": "en"}, {"a": ""}, {"a": "en&q=x"}} {
		_, err := translationCredentials(PlatformGoogle, AccountTypeAPIKey, map[string]any{"translation_targets": targets})
		require.Error(t, err)
	}
	for _, limit := range []any{nil, 0, -1, 1.5, 5001, "100", true} {
		_, err := translationCredentials(PlatformGoogle, AccountTypeAPIKey, map[string]any{
			"translation_targets": map[string]any{"demo": "en"}, "translation_max_chars": limit,
		})
		require.Error(t, err, "limit=%v", limit)
	}
}

func TestTranslationGoogleChunks(t *testing.T) {
	long := strings.Repeat("中", 4999) + "🌎"
	for _, tc := range []struct {
		limit        int
		prefix, tail string
		chunks       []string
	}{
		{0, long, "x", []string{long, "x"}},
		{1, "🌎", "中文", []string{"🌎", "中", "文"}},
		{3, "a 🌎", "", []string{"a 🌎"}},
		{4, "a 🌎", "中文", []string{"a 🌎中", "文"}},
		{5, "你好。世", "界欢迎你", []string{"你好。", "世界欢迎你"}},
	} {
		c, w := newTestContext()
		up := &translationUpstream{}
		for range tc.chunks {
			up.replies = append(up.replies, newJSONResponse(200, `[[["ok"]]]`))
		}
		svc := &OpenAIGatewayService{httpUpstream: up}
		a := &Account{Platform: PlatformGoogle, Type: AccountTypeAPIKey, Credentials: map[string]any{"translation_targets": map[string]any{"demo": "en"}}}
		if tc.limit > 0 {
			a.Credentials["translation_max_chars"] = tc.limit
		}
		body := `{"model":"demo","messages":[{"role":"user","content":["` + tc.prefix + `",{"type":"text","text":"` + tc.tail + `"}]}]}`
		result, err := svc.forwardTranslationChat(t.Context(), c, a, []byte(body))
		require.NoError(t, err)
		require.Len(t, up.requests, len(tc.chunks))
		for i, req := range up.requests {
			require.NoError(t, req.ParseForm())
			require.Equal(t, tc.chunks[i], req.PostForm.Get("q"))
		}
		units := utf8.RuneCountInString(tc.prefix + tc.tail)
		require.Equal(t, units, result.Usage.InputTokens)
		require.Equal(t, int64(units), gjson.Get(w.Body.String(), "usage.total_tokens").Int())
		require.Equal(t, strings.Repeat("ok", len(tc.chunks)), gjson.Get(w.Body.String(), "choices.0.message.content").String())
	}
}

func TestTranslationChunkFailure(t *testing.T) {
	up := &translationUpstream{replies: []*http.Response{newJSONResponse(200, `[[["partial"]]]`), newJSONResponse(429, "private")}}
	svc := &OpenAIGatewayService{httpUpstream: up}
	a := &Account{Platform: PlatformGoogle, Type: AccountTypeAPIKey, Credentials: map[string]any{"translation_targets": map[string]any{"demo": "en"}, "translation_max_chars": 1}}
	_, status, err := translate(t.Context(), up, a, "demo", strings.Repeat("x", 129))
	require.Error(t, err)
	require.Equal(t, 400, status)
	require.Empty(t, up.requests)
	c, w := newTestContext()
	result, err := svc.forwardTranslationChat(t.Context(), c, a, []byte(`{"model":"demo","stream":true,"messages":[{"role":"user","content":"abc"}]}`))
	require.Error(t, err)
	require.Nil(t, result)
	require.Len(t, up.requests, 2)
	require.Equal(t, 429, w.Code)
	require.NotContains(t, w.Body.String(), "partial")
	require.NotContains(t, w.Body.String(), "private")
	require.NotContains(t, w.Body.String(), "[DONE]")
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
	up := &translationUpstream{replies: []*http.Response{newJSONResponse(200, reply), newJSONResponse(200, `{"translations":[{"text":"世界"}]}`)}}
	svc := &OpenAIGatewayService{httpUpstream: up}
	c, w := newTestContext()
	a.Credentials["translation_max_chars"] = 5
	res, err := svc.ForwardAsChatCompletions(t.Context(), c, a, []byte(`{"model":"demo","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hello world"}]}`), "", "")
	require.NoError(t, err)
	require.True(t, res.Stream)
	require.Equal(t, 11, res.Usage.InputTokens)
	require.Equal(t, "https://api.deepl.com/v2/translate", up.request.URL.String())
	require.Equal(t, "DeepL-Auth-Key private-test", up.request.Header.Get("Authorization"))
	require.Len(t, up.requests, 2)
	raw, err := io.ReadAll(up.requests[0].Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"text":["hello"],"target_lang":"ZH-HANS"}`, string(raw))
	frames := strings.Split(strings.TrimSpace(w.Body.String()), "\n\n")
	require.Len(t, frames, 4)
	require.Contains(t, frames[0], "你好 世界")
	require.Contains(t, frames[1], `"finish_reason":"stop"`)
	require.Contains(t, frames[2], `"prompt_tokens":11`)
	require.Equal(t, "data: [DONE]", frames[3])
	a.Credentials["deepl_plan"] = "free"
	up.replies = []*http.Response{newJSONResponse(200, reply), newJSONResponse(200, reply), newJSONResponse(200, reply)}
	tester, _ := newFingerprintTestService(a)
	tester.httpUpstream = up
	c, w = newTestContext()
	require.NoError(t, tester.TestAccountConnection(c, 1, "", "", "default"))
	require.Equal(t, "api-free.deepl.com", up.request.URL.Host)
	require.Len(t, up.requests, 5)
	require.Contains(t, w.Body.String(), "你好你好你好")
	raw, err = io.ReadAll(up.requests[2].Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"text":["Hello"],"target_lang":"ZH-HANS"}`, string(raw))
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
		`{"model":"demo","messages":[{"role":"user","content":"` + strings.Repeat(" ", 5000) + `"}]}`,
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
		svc.httpUpstream = &translationUpstream{replies: []*http.Response{newJSONResponse(200, `[[["Test"]]]`), newJSONResponse(200, `[[["x"]]]`), newJSONResponse(200, `[[["y"]]]`)}}
		c, _ := newTestContext()
		a.Credentials["translation_max_chars"] = 2
		result, err := svc.ForwardAsChatCompletions(t.Context(), c, a, []byte(`{"model":"my-translation","messages":[{"role":"user","content":"测试全计费"}]}`), "", "")
		require.NoError(t, err)
		err = svc.RecordUsage(t.Context(), &OpenAIRecordUsageInput{
			Result: result, APIKey: &APIKey{ID: 1, GroupID: &group.ID, Group: group},
			User: &User{ID: 1}, Account: a,
		})
		require.NoError(t, err)
		require.NotNil(t, repo.lastLog)
		require.Equal(t, 5, repo.lastLog.InputTokens)
		require.Zero(t, repo.lastLog.OutputTokens)
		require.InDelta(t, 5*want/1e6, repo.lastLog.InputCost, 1e-10)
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

func TestTranslationChatClientPartsAndDiagnostics(t *testing.T) {
	text, err := translationText(gjson.Parse(`[{"role":"system","content":"hidden"},{"role":"user","content":["hi ",{"type":"input_text","text":"世界"}]}]`))
	require.NoError(t, err)
	require.Equal(t, "hi 世界", text)
	up := &translationUpstream{}
	svc := &OpenAIGatewayService{httpUpstream: up}
	for _, tc := range []struct{ messages, reason string }{
		{`null`, "messages array"},
		{`[{"role":"system","content":"hidden"}]`, "role 'user'"},
		{`[{"role":"user","content":"hidden"},{"role":"user","content":" "}]`, "non-blank"},
		{`[{"role":"user","content":null}]`, "messages[0].content"},
		{`[{"role":"user","content":"hidden"},{"role":"user","content":[{"type":"text","text":"hidden"},{"type":"image_url"}]}]`, "messages[1].content[1]"},
	} {
		c, w := newTestContext()
		a := &Account{Platform: PlatformDeepL, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test", "deepl_plan": "free", "translation_targets": map[string]any{"deepl-zh": "ZH-HANS"}}}
		_, err = svc.forwardTranslationChat(t.Context(), c, a, []byte(`{"model":"deepl-zh","messages":`+tc.messages+"}"))
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Contains(t, gjson.Get(w.Body.String(), "error.message").String(), tc.reason)
		require.NotContains(t, w.Body.String(), "hidden")
		require.Nil(t, up.request)
	}
}
