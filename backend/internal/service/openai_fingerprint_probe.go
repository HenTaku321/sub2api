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

type openAIFingerprintTarget struct {
	url, token, model  string
	chat, codex        bool
	warmup, concurrent bool
}

// Only report usage and rankings to the browser. Raw replies stay local.
type fingerprintSample struct {
	Sample       int    `json:"sample"` // 0 = optional warmup
	Elapsed      int64  `json:"elapsed_ms"`
	InputTokens  *int   `json:"input_tokens"`
	CachedTokens *int   `json:"cached_tokens"`
	Parsed       int    `json:"parsed,omitempty"`
	Expected     int    `json:"expected,omitempty"`
	Candidate    string `json:"candidate,omitempty"`
	Family       string `json:"family,omitempty"`
}

// Use a distinct, substantial prefix for each run. Each challenge branches
// from this same conversation, without copying earlier number sequences.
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

func (s *AccountTestService) testOpenAIFingerprint(c *gin.Context, account, credentials *Account, target openAIFingerprintTarget) error {
	ctx := c.Request.Context()
	s.sendEvent(c, TestEvent{Type: "test_start", Model: target.model})
	detector, err := dubias.Load(ctx)
	if err != nil {
		return s.sendErrorAndEnd(c, "Could not load the bundled Dubias reference data: "+err.Error())
	}
	challenges, err := lmfpd.GenerateChallenges(fingerprintSamples)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}

	completed := 0
	finishError := func(err error) error {
		var d *TestDiagnostic
		if errors.As(err, &d) {
			d.Completed = completed
			return s.sendDiagnostic(c, d, err.Error())
		}
		return s.sendErrorAndEnd(c, err.Error())
	}
	var history []openAITestMessage
	if target.warmup {
		prompt := fingerprintWarmupPrompt()
		warmup := fingerprintJob{messages: []openAITestMessage{{Role: "user", Content: prompt}}}
		err = s.runFingerprintBatch(c, account, credentials, target, []fingerprintJob{warmup}, func(result fingerprintReply) error {
			if len(result.text) > 4096 {
				return errors.New("Dubias warmup reply is too large")
			}
			history = append(warmup.messages, openAITestMessage{Role: "assistant", Content: result.text})
			s.sendEvent(c, TestEvent{Type: "fingerprint_sample", Data: result.sample})
			return nil
		})
		if err != nil {
			return finishError(err)
		}
	}

	// Each request carries the same completed warmup, never a sibling's reply.
	jobs := make([]fingerprintJob, len(challenges))
	outputs := make([]lmfpd.Output, len(challenges))
	for i, challenge := range challenges {
		messages := make([]openAITestMessage, len(history), len(history)+1)
		copy(messages, history)
		jobs[i] = fingerprintJob{
			sample:   fingerprintSample{Sample: i + 1, Expected: challenge.ExpectedCount},
			messages: append(messages, openAITestMessage{Role: "user", Content: challenge.Prompt}),
		}
	}
	score := func(result fingerprintReply) error {
		completed++
		sample := result.sample
		output := lmfpd.Output{Text: result.text, ExpectedCount: sample.Expected}
		outputs[sample.Sample-1] = output
		single, err := detector.Analyze([]lmfpd.Output{output}, false)
		if err != nil {
			return err
		}
		sample.Parsed = len(lmfpd.ParseNumbers(result.text))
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
		if err := s.runFingerprintBatch(c, account, credentials, target, jobs[:batchSize], score); err != nil {
			return finishError(err)
		}
		jobs = jobs[batchSize:]
	}
	analysis, err := detector.Analyze(outputs, true)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	s.sendEvent(c, TestEvent{Type: "fingerprint_result", Data: &DubiasRanking{
		Decision: analysis.Decision, Used: analysis.UsedOutputs, FamilyID: analysis.FamilyPrediction, Family: analysis.FamilyPredictionName, BuiltAt: detector.BuiltAt(), Results: analysis.Results[:min(3, len(analysis.Results))],
	}})
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}

type fingerprintJob struct {
	sample   fingerprintSample
	messages []openAITestMessage
}

type fingerprintReply struct {
	sample fingerprintSample
	text   string
	err    error
}

// Only the handler goroutine prepares requests, writes SSE and scores replies.
// A buffered result per job lets all workers exit even on early cancellation.
func (s *AccountTestService) runFingerprintBatch(c *gin.Context, account, credentials *Account, target openAIFingerprintTarget, jobs []fingerprintJob, consume func(fingerprintReply) error) error {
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
		s.sendEvent(c, TestEvent{Type: "fingerprint_progress", Data: job.sample})
		req, err := s.newFingerprintRequest(c, ctx, account, credentials, target, job.messages)
		if err != nil {
			return err
		}
		requests[i] = req
	}
	results := make(chan fingerprintReply, len(jobs))
	for i, req := range requests {
		workers.Go(func() {
			result := fingerprintReply{sample: jobs[i].sample}
			result.text, result.err = s.requestFingerprintSample(req, account, &result.sample, jobs[i].messages...)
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
			if result.err != nil {
				if result.sample.Sample == 0 {
					return fmt.Errorf("Dubias warmup: %w", result.err)
				}
				return fmt.Errorf("Dubias (%d/%d): %w", result.sample.Sample, fingerprintSamples, result.err)
			}
			if err := consume(result); err != nil {
				return err
			}
			remaining--
		}
	}
	return nil
}

func (s *AccountTestService) newFingerprintRequest(c *gin.Context, ctx context.Context, account, credentials *Account, target openAIFingerprintTarget, messages []openAITestMessage) (*http.Request, error) {
	payload := gin.H{"model": target.model, "stream": true}
	if target.chat {
		payload["messages"] = messages
		payload["stream_options"] = gin.H{"include_usage": true}
	} else if target.codex {
		payload = createCodexTestPayload(target.model, messages)
	} else {
		payload["input"] = messages
		payload["store"] = false
		if credentials.IsOAuth() {
			payload["instructions"] = "You are a helpful assistant."
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if target.chat {
		return newChatTestRequest(c, ctx, account, target.url, target.token, body)
	}
	return s.newResponsesTestRequest(ctx, credentials, target.url, target.token, body, target.codex)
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

func (s *AccountTestService) requestFingerprintSample(req *http.Request, account *Account, sample *fingerprintSample, messages ...openAITestMessage) (string, error) {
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
	resp, err := s.doOpenAIAccountTestUpstream(req, proxyURL, account, true)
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
