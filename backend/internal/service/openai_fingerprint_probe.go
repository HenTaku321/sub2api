package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/dubias"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	fingerprintSamples        = 3
	fingerprintRequestTimeout = 2 * time.Minute
	// Allow three fresh windows at 1 RPM, plus time for occupied slots.
	fingerprintWaitTimeout = (fingerprintSamples + 1) * time.Minute
)

type textProbeTarget struct {
	url, token, model  string
	chat, codex        bool
	effect             bool
	codexInput         *dubiasCodexInput
	protocol           string
	warmup, concurrent bool
	requestedModel     string
	adminID            int64
	retry              *FingerprintRetry
}

func (t textProbeTarget) outputBudget() int {
	if t.effect {
		return 8192
	}
	return 2048
}

// Only report usage, rankings and sanitized diagnostics. Raw replies stay local.
type fingerprintSample struct {
	Sample       int             `json:"sample"` // 0 = optional warmup
	Elapsed      int64           `json:"elapsed_ms"`
	InputTokens  *int            `json:"input_tokens"`
	CachedTokens *int            `json:"cached_tokens"`
	Parsed       int             `json:"parsed,omitempty"`
	Expected     int             `json:"expected,omitempty"`
	Candidate    string          `json:"candidate,omitempty"`
	Family       string          `json:"family,omitempty"`
	Error        string          `json:"error,omitempty"`
	Diagnostic   *TestDiagnostic `json:"diagnostic,omitempty"`
	stopReason   string
}

// Supply a shared prefix only when the round has no filled Codex template.
func fingerprintWarmupPrompt() string {
	var b strings.Builder
	pick := func(options ...string) string { return options[rand.IntN(len(options))] }
	project := pick("a library catalogue", "a museum guide", "a park directory", "a travel planner", "a recipe archive", "a learning portal")
	audience := pick("the design team", "our volunteers", "the project lead", "a new contributor")
	fmt.Fprintf(&b, "I am reviewing accessibility work for %s. Summarize the common theme of these notes for %s in one short sentence.\n", project, audience)
	areas := []string{"Search", "Home page", "Filters", "Bookmarks", "Notifications", "Settings", "Dashboard", "Help center"}
	tasks := []string{"keyboard navigation", "high contrast themes", "font scaling", "screen reader support", "focus indicators", "touch targets", "accessible labels", "reduced motion"}
	for _, i := range rand.Perm(len(areas) * len(tasks)) {
		stage := pick("reviewed the design for", "tested the changes to", "collected feedback on", "drafted improvements to", "documented the requirements for")
		next := pick("scheduled a usability study", "shared a prototype with volunteers", "requested a second review", "updated the test plan", "prepared a follow-up survey")
		fmt.Fprintf(&b, "- %s: The team %s %s and %s.\n", areas[i/len(tasks)], stage, tasks[i%len(tasks)], next)
	}
	return b.String()
}

