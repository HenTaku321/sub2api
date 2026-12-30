package service

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

const (
	// Includes the wait for an account slot; generation itself has a shorter deadline.
	modelEffectTimeout = 3 * time.Minute
	maxEffectTextBytes = 64 << 10
)

type ModelEffectResult struct {
	ProbeID string `json:"probe_id"`
	Model   string `json:"model"`
	Source  string `json:"source"`
}

type effectResultData struct {
	ProbeID string `json:"probe_id"`
	Elapsed int64  `json:"elapsed_ms"`
}

func validEffectPrompt(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= 4000
}

// Keep incomplete output in history for source inspection, but don't count it as a successful page.
var effectDocument = regexp.MustCompile(`(?is)<html[\s>].*?<body(?:\s[^>]*)?>\s*[^\s].*?</body\s*>.*?</html\s*>`)

func (r *DubiasRun) finishEffect(err error) {
	r.Status = "failed"
	if err != nil {
		if r.Error == "" {
			r.Error = (&TestDiagnostic{}).clean(err.Error())
		}
	} else if r.Effect == nil || !effectDocument.MatchString(r.Effect.Source) {
		r.Error = "No complete HTML document with a non-empty body"
	} else {
		r.Status = "success"
	}
}

var nonTextEffectModel = regexp.MustCompile(`(?i)(^|[-_/.:])(image|imagen|dall-e|sora|veo|video|audio|tts|whisper|transcribe|realtime|embedding|embeddings|moderation)([-_/.:0-9]|$)`)

func isEffectTextModel(model string) bool {
	model = strings.TrimSpace(model)
	return model != "" && !strings.Contains(model, "*") && !nonTextEffectModel.MatchString(model)
}

// A per-run marker catches stale replies. It is not an identity check or a secret.
func newEffectPrompt() (string, string) {
	var id [16]byte
	for i := range id {
		id[i] = 'a' + byte(rand.IntN(26))
	}
	const prompt = `Build an original "Flying Burger" animation. Return only a complete single HTML document, from <!doctype html> through </html>.
Use only HTML and inline CSS in a <style> block. No JavaScript, SVG, canvas, images, emoji, links, forms, external fonts or other resources.
Draw a detailed layered hamburger with sesame buns, lettuce, melting cheese and a patty using divs, spans and CSS. Give the sky depth with moving clouds and a playful trail.
The whole burger must be a single visible <div id="burger" data-probe-id="%s"> with a nonzero width and height. Animate that element itself using CSS keyframes. Start immediately in view, fly horizontally across the sky while bobbing and tilting, and loop seamlessly. Keep the burger visible in the first few seconds.
Give html and body full viewport height with zero margin and no scrollbars. Make the composition work on both narrow and wide screens. Do not show the marker as text.`
	return string(id[:]), fmt.Sprintf(prompt, id[:])
}

// Share only transport, rate limits and protocol parsing with the other text
// probes. Do not acquire a reference bank, sample history or a retry handle.
func (s *AccountTestService) testModelEffect(c *gin.Context, account, credentials *Account, target textProbeTarget, custom *string) error {
	target.effect = true
	id, prompt := newEffectPrompt()
	if custom != nil && strings.TrimSpace(*custom) != "" {
		prompt = fmt.Sprintf("Return only one complete HTML document with a nonempty body. Use HTML layout elements and inline CSS only. No scripts, SVG, canvas, images, links, forms or external resources. Add data-probe-id=%q to the main element without showing it as text.\nTask: %s", id, *custom)
	}
	s.sendEvent(c, TestEvent{Type: "test_start", Model: target.model})
	if target.codex {
		target.codexInput = s.dubiasTemplateCache().current().generate(target.model)
		s.sendEvent(c, TestEvent{Type: "effect_context", Data: target.codexInput.info})
	}
	history, err := s.textProbeWarmup(c, account, credentials, target)
	if err == nil {
		job := textProbeJob{messages: append(history, openAITestMessage{Role: "user", Content: prompt})}
		err = s.runTextProbeBatch(c, account, credentials, target, []textProbeJob{job}, func(reply textProbeReply) error {
			if reply.err != nil {
				return reply.err
			}
			switch reply.sample.stopReason {
			case "", "end_turn", "stop_sequence", "STOP":
			default:
				return errors.New("upstream stopped before completing the HTML document")
			}
			if len(reply.text) > maxEffectTextBytes {
				return errors.New("generated source exceeds the 64 KiB limit")
			}
			if strings.ContainsRune(reply.text, 0) || !utf8.ValidString(reply.text) {
				return errors.New("invalid generated text")
			}
			if strings.TrimSpace(reply.text) == "" {
				return errors.New("upstream returned no text")
			}
			// This is untrusted source, never a page served as text/html. The UI
			// verifies the document and the marker and measures the rendered scene.
			s.sendEvent(c, TestEvent{Type: "effect_result", Text: reply.text, Model: target.model, Data: effectResultData{ProbeID: id, Elapsed: reply.sample.Elapsed}})
			return nil
		})
	}
	if err != nil {
		var diag *TestDiagnostic
		if errors.As(err, &diag) {
			return s.sendDiagnostic(c, diag, "")
		}
		return s.sendErrorAndEnd(c, err.Error())
	}
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}
