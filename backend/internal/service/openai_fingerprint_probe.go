package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/pkg/dubias"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const fingerprintSamples = 3

type openAIFingerprintTarget struct {
	url, token, model string
	chat, warmup      bool
}

type fingerprintMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Only report usage and rankings to the browser. Raw replies stay local.
type fingerprintSample struct {
	Sample       int    `json:"sample"` // 0 = optional warmup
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
	fmt.Fprintf(&b, "Summarize the common theme of the following project updates in one short sentence. Report ID %s.\n", uuid.NewString())
	for _, area := range []string{"Search", "Exports", "Analytics", "Billing", "Notifications", "Settings", "Dashboard", "Documentation"} {
		for _, task := range []string{"keyboard navigation", "high contrast themes", "font scaling", "screen reader support", "focus indicators", "touch targets", "accessible labels", "reduced motion"} {
			fmt.Fprintf(&b, "- %s: The team has completed the design review for %s and scheduled a usability test with volunteers.\n", area, task)
		}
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

	var history []fingerprintMessage
	outputs := make([]lmfpd.Output, 0, len(challenges))
	first := 1
	if target.warmup {
		first = 0
	}
	for i := first; i <= len(challenges); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		sample := fingerprintSample{Sample: i}
		s.sendEvent(c, TestEvent{Type: "fingerprint_progress", Data: sample})
		var prompt string
		if i == 0 {
			prompt = fingerprintWarmupPrompt()
		} else {
			prompt = challenges[i-1].Prompt
			sample.Expected = challenges[i-1].ExpectedCount
		}
		messages := append(history, fingerprintMessage{Role: "user", Content: prompt})
		text, err := s.requestFingerprintSample(c, account, credentials, target, messages, &sample)
		if err != nil {
			return s.sendErrorAndEnd(c, fmt.Sprintf("Dubias (%d/%d): %v", i, len(challenges), err))
		}
		if i == 0 {
			if len(text) > 4096 {
				return s.sendErrorAndEnd(c, "Dubias warmup reply is too large")
			}
			history = append(messages, fingerprintMessage{Role: "assistant", Content: text})
		} else {
			output := lmfpd.Output{Text: text, ExpectedCount: sample.Expected}
			outputs = append(outputs, output)
			single, err := detector.Analyze([]lmfpd.Output{output}, false)
			if err != nil {
				return s.sendErrorAndEnd(c, err.Error())
			}
			sample.Parsed = len(lmfpd.ParseNumbers(text))
			if len(single.Results) > 0 {
				sample.Candidate = single.PredictionName
				sample.Family = single.FamilyPredictionName
			}
		}
		s.sendEvent(c, TestEvent{Type: "fingerprint_sample", Data: sample})
	}
	analysis, err := detector.Analyze(outputs, true)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	s.sendEvent(c, TestEvent{Type: "fingerprint_result", Data: gin.H{
		"decision": analysis.Decision, "used_outputs": analysis.UsedOutputs,
		"family": analysis.FamilyPredictionName, "built_at": detector.BuiltAt(),
		"results": analysis.Results[:min(3, len(analysis.Results))],
	}})
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}

func (s *AccountTestService) requestFingerprintSample(c *gin.Context, account, credentials *Account, target openAIFingerprintTarget, messages []fingerprintMessage, sample *fingerprintSample) (string, error) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Minute)
	defer cancel()
	payload := gin.H{"model": target.model, "stream": true}
	if target.chat {
		payload["messages"] = messages
		payload["stream_options"] = gin.H{"include_usage": true}
	} else {
		payload["input"] = messages
		payload["store"] = false
		if credentials.IsOAuth() {
			payload["instructions"] = "You are a helpful assistant."
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	var req *http.Request
	if target.chat {
		req, err = newChatTestRequest(c, ctx, account, target.url, target.token, body)
	} else {
		req, err = s.newResponsesTestRequest(ctx, credentials, target.url, target.token, body)
	}
	if err != nil {
		return "", err
	}
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	// The browser sees no model deltas. Keep the SSE connection alive during
	// long generations, including the wait for response headers. Join the only
	// writer before the caller sends another event.
	stopped := make(chan struct{})
	go func(w gin.ResponseWriter) {
		defer close(stopped)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := w.WriteString(": keep-alive\n\n"); err != nil {
					cancel()
					return
				}
				w.Flush()
			}
		}
	}(c.Writer)
	defer func() {
		cancel()
		<-stopped
	}()
	resp, err := s.doOpenAIAccountTestUpstream(req, proxyURL, account, true)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("upstream request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}
	data, err := readUpstreamResponseBodyLimited(resp.Body, min(4<<20, resolveUpstreamResponseReadLimit(s.cfg)))
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return parseFingerprintReply(data, sample)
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
func parseFingerprintReply(body []byte, sample *fingerprintSample) (string, error) {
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
		return "", errors.New("upstream did not return a complete text response")
	}
	return final, nil
}
