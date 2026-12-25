//go:build unit

package service

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const dubiasTestUA = "codex-tui/0.179.0"
const dubiasFullRequest = `{"type":"response.create","model":"canary-model","instructions":"canary-system","metadata":{"tenant":"canary-tenant"},"prompt_cache_key":"canary-key","tools":[{"type":"function","name":"canary-tool"}],"input":[
    {"role":"developer","content":"canary-policy"},
    {"type":"message","role":"user","content":[{"type":"input_text","text":"canary-prompt"},{"type":"input_text","text":"canary-more"}]},
    {"type":"reasoning","encrypted_content":"canary-opaque"},
    {"type":"function_call","name":"canary-fn","arguments":"canary-args"},
    {"type":"function_call_output","output":"canary-result"},
    {"type":"message","role":"assistant","content":[{"type":"output_text","text":"canary-reply"}]},
    {"type":"message","role":"user","content":"canary-last"}
]}`

func TestDubiasTemplateEligibilityAndLifetime(t *testing.T) {
	gw := &OpenAIGatewayService{}
	svc := &AccountTestService{openaiGatewayService: gw}
	plans := NewDubiasService(nil, svc)
	body := []byte(dubiasFullRequest)
	ok := &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.completed", Usage: OpenAIUsage{InputTokens: 4200}}
	gw.ObserveDubiasResponses("other-codex_cli_rs/1", body, ok)
	for _, result := range []*OpenAIForwardResult{nil, {ClientDisconnect: true}, {ImageCount: 1}, {OpenAIWSMode: true, UpstreamTerminalEvent: "response.failed"}} {
		gw.ObserveDubiasResponses(dubiasTestUA, body, result)
	}
	for _, field := range []string{
		`"previous_response_id":"resp_private"`, `"conversation":"thread"`,
		`"model":"gpt-image-2"`, `"type":"session.update"`,
	} {
		gw.ObserveDubiasResponses(dubiasTestUA, []byte(`{`+field+`,"input":[{"role":"user","content":"text"}]}`), ok)
	}
	for _, item := range []string{
		`{"type":"compaction_trigger"}`, `{"type":"item_reference"}`,
		`{"role":"user","content":[{"type":"input_image","image_url":"private"}]}`,
		`{"role":"canary-invalid-role","content":"text"}`,
	} {
		gw.ObserveDubiasResponses(dubiasTestUA, []byte(`{"input":[{"role":"user","content":"text"},`+item+`]}`), ok)
	}
	require.Nil(t, plans.CodexTemplateStatus())
	require.Equal(t, "fallback", svc.dubiasTemplate().generate("gpt-5.4").info.Source)
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			gw.ObserveDubiasResponses(dubiasTestUA, body, ok)
			_ = plans.CodexTemplateStatus()
		})
	}
	wg.Wait()
	first := svc.dubiasTemplate()
	require.NotNil(t, first)
	require.Equal(t, 4, plans.CodexTemplateStatus().Messages)
	require.Equal(t, 4200, plans.CodexTemplateStatus().InputTokens)
	require.NotContains(t, fmt.Sprintf("%#v", first), "canary")
	// A second account's HTTP request cannot replace the active slot early.
	next := []byte(`{"input":[{"role":"user","content":"replacement"}]}`)
	gw.ObserveDubiasResponses(dubiasTestUA, next, &OpenAIForwardResult{})
	require.Same(t, first, svc.dubiasTemplate())
	old := *first
	old.status.CapturedAt = time.Now().Add(-23*time.Hour - 59*time.Minute)
	gw.dubiasTemplates.latest.Store(&old)
	gw.ObserveDubiasResponses(dubiasTestUA, next, &OpenAIForwardResult{})
	require.Same(t, &old, svc.dubiasTemplate())
	old.status.CapturedAt = time.Now().Add(-24 * time.Hour)
	gw.dubiasTemplates.latest.Store(&old)
	require.Nil(t, plans.CodexTemplateStatus())
	require.Equal(t, "fallback", svc.dubiasTemplate().generate("gpt-5.4").info.Source)
	gw.ObserveDubiasResponses(dubiasTestUA, next, &OpenAIForwardResult{})
	require.Equal(t, 1, plans.CodexTemplateStatus().Messages)
}

func TestDubiasTemplateTokenBudget(t *testing.T) {
	body := fmt.Sprintf(`{"input":[{"role":"user","content":%q},{"role":"assistant","content":%q}]}`,
		strings.Repeat(" hello", 75000), strings.Repeat(" world", 25000))
	template := extractDubiasTemplate([]byte(body), 100000)
	require.NotNil(t, template)
	require.Equal(t, dubiasFillLimit, template.status.FillTokens)
	codec, err := openAIInputTokensCodecForModel("gpt-5.4")
	require.NoError(t, err)
	input := template.generate("gpt-5.4")
	require.Equal(t, "sampled", input.info.Source)
	require.Len(t, input.prefix, 2)
	total := 0
	for i, msg := range input.prefix {
		n, err := codec.Count(msg["content"].(string))
		require.NoError(t, err)
		require.InDelta(t, []int{12288, 4096}[i], n, 2)
		total += n
	}
	require.Equal(t, input.info.FillTokens, total)
	require.LessOrEqual(t, total, dubiasFillLimit)
}

