package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

func IsTranslationPlatform(platform string) bool {
	return platform == PlatformGoogle || platform == PlatformDeepL
}

// Site defaults in USD, not provider invoices. No free tiers or monthly fees.
func translationPricePerMillion(platform string) float64 {
	switch platform {
	case PlatformGoogle:
		return 20
	case PlatformDeepL:
		return 25
	default:
		return 0
	}
}

const translationMaxChars = 5000

var (
	translationModel    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
	translationLanguage = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z]{2,4}){0,2}$`)
)

func translationCredentials(platform, kind string, raw map[string]any) (map[string]any, error) {
	targets, _ := raw["translation_targets"].(map[string]any)
	if !IsTranslationPlatform(platform) || kind != AccountTypeAPIKey || len(targets) == 0 || len(targets) > 100 {
		return nil, infraerrors.BadRequest("INVALID_TRANSLATION_ACCOUNT", "Translation accounts require 1-100 model targets and type apikey")
	}
	normalized, mapping := make(map[string]any, len(targets)), make(map[string]any, len(targets))
	for model, value := range targets {
		lang, _ := value.(string)
		if !translationModel.MatchString(model) || !translationLanguage.MatchString(lang) {
			return nil, infraerrors.BadRequest("INVALID_TRANSLATION_TARGET", "Invalid translation model or language code")
		}
		if platform == PlatformDeepL {
			lang = strings.ToUpper(lang)
		}
		normalized[model], mapping[model] = lang, model
	}
	// Model discovery and scheduling consume the public names, never language codes.
	credentials := map[string]any{"translation_targets": normalized, "model_mapping": mapping}
	limit := translationMaxChars
	if value, ok := raw["translation_max_chars"]; ok {
		var n float64
		switch v := value.(type) {
		case float64:
			n = v
		case int:
			n = float64(v)
		case int64:
			n = float64(v)
		case json.Number:
			n, _ = v.Float64()
		}
		if n < 1 || n > translationMaxChars || n != float64(int(n)) {
			return nil, infraerrors.BadRequest("INVALID_TRANSLATION_MAX_CHARS", "translation_max_chars must be an integer from 1 to 5000")
		}
		limit = int(n)
	}
	credentials["translation_max_chars"] = limit
	if platform == PlatformDeepL {
		plan, _ := raw["deepl_plan"].(string)
		key, _ := raw["api_key"].(string)
		key = strings.TrimSpace(key)
		if (plan != "free" && plan != "pro") || key == "" || strings.ContainsAny(key, "\r\n") {
			return nil, infraerrors.BadRequest("INVALID_DEEPL_ACCOUNT", "DeepL requires a Free or Pro plan and API key")
		}
		credentials["api_key"], credentials["deepl_plan"] = key, plan
	}
	return credentials, nil
}

func (a *Account) TranslationModels() []string {
	targets, _ := a.Credentials["translation_targets"].(map[string]any)
	return slices.Sorted(maps.Keys(targets))
}

func translationText(messages gjson.Result) (string, error) {
	if !messages.IsArray() {
		return "", errors.New("Translation requires a messages array")
	}
	var content gjson.Result
	index := -1
	messages.ForEach(func(key, msg gjson.Result) bool {
		if msg.Get("role").String() == "user" {
			index = int(key.Int())
			content = msg.Get("content")
		}
		return true
	})
	if index < 0 {
		return "", errors.New("Translation requires a message with role 'user'; system and assistant messages are not translated")
	}
	if content.Type == gjson.String {
		return content.String(), nil
	}
	if !content.IsArray() {
		return "", fmt.Errorf("messages[%d].content must be a string or an array of text parts", index)
	}
	var text strings.Builder
	var err error
	content.ForEach(func(key, part gjson.Result) bool {
		if part.Type == gjson.String {
			text.WriteString(part.String())
			return true
		}
		kind, value := part.Get("type").String(), part.Get("text")
		if (kind != "text" && kind != "input_text") || value.Type != gjson.String {
			err = fmt.Errorf("messages[%d].content[%d] must be a text or input_text part with a string text field; translation does not support media", index, key.Int())
			return false
		}
		text.WriteString(value.String())
		return true
	})
	if err != nil {
		return "", err
	}
	return text.String(), nil
}

func translationRequest(ctx context.Context, platform string, creds map[string]any, model, text string) (*http.Request, error) {
	lang, ok := creds["translation_targets"].(map[string]any)[model].(string)
	if !ok {
		return nil, errors.New("Unknown translation model")
	}
	if platform == PlatformGoogle {
		query := url.Values{"client": {"gtx"}, "sl": {"auto"}, "tl": {lang}, "dt": {"t"}}
		form := url.Values{"q": {text}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://translate.googleapis.com/translate_a/single?"+query.Encode(), strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req, nil
	}
	endpoint := "https://api-free.deepl.com/v2/translate"
	if creds["deepl_plan"] == "pro" {
		endpoint = "https://api.deepl.com/v2/translate"
	}
	payload, err := json.Marshal(map[string]any{"text": []string{text}, "target_lang": lang})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "DeepL-Auth-Key "+creds["api_key"].(string))
	return req, nil
}

func translationResponse(platform string, raw []byte) string {
	if !gjson.ValidBytes(raw) {
		return ""
	}
	if platform == PlatformDeepL {
		value := gjson.GetBytes(raw, "translations.0.text")
		if value.Type == gjson.String {
			return value.String()
		}
		return ""
	}
	segments := gjson.GetBytes(raw, "0")
	if !segments.IsArray() {
		return ""
	}
	var result strings.Builder
	for _, segment := range segments.Array() {
		value := segment.Get("0")
		if !segment.IsArray() || value.Type != gjson.String {
			return ""
		}
		result.WriteString(value.String())
	}
	return result.String()
}

type translationResult struct {
	output string
	units  int // Source Unicode code points, including separators between chunks.
}

// Prefer a sentence or word boundary in the latter half of a full chunk.
// Offsets are byte indices into the original string; the limit counts runes.
func translationChunkEnd(text string, limit int) int {
	sentence, word, count := 0, 0, 0
	for i, r := range text {
		if count == limit {
			if unicode.IsSpace(r) {
				return i
			}
			if sentence > 0 {
				return sentence
			}
			if word > 0 {
				return word
			}
			return i
		}
		count++
		if count*2 <= limit {
			continue
		}
		switch {
		case strings.ContainsRune("。！？.!?\n", r):
			sentence = i + utf8.RuneLen(r)
		case unicode.IsSpace(r):
			word = i
		}
	}
	return len(text)
}

// Bound fan-out before making any billable requests. Preserve separators locally:
// providers may trim whitespace or reject whitespace-only chunks.
func translationChunks(text string, limit int) ([]string, error) {
	const maxRequests = 128
	var chunks []string
	for requests := 0; len(text) > 0; requests++ {
		if rest := strings.TrimLeftFunc(text, unicode.IsSpace); len(rest) < len(text) {
			chunks = append(chunks, text[:len(text)-len(rest)])
			text = rest
			if text == "" {
				break
			}
		}
		if requests >= maxRequests {
			return nil, fmt.Errorf("Translation requires more than %d upstream requests; split the message or increase the chunk size", maxRequests)
		}
		end := translationChunkEnd(text, limit)
		chunk := strings.TrimRightFunc(text[:end], unicode.IsSpace)
		chunks = append(chunks, chunk)
		text = text[len(chunk):]
	}
	return chunks, nil
}

func translate(ctx context.Context, upstream HTTPUpstream, account *Account, model, text string) (translationResult, int, error) {
	creds, err := translationCredentials(account.Platform, account.Type, account.Credentials)
	if err != nil {
		return translationResult{}, 400, err
	}
	limit := creds["translation_max_chars"].(int)
	if strings.TrimSpace(text) == "" {
		return translationResult{}, 400, errors.New("Translation requires non-blank text in the last user message")
	}
	units := utf8.RuneCountInString(text)
	chunks := []string{text}
	if units > limit {
		chunks, err = translationChunks(text, limit)
		if err != nil {
			return translationResult{}, 400, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var output strings.Builder
	for _, chunk := range chunks {
		if strings.TrimSpace(chunk) == "" {
			output.WriteString(chunk)
			continue
		}
		if ctx.Err() != nil {
			return translationResult{}, 502, errors.New("Translation request canceled or timed out")
		}
		translated, status, err := translateChunk(ctx, upstream, account, creds, model, chunk)
		if err != nil {
			return translationResult{}, status, err
		}
		output.WriteString(translated)
	}
	return translationResult{output: output.String(), units: units}, 200, nil
}

// Build an isolated request and release the response before the next chunk.
func translateChunk(ctx context.Context, upstream HTTPUpstream, account *Account, creds map[string]any, model, text string) (string, int, error) {
	req, err := translationRequest(ctx, account.Platform, creds, model, text)
	if err != nil {
		return "", 400, err
	}
	var proxy string
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	resp, err := upstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return "", 502, errors.New("Translation service unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 || resp.StatusCode == 456 {
		return "", 429, errors.New("Translation provider rate or quota limit reached")
	}
	if resp.StatusCode != 200 {
		return "", 502, fmt.Errorf("Translation provider returned HTTP %d", resp.StatusCode)
	}
	const maxResponse = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err == nil && len(raw) <= maxResponse {
		if output := translationResponse(account.Platform, raw); output != "" {
			return output, 200, nil
		}
	}
	return "", 502, errors.New("Invalid translation response")
}

func (s *OpenAIGatewayService) forwardTranslationChat(ctx context.Context, c *gin.Context, account *Account, body []byte) (*OpenAIForwardResult, error) {
	start := time.Now()
	input := gjson.ParseBytes(body)
	model := input.Get("model").String()
	text, err := translationText(input.Get("messages"))
	if err != nil {
		writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}
	stream := input.Get("stream").Bool()
	endpoint := "/translate_a/single"
	if account.Platform == PlatformDeepL {
		endpoint = "/v2/translate"
	}
	SetActualOpenAIUpstreamEndpoint(c, endpoint)
	result, status, err := translate(ctx, s.httpUpstream, account, model, text)
	if err != nil {
		typ := "upstream_error"
		if status == 400 {
			typ = "invalid_request_error"
		} else if status == 429 {
			typ = "rate_limit_error"
		}
		writeChatCompletionsError(c, status, typ, err.Error())
		return nil, err
	}
	// One input unit is one source Unicode code point. Output is never metered.
	units := result.units
	id := "chatcmpl-" + uuid.NewString()
	ms := int(time.Since(start).Milliseconds())
	usage := gin.H{"prompt_tokens": units, "completion_tokens": 0, "total_tokens": units}
	message := gin.H{"role": "assistant", "content": result.output}
	response := gin.H{"id": id, "created": start.Unix(), "model": model}
	MarkResponseCommitted(c)
	if !stream {
		response["object"] = "chat.completion"
		response["choices"] = []gin.H{{"index": 0, "message": message, "finish_reason": "stop"}}
		response["usage"] = usage
		c.JSON(http.StatusOK, response)
	} else {
		// Both providers translate a complete string. Emit a single content delta.
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		response["object"] = "chat.completion.chunk"
		send := func(choices []gin.H) {
			response["choices"] = choices
			data, _ := json.Marshal(response)
			_, _ = fmt.Fprintf(c.Writer, "data: %s\n\n", data)
		}
		withUsage := input.Get("stream_options.include_usage").Bool()
		if withUsage {
			response["usage"] = nil
		}
		send([]gin.H{{"index": 0, "delta": message, "finish_reason": nil}})
		send([]gin.H{{"index": 0, "delta": gin.H{}, "finish_reason": "stop"}})
		if withUsage {
			response["usage"] = usage
			send([]gin.H{})
		}
		_, _ = io.WriteString(c.Writer, "data: [DONE]\n\n")
		c.Writer.Flush()
	}
	return &OpenAIForwardResult{
		RequestID: id, ResponseID: id, Model: model, BillingModel: model,
		Stream: stream, UpstreamEndpoint: endpoint, Usage: OpenAIUsage{InputTokens: units},
		Duration: time.Since(start), FirstTokenMs: &ms,
	}, nil
}

func (s *AccountTestService) testTranslation(c *gin.Context, account *Account, model, prompt, mode string) error {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	if mode != AccountTestModeDefault && mode != AccountTestModeGrokText {
		return s.sendErrorAndEnd(c, "Only text translation is supported")
	}
	if model == "" {
		models := account.TranslationModels()
		if len(models) > 0 {
			model = models[0]
		}
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = "Hello, world!"
	}
	s.sendEvent(c, TestEvent{Type: "test_start", Model: model})
	result, _, err := translate(c.Request.Context(), s.httpUpstream, account, model, prompt)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	s.sendEvent(c, TestEvent{Type: "content", Text: result.output})
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}