func (s *AccountTestService) textProbeWarmup(c *gin.Context, account, credentials *Account, target textProbeTarget) ([]openAITestMessage, error) {
	var err error
	var history []openAITestMessage
	if target.warmup {
		// newTextProbeRequest already prepends the filled template. In that
		// case the warmup needs no extra prompt, just the prefix itself.
		var warmup textProbeJob
		if target.codexInput == nil || len(target.codexInput.prefix) == 0 {
			warmup.messages = []openAITestMessage{{Role: "user", Content: fingerprintWarmupPrompt()}}
		}
		err = s.runTextProbeBatch(c, account, credentials, target, []textProbeJob{warmup}, func(result textProbeReply) error {
			if result.err != nil {
				return fmt.Errorf("Dubias warmup: %w", result.err)
			}
			if len(result.text) > 4096 {
				return errors.New("Dubias warmup reply is too large")
			}
			history = append(warmup.messages, openAITestMessage{Role: "assistant", Content: strings.Clone(result.text)})
			if !target.effect {
				s.sendEvent(c, TestEvent{Type: "fingerprint_sample", Data: result.sample})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return history, nil
}

func (s *AccountTestService) newFingerprintRound(c *gin.Context, account, credentials *Account, target textProbeTarget) (*fingerprintRound, error) {
	detector, err := dubias.Load(c.Request.Context())
	if err != nil {
		return nil, fmt.Errorf("Could not load the bundled Dubias reference data: %w", err)
	}
	challenges, err := lmfpd.GenerateChallenges(fingerprintSamples)
	if err != nil {
		return nil, err
	}

	history, err := s.textProbeWarmup(c, account, credentials, target)
	if err != nil {
		return nil, err
	}

	// Each request carries the same completed warmup, never a sibling's reply.
	round := &fingerprintRound{detector: detector, codexInput: target.codexInput}
	for i, challenge := range challenges {
		round.outputs[i].ExpectedCount = challenge.ExpectedCount
		messages := make([]openAITestMessage, len(history), len(history)+1)
		copy(messages, history)
		messages = append(messages, openAITestMessage{Role: "user", Content: challenge.Prompt})
		round.jobs[i] = textProbeJob{
			sample:   fingerprintSample{Sample: i + 1, Expected: challenge.ExpectedCount},
			messages: messages,
		}
	}
	return round, nil
}

func (s *AccountTestService) sendFingerprintError(c *gin.Context, err error, completed int) error {
	var d *TestDiagnostic
	if errors.As(err, &d) {
		d.Completed = completed
		return s.sendDiagnostic(c, d, err.Error())
	}
	return s.sendErrorAndEnd(c, err.Error())
}

func (s *AccountTestService) testOpenAIFingerprint(c *gin.Context, account, credentials *Account, target textProbeTarget) error {
	s.sendEvent(c, TestEvent{Type: "test_start", Model: target.model})
	var round *fingerprintRound
	var jobs []textProbeJob
	var err error
	if retry := target.retry; retry != nil {
		round, err = s.fingerprintRetries.acquire(target.scope(account, credentials), *retry)
		if err != nil {
			code := "fingerprint_retry_unavailable"
			if errors.Is(err, errFingerprintRetryBusy) {
				code = "fingerprint_retry_busy"
			}
			s.sendEvent(c, TestEvent{Type: "error", Code: code, Error: err.Error()})
			return err
		}
		defer s.fingerprintRetries.release(retry.RunID)
		target.codexInput = round.codexInput
		if target.codexInput != nil {
			s.sendEvent(c, TestEvent{Type: "fingerprint_context", Data: target.codexInput.info})
		}
		jobs = round.jobs[retry.Sample-1 : retry.Sample]
	} else {
		if target.codex {
			target.codexInput = s.dubiasTemplateCache().current().generate(target.model)
			s.sendEvent(c, TestEvent{Type: "fingerprint_context", Data: target.codexInput.info})
		}
		round, err = s.newFingerprintRound(c, account, credentials, target)
		if err != nil {
			return s.sendFingerprintError(c, err, 0)
		}
		jobs = round.jobs[:]
	}

	var failure *TestDiagnostic
	score := func(result textProbeReply) error {
		sample := result.sample
		i := sample.Sample - 1
		if result.err != nil {
			var diag *TestDiagnostic
			if !errors.As(result.err, &diag) {
				return result.err
			}
			diag.Completed, diag.Elapsed, diag.secrets = round.completed, sample.Elapsed, nil
			sample.Error, sample.Diagnostic = diag.Error(), diag
			round.failed[i] = true
			failure = diag
			s.sendEvent(c, TestEvent{Type: "fingerprint_sample", Data: sample})
			return nil
		}
		// Non-strict scoring uses the first Expected numbers from ParseNumbers.
		// Keep just that sequence so a retry cannot pin a multi-MiB reply.
		numbers := lmfpd.ParseNumbers(result.text)
		sample.Parsed = len(numbers)
		round.outputs[i].Text = fmt.Sprint(numbers[:min(sample.Parsed, sample.Expected)])
		single, err := round.detector.Analyze(round.outputs[i:i+1], false)
		if err != nil {
			return err
		}
		round.completed++
		round.failed[i] = false
		if len(single.Results) > 0 {
			sample.Candidate = single.PredictionName
			sample.Family = single.FamilyPredictionName
		}
		s.sendEvent(c, TestEvent{Type: "fingerprint_sample", Data: sample})
		return nil
	}
	batchSize := 1
	if target.concurrent {
		batchSize = len(jobs)
	}
	for len(jobs) > 0 {
		if err := s.runTextProbeBatch(c, account, credentials, target, jobs[:batchSize], score); err != nil {
			return s.sendFingerprintError(c, err, round.completed)
		}
		// Do not start another serial request with rejected credentials. Already
		// completed samples can still contribute to the ranking.
		if failure != nil && (failure.HTTP == http.StatusUnauthorized || failure.HTTP == http.StatusForbidden) {
			break
		}
		jobs = jobs[batchSize:]
	}
	if err := c.Request.Context().Err(); err != nil {
		return s.sendFingerprintError(c, err, round.completed)
	}
	// The SDK ignores empty/short replies in non-strict mode. Only three
	// accepted samples produce a calibrated score; one or two give a ranking.
	analysis, err := round.detector.Analyze(round.outputs[:], false)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	// Issue the handle before either terminal event, including when all three
	// requests failed. Scheduled reports are snapshots, never retry sessions.
	if failure != nil && target.retry == nil && !c.GetBool(accountTestBackgroundKey) {
		if id := s.fingerprintRetries.remember(target.scope(account, credentials), round); id != "" {
			s.sendEvent(c, TestEvent{Type: "fingerprint_retry", Data: gin.H{"run_id": id}})
		}
	}
	if analysis.UsedOutputs == 0 && failure != nil {
		// The terminal event updates elapsed/completed; preserve the sample snapshot.
		d := *failure
		return s.sendFingerprintError(c, fmt.Errorf("Dubias (%d/%d): %w", d.Sample, fingerprintSamples, &d), round.completed)
	}
	s.sendEvent(c, TestEvent{Type: "fingerprint_result", Data: &DubiasRanking{
		Decision: analysis.Decision, Used: analysis.UsedOutputs, FamilyID: analysis.FamilyPrediction, Family: analysis.FamilyPredictionName, BuiltAt: round.detector.BuiltAt(), Results: analysis.Results[:min(3, len(analysis.Results))],
	}})
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}

type textProbeJob struct {
	sample   fingerprintSample
	messages []openAITestMessage
}

type textProbeReply struct {
	sample fingerprintSample
	text   string
	err    error
}

// Only the handler goroutine prepares requests, writes SSE and scores replies.
// A buffered result per job lets all workers exit even on early cancellation.
func (s *AccountTestService) runTextProbeBatch(c *gin.Context, account, credentials *Account, target textProbeTarget, jobs []textProbeJob, consume func(textProbeReply) error) error {
	ctx, cancel := context.WithCancel(c.Request.Context())
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
	}()
	requests := make([]*http.Request, len(jobs))
	for i, job := range jobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !target.effect {
			s.sendEvent(c, TestEvent{Type: "fingerprint_progress", Data: job.sample})
		}
		req, err := s.newTextProbeRequest(c, ctx, account, credentials, target, job.messages)
		if err != nil {
			return err
		}
		requests[i] = req
	}
	results := make(chan textProbeReply, len(jobs))
	for i, req := range requests {
		workers.Go(func() {
			result := textProbeReply{sample: jobs[i].sample}
			result.text, result.err = s.requestTextProbe(req, account, &result.sample, target.protocol, jobs[i].messages...)
			results <- result
		})
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for remaining := len(jobs); remaining > 0; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if _, err := c.Writer.WriteString(": keep-alive\n\n"); err != nil {
				return err
			}
			c.Writer.Flush()
		case result := <-results:
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := consume(result); err != nil {
				return err
			}
			remaining--
		}
	}
	return nil
}

func (s *AccountTestService) newTextProbeRequest(c *gin.Context, ctx context.Context, account, credentials *Account, target textProbeTarget, messages []openAITestMessage) (*http.Request, error) {
	switch target.protocol {
	case APIProtocolAnthropic:
		return s.newAnthropicTextRequest(ctx, credentials, target, messages)
	case PlatformGemini:
		return s.newGeminiTextRequest(ctx, credentials, target, messages)
	}
	payload := gin.H{"model": target.model, "stream": true}
	if target.chat {
		payload["messages"] = messages
		payload["stream_options"] = gin.H{"include_usage": true}
	} else if target.protocol == APIProtocolResponses && account.IsDeepseek() {
		responses := createCodexTestPayloadWithPrefix(target.model, nil, messages)
		delete(responses, "instructions")
		payload = responses
	} else if target.codexInput != nil {
		payload = createCodexTestPayloadWithPrefix(target.model, target.codexInput.prefix, messages)
	} else if target.codex {
		payload = createCodexTestPayload(target.model, messages)
	} else {
		payload["input"] = messages
		payload["store"] = false
		if credentials.IsOAuth() {
			payload["instructions"] = "You are a helpful assistant."
		}
	}
	if target.effect && !credentials.IsOAuth() {
		switch {
		case target.chat && account.IsDeepseek():
			payload["max_tokens"] = target.outputBudget()
		case target.chat:
			payload["max_completion_tokens"] = target.outputBudget()
		default:
			payload["max_output_tokens"] = target.outputBudget()
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if target.chat {
		if account.IsDeepseek() {
			body = ensureDeepSeekChatReasoningPlaceholders(account, body)
		}
		return newChatTestRequest(c, ctx, account, target.url, target.token, body)
	}
	req, err := s.newResponsesTestRequest(ctx, credentials, target.url, target.token, body, target.codex)
	if err == nil && account.IsDeepseek() {
		req.Header.Set("Accept", "text/event-stream")
		credentials.ApplyHeaderOverrides(ctx, req.Header)
	}
	return req, err
}

func (s *AccountTestService) newAnthropicTextRequest(ctx context.Context, credentials *Account, target textProbeTarget, messages []openAITestMessage) (*http.Request, error) {
	type wireMessage struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	converted := make([]wireMessage, 0, len(messages))
	for _, item := range messages {
		converted = append(converted, wireMessage{Role: item.Role, Content: item.Content})
	}
	body, err := json.Marshal(map[string]any{"model": target.model, "messages": converted, "max_tokens": target.outputBudget(), "stream": true})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.url, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	for key, value := range claude.DefaultHeaders() {
		req.Header.Set(key, value)
	}
	if credentials.IsOAuth() {
		req.Header.Set("Authorization", "Bearer "+target.token)
		req.Header.Set("anthropic-beta", claude.DefaultBetaHeader)
	} else {
		req.Header.Set("anthropic-beta", claude.APIKeyBetaHeader)
		base := credentials.GetBaseURL()
		if credentials.IsDeepseek() {
			base = credentials.GetAnthropicProtocolBaseURL()
		}
		setAnthropicAPIKeyAuthHeader(req.Header, credentials, target.token, base)
	}
	credentials.ApplyHeaderOverrides(ctx, req.Header)
	return req, nil
}

func (s *AccountTestService) newGeminiTextRequest(ctx context.Context, credentials *Account, target textProbeTarget, messages []openAITestMessage) (*http.Request, error) {
	type part struct {
		Text string `json:"text"`
	}
	type content struct {
		Role  string `json:"role"`
		Parts []part `json:"parts"`
	}
	contents := make([]content, 0, len(messages))
	for _, item := range messages {
		role := "user"
		if item.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, content{Role: role, Parts: []part{{Text: item.Content}}})
	}
	body, err := json.Marshal(map[string]any{"contents": contents, "generationConfig": map[string]any{"temperature": 0.7, "maxOutputTokens": target.outputBudget()}})
	if err != nil {
		return nil, err
	}
	var req *http.Request
	switch credentials.Type {
	case AccountTypeAPIKey:
		req, err = s.buildGeminiAPIKeyRequest(ctx, credentials, target.model, body)
	case AccountTypeOAuth:
		req, err = s.buildGeminiOAuthRequest(ctx, credentials, target.model, body)
	case AccountTypeServiceAccount:
		req, err = s.buildGeminiServiceAccountRequest(ctx, credentials, target.model, body)
	default:
		err = fmt.Errorf("unsupported Gemini account type: %s", credentials.Type)
	}
	if err != nil {
		return nil, err
	}
	credentials.ApplyHeaderOverrides(ctx, req.Header)
	return req, nil
}

func parseAnthropicFingerprintReply(body []byte, sample *fingerprintSample, diag *TestDiagnostic) (string, error) {
	var out strings.Builder
	if gjson.ValidBytes(body) {
		root := gjson.ParseBytes(body)
		if root.Get("error").Exists() || root.Get("type").String() != "message" {
			diag.parse(body)
			return "", diag
		}
		sample.readUsage(root.Get("usage"))
		sample.stopReason = root.Get("stop_reason").String()
		for _, item := range root.Get("content").Array() {
			if item.Get("type").String() == "text" {
				out.WriteString(item.Get("text").String())
			}
		}
		return out.String(), nil
	}
	failed, completed := false, false
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		dataLine, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data := []byte(strings.TrimSpace(dataLine))
		if len(data) == 0 {
			continue
		}
		if string(data) == "[DONE]" {
			completed = true
			continue
		}
		root := gjson.ParseBytes(data)
		if root.Get("type").String() == "error" || root.Get("error").Exists() {
			diag.parse(data)
			failed = true
			continue
		}
		switch root.Get("type").String() {
		case "message_start":
			sample.readUsage(root.Get("message.usage"))
		case "content_block_delta":
			out.WriteString(root.Get("delta.text").String())
		case "message_delta":
			sample.readUsage(root.Get("usage"))
			if reason := root.Get("delta.stop_reason").String(); reason != "" {
				sample.stopReason = reason
			}
		case "message_stop":
			completed = true
		}
	}
	if failed {
		return "", diag
	}
	if !completed {
		diag.Message = "upstream stream ended before completion"
		return "", diag
	}
	return out.String(), nil
}

func parseGeminiFingerprintReply(body []byte, sample *fingerprintSample, diag *TestDiagnostic) (string, error) {
	var out strings.Builder
	completed := false
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:"))
		if line == "" || line == "[DONE]" {
			continue
		}
		root := gjson.Parse(line)
		if root.Get("error").Exists() {
			diag.parse([]byte(line))
			return "", diag
		}
		candidates := root.Get("candidates")
		if !candidates.IsArray() {
			candidates = root.Get("response.candidates")
		}
		for _, candidate := range candidates.Array() {
			for _, item := range candidate.Get("content.parts").Array() {
				if !item.Get("thought").Bool() {
					out.WriteString(item.Get("text").String())
				}
			}
			if reason := candidate.Get("finishReason").String(); reason != "" {
				sample.stopReason = reason
				completed = true
			}
		}
		usage := root.Get("usageMetadata")
		if !usage.Exists() {
			usage = root.Get("response.usageMetadata")
		}
		if usage.Get("promptTokenCount").Type == gjson.Number {
			n := int(usage.Get("promptTokenCount").Int())
			sample.InputTokens = &n
		}
		if usage.Get("cachedContentTokenCount").Type == gjson.Number {
			n := int(usage.Get("cachedContentTokenCount").Int())
			sample.CachedTokens = &n
		}
	}
	if !completed {
		diag.Message = "upstream stream ended before completion"
		return "", diag
	}
	return out.String(), nil
}