func TestDubiasTemplateRoundIsolationAndRetry(t *testing.T) {
	account := dubiasTestAccount()
	account.ID = 28
	svc, up := newFingerprintTestService(account,
		newJSONResponse(200, `{"output_text":"warmup answer"}`), validFingerprintResponse(),
		newJSONResponse(503, "busy"), validFingerprintResponse(), validFingerprintResponse())
	gw := &OpenAIGatewayService{}
	svc.SetOpenAIGatewayService(gw)
	gw.ObserveDubiasResponses(dubiasTestUA, []byte(dubiasFullRequest), &OpenAIForwardResult{})
	opt := AccountTestOptions{UseCodex: true, FingerprintWarmup: true}
	c, rec := newTestContext()
	require.NoError(t, svc.TestAccountConnection(c, account.ID, "gpt-5.4", "", AccountTestModeFingerprint, opt))
	require.Contains(t, rec.Body.String(), `"source":"sampled"`)
	require.NotContains(t, rec.Body.String(), "canary")
	opt.FingerprintRetry = &FingerprintRetry{RunID: fingerprintRetryID(t, rec.Body.String()), Sample: 2}
	gw.dubiasTemplates.latest.Store(nil)
	c, rec = newTestContext()
	require.NoError(t, svc.TestAccountConnection(c, account.ID, "gpt-5.4", "", AccountTestModeFingerprint, opt))
	require.Contains(t, rec.Body.String(), `"source":"sampled"`)
	require.Len(t, up.requests, 5)
	var warmup []gjson.Result
	var failed string
	for i, req := range up.requests {
		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "canary")
		require.Equal(t, "Bearer private-test-key", req.Header.Get("Authorization"))
		root := gjson.ParseBytes(raw)
		require.Equal(t, "gpt-5.4", root.Get("model").String())
		for _, key := range []string{"tools", "prompt_cache_key", "metadata", "type", "previous_response_id"} {
			require.False(t, root.Get(key).Exists())
		}
		messages := root.Get("input").Array()
		if i == 0 {
			require.Len(t, messages, 5)
			require.Equal(t, "developer", messages[0].Get("role").String())
			require.False(t, messages[0].Get("type").Exists())
			require.Len(t, messages[1].Get("content").Array(), 2)
			require.Equal(t, "output_text", messages[2].Get("content.0.type").String())
			require.Equal(t, gjson.String, messages[3].Get("content").Type)
			warmup = messages
			continue
		}
		require.Len(t, messages, 7)
		for j, msg := range warmup {
			require.JSONEq(t, msg.Raw, messages[j].Raw)
		}
		require.Equal(t, "warmup answer", messages[5].Get("content.0.text").String())
		require.Equal(t, "user", messages[6].Get("role").String())
		require.NotEmpty(t, messages[6].Get("content.0.text").String())
		if i == 2 {
			failed = string(raw)
		}
		if i == 4 {
			require.JSONEq(t, failed, string(raw))
		}
	}
}

func TestDubiasTemplateScheduledContext(t *testing.T) {
	for _, source := range []string{"sampled", "fallback", "disabled"} {
		t.Run(source, func(t *testing.T) {
			svc, _ := newFingerprintTestService(dubiasTestAccount(), validFingerprintResponse(), validFingerprintResponse(), validFingerprintResponse())
			gw := &OpenAIGatewayService{}
			svc.SetOpenAIGatewayService(gw)
			if source != "fallback" {
				gw.ObserveDubiasResponses(dubiasTestUA, []byte(dubiasFullRequest), &OpenAIForwardResult{})
			}
			run := svc.runDubias(t.Context(), &DubiasPlan{AccountID: 1, ModelID: "gpt-5.4", DubiasOptions: DubiasOptions{UseCodex: source != "disabled"}})
			require.Equal(t, "scored", run.Status, run.Error)
			if source == "disabled" {
				require.Nil(t, run.CodexContext)
				return
			}
			require.NotNil(t, run.CodexContext)
			require.Equal(t, source, run.CodexContext.Source)
			data, err := json.Marshal(run)
			require.NoError(t, err)
			require.NotContains(t, string(data), "canary")
			require.NotContains(t, string(data), "private-test-key")
			require.NotContains(t, string(data), "prefix")
		})
	}
}
