package service

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// Includes the wait for an account slot; generation itself has a shorter deadline.
	modelEffectTimeout = 3 * time.Minute
	maxEffectTextBytes = 64 << 10
)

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
func (s *AccountTestService) testModelEffect(c *gin.Context, account, credentials *Account, target textProbeTarget) error {
	target.effect = true
	id, prompt := newEffectPrompt()
	s.sendEvent(c, TestEvent{Type: "test_start", Model: target.model})
	job := textProbeJob{messages: []openAITestMessage{{Role: "user", Content: prompt}}}
	err := s.runTextProbeBatch(c, account, credentials, target, []textProbeJob{job}, func(reply textProbeReply) error {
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
		if strings.TrimSpace(reply.text) == "" {
			return errors.New("upstream returned no text")
		}
		// This is untrusted source, never a page served as text/html. The UI
		// verifies the document and the marker and measures the rendered scene.
		s.sendEvent(c, TestEvent{Type: "effect_result", Text: reply.text, Model: target.model, Data: gin.H{
			"probe_id": id, "elapsed_ms": reply.sample.Elapsed,
		}})
		return nil
	})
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