// Every upstream request, including warmup, competes for the same slots as
// normal traffic. Reserve only base RPM and never hold a slot between windows.
func (s *AccountTestService) acquireFingerprintSlot(ctx context.Context, account *Account) (func(), error) {
	limit := account.GetBaseRPM()
	var slots *ConcurrencyService
	var rpm RPMReservationCache
	if gw := s.openaiGatewayService; gw != nil {
		slots = gw.concurrencyService
		rpm, _ = gw.rpmCache.(RPMReservationCache)
	}
	if account.Concurrency > 0 && (slots == nil || slots.cache == nil) {
		return nil, errors.New("account concurrency service unavailable")
	}
	if limit > 0 && rpm == nil {
		return nil, errors.New("account RPM service unavailable")
	}

	waiting := "concurrency"
	ctx, cancel := context.WithTimeout(ctx, fingerprintWaitTimeout)
	cause := func() error {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("timed out waiting for account %s", waiting)
		}
		return context.Cause(ctx)
	}
	defer cancel()
	backoff := 100 * time.Millisecond
	var wait time.Duration
	for {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return nil, cause()
			case <-time.After(wait):
			}
		}
		if ctx.Err() != nil {
			return nil, cause()
		}
		release := func() {}
		if account.Concurrency > 0 {
			slot, err := slots.acquireAccountSlot(ctx, account.ID, account.Concurrency, ReservedRPMSlotSuffix)
			if err != nil {
				return nil, errors.New("could not acquire account concurrency slot")
			}
			if !slot.Acquired {
				waiting = "concurrency"
				wait = backoff
				backoff = min(2*backoff, time.Second)
				continue
			}
			release = slot.ReleaseFunc
		}
		if limit <= 0 {
			return release, nil
		}
		retryAfter, err := rpm.TryReserveRPM(ctx, account.ID, limit)
		if err == nil && retryAfter == 0 {
			return release, nil
		}
		release()
		if err != nil {
			return nil, errors.New("could not reserve account RPM")
		}
		waiting = "RPM"
		wait = retryAfter
	}
}

