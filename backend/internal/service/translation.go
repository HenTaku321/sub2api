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

func translationText(messages gjson.Result) string {
	if !messages.IsArray() {
		return ""
	}
	var content gjson.Result
	messages.ForEach(func(_, msg gjson.Result) bool {
		if msg.Get("role").String() == "user" {
			content = msg.Get("content")
		}
		return true
	})
	if content.Type == gjson.String {
		return content.String()
	}
	if !content.IsArray() {
		return ""
	}
	var text strings.Builder
	for _, part := range content.Array() {
		value := part.Get("text")
		if part.Get("type").String() != "text" || value.Type != gjson.String {
			return ""
		}
		text.WriteString(value.String())
	}
	return text.String()
}

func translationRequest(ctx context.Context, account *Account, model, text string) (*http.Request, error) {
	creds, err := translationCredentials(account.Platform, account.Type, account.Credentials)
	if err != nil {
		return nil, err
	}
	lang, ok := creds["translation_targets"].(map[string]any)[model].(string)
	if !ok {
		return nil, errors.New("Unknown translation model")
	}
	if account.Platform == PlatformGoogle {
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

// Build an isolated request: no client headers, tools, system prompt or history.
func translate(ctx context.Context, upstream HTTPUpstream, account *Account, model, text string) (string, int, error) {
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > 5000 {
		return "", 400, errors.New("Expected a text-only last user message of 1-5000 characters")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := translationRequest(ctx, account, model, text)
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
	text := translationText(input.Get("messages"))
	stream := input.Get("stream").Bool()
	endpoint := "/translate_a/single"
	if account.Platform == PlatformDeepL {
		endpoint = "/v2/translate"
	}
	SetActualOpenAIUpstreamEndpoint(c, endpoint)
	output, status, err := translate(ctx, s.httpUpstream, account, model, text)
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
	units := utf8.RuneCountInString(text)
	id := "chatcmpl-" + uuid.NewString()
	ms := int(time.Since(start).Milliseconds())
	usage := gin.H{"prompt_tokens": units, "completion_tokens": 0, "total_tokens": units}
	message := gin.H{"role": "assistant", "content": output}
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
	output, _, err := translate(c.Request.Context(), s.httpUpstream, account, model, prompt)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	s.sendEvent(c, TestEvent{Type: "content", Text: output})
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}
