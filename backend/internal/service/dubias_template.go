package service

import (
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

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
	latest   atomic.Pointer[dubiasTemplate]
}

// ObserveDubiasResponses runs only after a successful bare Responses request.
// Never queue a body for background processing or wait on another sampler.
func (s *OpenAIGatewayService) ObserveDubiasResponses(ua string, body []byte, result *OpenAIForwardResult) {
	if result == nil || result.ClientDisconnect || result.ImageCount > 0 || result.ImageEndpoint || !result.SucceededForScheduling() || len(body) == 0 || len(body) > 2<<20 {
		return
	}
	cache := &s.dubiasTemplates
	if cache.current() != nil {
		return
	}
	if !openai.IsCodexOfficialClientRequestStrict(ua) || !cache.sampling.TryLock() {
		return
	}
	defer cache.sampling.Unlock()
	if cache.current() != nil {
		return
	}
	if t := extractDubiasTemplate(body, result.Usage.InputTokens); t != nil {
		cache.latest.Store(t)
	}
}

func (s *AccountTestService) dubiasTemplate() *dubiasTemplate {
	if s == nil || s.openaiGatewayService == nil {
		return nil
	}
	return s.openaiGatewayService.dubiasTemplates.current()
}

func (cache *dubiasTemplateCache) current() *dubiasTemplate {
	t := cache.latest.Load()
	if t == nil || time.Since(t.status.CapturedAt) >= dubiasTemplateTTL {
		return nil
	}
	return t
}

func (s *DubiasService) CodexTemplateStatus() *DubiasTemplateStatus {
	if t := s.tests.dubiasTemplate(); t != nil {
		status := t.status
		return &status
	}
	return nil
}

func extractDubiasTemplate(body []byte, inputTokens int) *dubiasTemplate {
	root := parseRawJSONView(body)
	if kind := root.Get("type").String(); kind != "" && kind != "response.create" {
		return nil
	}
	if root.Get("previous_response_id").String() != "" || root.Get("conversation").String() != "" ||
		HasCompactionTriggerInInput(body) || IsExplicitImageGenerationIntentValidated("/v1/responses", root.Get("model").String(), body) {
		return nil
	}
	input := root.Get("input")
	if !input.IsArray() {
		return nil
	}
	t := &dubiasTemplate{}
	valid, hasUser := true, false
	input.ForEach(func(_, item gjson.Result) bool {
		kind := item.Get("type").String()
		if kind != "message" && kind != "" {
			// Ignore tool pairs and reasoning entirely. Never reconstruct a
			// conversation from references, compacted items or image calls.
			switch kind {
			case "item_reference", "compaction", "image_generation_call":
				valid = false
			}
			return valid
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
			valid = false
			return false
		}
		add := func(text gjson.Result) bool {
			if text.Type != gjson.String || t.parts >= dubiasMaxParts {
				valid = false
				return false
			}
			// Estimate only relative text lengths on the gateway path. Never
			// tokenize live user data. Account for multibyte text separately.
			n := utf8.RuneCountInString(text.Str)
			weight := max(1, (n+3)/4+(len(text.Str)-n)*3/8)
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
				case "input_text", "output_text":
					return add(part.Get("text"))
				default:
					valid = false
					return false
				}
			})
		}
		if len(m.weights) == 0 || !valid {
			valid = false
			return false
		}
		t.messages = append(t.messages, m)
		hasUser = hasUser || role == "user"
		return true
	})
	if !valid || !hasUser {
		return nil
	}
	// Usage includes instructions and tool definitions, so it is only an
	// upper bound on the amount of text that needs replacing.
	budget := min(t.total, dubiasFillLimit)
	if inputTokens > 0 {
		budget = min(budget, max(t.parts, inputTokens))
	}
	t.status = DubiasTemplateStatus{CapturedAt: time.Now(), Messages: len(t.messages), InputTokens: inputTokens, FillTokens: budget}
	return t
}

// Only this summary goes to SSE, scheduled history and the clipboard.
type DubiasContext struct {
	Source     string `json:"source"`
	FillTokens int    `json:"fill_tokens,omitempty"`
}

// Immutable per round, including warmup and individual retries.
type dubiasCodexInput struct {
	info   DubiasContext
	prefix []map[string]any
}

func (t *dubiasTemplate) generate(model string) *dubiasCodexInput {
	fallback := &dubiasCodexInput{info: DubiasContext{Source: "fallback"}}
	if t == nil {
		return fallback
	}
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