func (s *AccountTestService) requestTextProbe(req *http.Request, account *Account, sample *fingerprintSample, protocol string, messages ...openAITestMessage) (string, error) {
	diag := newTestDiagnostic("concurrency")
	diag.protectRequest(req)
	for _, message := range messages {
		diag.secrets = append(diag.secrets, message.Content)
	}
	diag.Sample = sample.Sample
	defer func() { sample.Elapsed = time.Since(diag.started).Milliseconds() }()
	release, err := s.acquireFingerprintSlot(req.Context(), account)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "", err
		}
		if strings.Contains(err.Error(), "RPM") {
			diag.Stage = "rpm"
		}
		diag.Message = err.Error()
		return "", diag
	}
	defer release()
	ctx, cancel := context.WithTimeout(req.Context(), fingerprintRequestTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	req = req.WithContext(ctx)
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	var resp *http.Response
	if account.IsOpenAI() {
		resp, err = s.doOpenAIAccountTestUpstream(req, proxyURL, account, true)
	} else {
		resp, err = s.httpUpstream.DoWithTLS(req, proxyURL, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
	}
	if err != nil {
		return "", diag.transport(err)
	}
	defer func() { _ = resp.Body.Close() }()
	diag.response(resp)
	if resp.StatusCode != http.StatusOK {
		diag.parse(readTestErrorBody(resp.Body))
		return "", diag
	}
	data, err := readUpstreamResponseBodyLimited(resp.Body, min(4<<20, resolveUpstreamResponseReadLimit(s.cfg)))
	if ctx.Err() != nil {
		return "", diag.transport(ctx.Err())
	}
	if err != nil {
		diag.Message = "could not read upstream response"
		if errors.Is(err, ErrUpstreamResponseBodyTooLarge) {
			diag.Code = "response_too_large"
			diag.Message = "upstream response exceeded the size limit"
		}
		return "", diag
	}
	switch protocol {
	case APIProtocolAnthropic:
		return parseAnthropicFingerprintReply(data, sample, diag)
	case PlatformGemini:
		return parseGeminiFingerprintReply(data, sample, diag)
	}
	return parseFingerprintReply(data, sample, diag)
}

// Missing usage is distinct from an explicit cache miss. These counts apply to
// the whole request. They cannot identify a particular cached message.
func (sample *fingerprintSample) readUsage(usage gjson.Result) {
	parsed, ok := openAIUsageFromGJSON(usage)
	if !ok {
		return
	}
	if usage.Get("input_tokens").Type == gjson.Number || usage.Get("prompt_tokens").Type == gjson.Number {
		sample.InputTokens = &parsed.InputTokens
	}
	for _, path := range []string{
		"input_tokens_details.cached_tokens", "prompt_tokens_details.cached_tokens",
		"cache_read_input_tokens", "cache_read_tokens", "cached_tokens", "prompt_cache_hit_tokens",
	} {
		if usage.Get(path).Type == gjson.Number {
			sample.CachedTokens = &parsed.CacheReadInputTokens
			break
		}
	}
}

// Some compatible endpoints return a single JSON object despite stream=true.
// Prefer final text over deltas. Never concatenate both or include reasoning.
func parseFingerprintReply(body []byte, sample *fingerprintSample, details ...*TestDiagnostic) (string, error) {
	diag := newTestDiagnostic("stream")
	if len(details) > 0 {
		diag = details[0]
	}
	var deltas, doneText strings.Builder
	var final string
	var complete, failed bool
	unary := gjson.ValidBytes(body)
	consume := func(kind string, data []byte) {
		if !gjson.ValidBytes(data) {
			failed = true
			return
		}
		root := gjson.ParseBytes(data)
		if root.Get("error").Type != gjson.Null || kind == "error" {
			diag.parse(data)
			failed = true
			return
		}
		sample.readUsage(root.Get("usage"))
		if choice := root.Get("choices.0"); choice.Exists() {
			deltas.WriteString(choice.Get("delta.content").String())
			if unary {
				final = choice.Get("message.content").String()
				complete = true
			}
			switch choice.Get("finish_reason").String() {
			case "stop", "end_turn", "completed":
				complete = true
			case "":
			default:
				failed = true
			}
			return
		}
		switch kind {
		case "response.output_text.delta":
			deltas.WriteString(root.Get("delta").String())
			return
		case "response.output_text.done":
			doneText.WriteString(root.Get("text").String())
			return
		case "response.output_item.done":
			if root.Get("item.type").String() == "message" {
				final = root.Get(`item.content.#(type=="output_text").text`).String()
			}
			return
		case "response.failed", "response.incomplete", "response.refusal.delta":
			diag.parse(data)
			failed = true
			return
		case "response.completed", "response.done":
			root = root.Get("response")
			sample.readUsage(root.Get("usage"))
		default:
			if !unary {
				return
			}
		}
		if status := root.Get("status").String(); status != "" && status != "completed" {
			diag.parse([]byte(root.Raw))
			failed = true
		}
		complete = true
		if text := extractOpenAIResponsesText([]byte(root.Raw)); text != "" {
			final = text
		}
	}
	if unary {
		consume(gjson.GetBytes(body, "type").String(), body)
	} else {
		forEachOpenAISSEFrame(string(body), consume)
	}
	if final == "" {
		final = doneText.String()
	}
	if final == "" {
		final = deltas.String()
	}
	if failed || !complete || strings.TrimSpace(final) == "" {
		if diag.Message == "" {
			diag.Message = "upstream did not return a complete text response"
		}
		return "", diag
	}
	return final, nil
}
