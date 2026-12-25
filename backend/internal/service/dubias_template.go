package service

import (
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/dubias"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

const (
	dubiasTemplateTTL = 24 * time.Hour
	dubiasFillLimit   = 16_384
	dubiasMaxParts    = 512
)

// No strings, request buffers, gjson results, IDs or client-supplied options
// survive capture. The only variable-length data are bounded numeric shapes.
type dubiasMessageShape struct {
	role            int
	implicit, plain bool
	weights         []int
}

var dubiasRoles = [...]string{"user", "assistant", "developer", "system"}

type DubiasTemplateStatus struct {
	CapturedAt  time.Time `json:"captured_at"`
	Messages    int       `json:"messages"`
	InputTokens int       `json:"input_tokens,omitempty"`
	FillTokens  int       `json:"fill_tokens"`
}

type dubiasTemplate struct {
	status       DubiasTemplateStatus
	messages     []dubiasMessageShape
	total, parts int
}

type dubiasTemplateCache struct {
	sampling sync.Mutex
	latest   atomic.Pointer[dubiasTemplateState]
	changes  dubias.ChangeSignal
}

// Publish either a template or a fixed reason code, never request data.
type dubiasTemplateState struct {
	template *dubiasTemplate
	reason   string
}

// ObserveDubiasResponses runs only after a successful bare Responses request.
// Never queue a body for background processing or wait on another sampler.
func (s *OpenAIGatewayService) ObserveDubiasResponses(ua string, body []byte, result *OpenAIForwardResult) {
	if result == nil || result.ClientDisconnect || !result.SucceededForScheduling() {
		return
	}
	cache := &s.dubiasTemplates
	prev := cache.current()
	if prev.template != nil {
		return
	}
	// Unrelated clients must not occupy the sampler or overwrite the last
	// actual Codex rejection. Only report the first unmatched request.
	if !openai.IsCodexOfficialClientRequestStrict(ua) {
		if prev.reason == "waiting" && cache.latest.CompareAndSwap(nil, &dubiasTemplateState{reason: "unmatched"}) {
			cache.changes.Notify()
		}
		return
	}
	if !cache.sampling.TryLock() {
		return
	}
	defer cache.sampling.Unlock()
	prev = cache.current()
	if prev.template != nil {
		return
	}
	var next dubiasTemplateState
	switch {
	case result.ImageCount > 0 || result.ImageEndpoint:
		next.reason = "image"
	case len(body) > 2<<20:
		next.reason = "oversize"
	default:
		next.template, next.reason = extractDubiasTemplate(body, result.Usage.InputTokens)
	}
	if next.template != nil || next.reason != prev.reason {
		cache.latest.Store(&next)
		cache.changes.Notify()
	}
}

func (s *AccountTestService) dubiasTemplateCache() *dubiasTemplateCache {
	if s == nil || s.openaiGatewayService == nil {
		return nil
	}
	return &s.openaiGatewayService.dubiasTemplates
}

func (cache *dubiasTemplateCache) current() dubiasTemplateState {
	if cache == nil {
		return dubiasTemplateState{reason: "unavailable"}
	}
	state := cache.latest.Load()
	if state == nil {
		return dubiasTemplateState{reason: "waiting"}
	}
	if state.template != nil && time.Since(state.template.status.CapturedAt) >= dubiasTemplateTTL {
		return dubiasTemplateState{reason: "expired"}
	}
	return *state
}

func (s *DubiasService) CodexTemplateChanges() (uint64, <-chan struct{}) {
	if cache := s.tests.dubiasTemplateCache(); cache != nil {
		return cache.changes.Watch()
	}
	return 0, nil
}

func (s *DubiasService) CodexTemplateStatus() (*DubiasTemplateStatus, string) {
	state := s.tests.dubiasTemplateCache().current()
	if state.template == nil {
		return nil, state.reason
	}
	status := state.template.status
	return &status, ""
}

func dubiasTextWeight(text string) int {
	// Estimate relative lengths on the gateway path; never tokenize live data.
	n := utf8.RuneCountInString(text)
	return max(1, (n+3)/4+(len(text)-n)*3/8)
}

func extractDubiasTemplate(body []byte, inputTokens int) (*dubiasTemplate, string) {
	root := parseRawJSONView(body)
	if kind := root.Get("type").String(); kind != "" && kind != "response.create" {
		return nil, "unsupported"
	}
	if root.Get("previous_response_id").String() != "" || root.Get("conversation").String() != "" {
		return nil, "incremental"
	}
	// Routing considers an advertised image tool a capability requirement.
	// Sampling a completed text turn must not confuse that with using it.
	choice := root.Get("tool_choice")
	if isOpenAIImageGenerationModel(root.Get("model").String()) || openAIJSONToolChoiceSelectsExplicitImageGeneration(choice) ||
		(choice.String() == "required" && openAIJSONToolsContainNativeImageGeneration(root.Get("tools"))) {
		return nil, "image"
	}
	input := root.Get("input")
	t := &dubiasTemplate{}
	if input.Type == gjson.String && strings.TrimSpace(input.Str) != "" {
		// Responses shorthand is a single implicit user message.
		t.total, t.parts = dubiasTextWeight(input.Str), 1
		t.messages = []dubiasMessageShape{{role: 0, implicit: true, plain: true, weights: []int{t.total}}}
	} else if input.IsArray() {
		if reason := t.readMessages(input); reason != "" {
			return nil, reason
		}
	} else {
		return nil, "no_text"
	}
	// Usage includes instructions and tool definitions, so it is only an
	// upper bound on the amount of text that needs replacing.
	budget := min(t.total, dubiasFillLimit)
	if inputTokens > 0 {
		budget = min(budget, max(t.parts, inputTokens))
	}
	t.status = DubiasTemplateStatus{CapturedAt: time.Now(), Messages: len(t.messages), InputTokens: inputTokens, FillTokens: budget}
	return t, ""
}

func (t *dubiasTemplate) readMessages(input gjson.Result) string {
	reason, hasUser := "", false
	input.ForEach(func(_, item gjson.Result) bool {
		kind := item.Get("type").String()
		if kind != "message" && kind != "" {
			// Drop tools, reasoning and opaque compaction history. A compaction
			// request itself is not a text turn, nor is a referenced input.
			switch kind {
			case "item_reference":
				reason = "incremental"
			case "compaction_trigger":
				reason = "compact"
			case "image_generation_call":
				reason = "image"
			}
			return reason == ""
		}
		role := item.Get("role").String()
		m := dubiasMessageShape{role: -1, implicit: kind == ""}
		for i, name := range dubiasRoles {
			if name == role {
				m.role = i
				break
			}
		}
		if m.role < 0 {
			reason = "unsupported"
			return false
		}
		add := func(text gjson.Result) bool {
			if text.Type != gjson.String {
				reason = "unsupported"
				return false
			}
			if t.parts >= dubiasMaxParts {
				reason = "too_many_parts"
				return false
			}
			weight := dubiasTextWeight(text.Str)
			hasUser = hasUser || (role == "user" && strings.TrimSpace(text.Str) != "")
			m.weights = append(m.weights, weight)
			t.total += weight
			t.parts++
			return true
		}
		content := item.Get("content")
		m.plain = content.Type == gjson.String
		if m.plain {
			add(content)
		} else if content.IsArray() {
			content.ForEach(func(_, part gjson.Result) bool {
				switch part.Get("type").String() {
				case "input_text", "output_text", "text":
					return add(part.Get("text"))
				case "input_image":
					reason = "image"
				default:
					reason = "unsupported"
				}
				return false
			})
		}
		if reason != "" {
			return false
		}
		if len(m.weights) == 0 {
			reason = "no_text"
			return false
		}
		t.messages = append(t.messages, m)
		return true
	})
	if reason == "" && !hasUser {
		return "no_text"
	}
	return reason
}

// Only this summary goes to SSE, scheduled history and the clipboard.
type DubiasContext struct {
	Source     string `json:"source"`
	FillTokens int    `json:"fill_tokens,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// Immutable per round, including warmup and individual retries.
type dubiasCodexInput struct {
	info   DubiasContext
	prefix []map[string]any
}

func (state dubiasTemplateState) generate(model string) *dubiasCodexInput {
	t := state.template
	if t == nil {
		return &dubiasCodexInput{info: DubiasContext{Source: "fallback", Reason: state.reason}}
	}
	fallback := &dubiasCodexInput{info: DubiasContext{Source: "fallback", Reason: "generation_failed"}}
	codec, err := openAIInputTokensCodecForModel(model)
	if err != nil {
		return fallback
	}
	budget := t.status.FillTokens
	// ASCII notes avoid splitting a Unicode code point at a token boundary.
	// Encode once, then apportion the tokens by cumulative weight, reserving
	// at least one token per part even for very skewed histories.
	var notes strings.Builder
	for notes.Len() < budget*8 {
		notes.WriteString(dubiasDevelopmentNote())
	}
	_, tokens, err := codec.Encode(notes.String())
	if err != nil || len(tokens) < budget {
		return fallback
	}
	out := &dubiasCodexInput{info: DubiasContext{Source: "sampled"}}
	offset, weight, parts := 0, 0, 0
	for _, m := range t.messages {
		role := dubiasRoles[m.role]
		item := map[string]any{"role": role}
		if !m.implicit {
			item["type"] = "message"
		}
		kind := "input_text"
		if role == "assistant" {
			kind = "output_text"
		}
		content := make([]map[string]string, 0, len(m.weights))
		for _, w := range m.weights {
			weight += w - 1
			parts++
			end := parts
			if t.total > t.parts {
				end += int(int64(weight) * int64(budget-t.parts) / int64(t.total-t.parts))
			}
			text := strings.Join(tokens[offset:end], "")
			offset = end
			count, err := codec.Count(text)
			if err != nil || out.info.FillTokens+count > dubiasFillLimit {
				return fallback
			}
			out.info.FillTokens += count
			if m.plain {
				item["content"] = text
			} else {
				content = append(content, map[string]string{"type": kind, "text": text})
			}
		}
		if !m.plain {
			item["content"] = content
		}
		out.prefix = append(out.prefix, item)
	}
	return out
}

func dubiasDevelopmentNote() string {
	pick := func(values ...string) string { return values[rand.IntN(len(values))] }
	area := pick("search panel", "project dashboard", "document editor", "review queue", "activity feed", "preview pane", "file browser", "settings page")
	change := pick("keeps focus on the active control", "preserves the selected view", "uses consistent spacing", "shows a clear empty state", "retains the scroll position", "keeps the layout stable")
	when := pick("after a refresh", "during navigation", "when a filter changes", "while the list loads", "when the window is resized", "after a draft is saved")
	return "The " + area + " " + change + " " + when + ". "
}
