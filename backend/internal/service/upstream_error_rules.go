package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/tidwall/gjson"
)

const SettingKeyUpstreamErrorRules = "upstream_error_rules"

// UpstreamErrorRule applies to OpenAI HTTP errors (400 when status_codes is omitted). Array order is
// priority order. A nil switch limit defaults to one, zero uses the gateway cap.
type UpstreamErrorRule struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	Scope       string   `json:"scope"`
	ScopeIDs    []int64  `json:"scope_ids"`
	StatusCodes []int    `json:"status_codes,omitempty"`
	ErrorCode   string   `json:"error_code"`
	Keywords    []string `json:"keywords"`
	Pattern     string   `json:"pattern"`
	Action      string   `json:"action"`
	MaxSwitches *int     `json:"max_switches"`
}

type compiledUpstreamErrorRule struct {
	UpstreamErrorRule
	keywords []string
	pattern  *regexp.Regexp
}

type upstreamErrorRuleSet struct {
	rules   []compiledUpstreamErrorRule
	builtIn map[string]BuiltInUpstreamRuleOverride
}

func (set *upstreamErrorRuleSet) snapshot() []UpstreamErrorRule {
	out := make([]UpstreamErrorRule, len(set.rules))
	for i, r := range set.rules {
		out[i] = r.UpstreamErrorRule
		out[i].StatusCodes = slices.Clone(r.StatusCodes)
		out[i].Keywords = slices.Clone(r.Keywords)
		out[i].ScopeIDs = slices.Clone(r.ScopeIDs)
		limit := *r.MaxSwitches
		out[i].MaxSwitches = &limit
	}
	return out
}

func defaultUpstreamErrorRules() []UpstreamErrorRule {
	return []UpstreamErrorRule{{
		ID:       "conversation-turn-limit",
		Name:     "会话轮数达到上限",
		Enabled:  true,
		Scope:    "global",
		Keywords: []string{"model turns", "当前会话模型已回复"},
		Action:   "switch",
	}}
}

func compileUpstreamErrorRules(input []UpstreamErrorRule) (*upstreamErrorRuleSet, error) {
	if input == nil || len(input) > 100 {
		return nil, infraerrors.BadRequest("INVALID_UPSTREAM_ERROR_RULES", "Expected an array of up to 100 rules")
	}
	set := &upstreamErrorRuleSet{}
	ids := make(map[string]bool, len(input))
	for i, r := range input {
		invalid := func(msg string) error {
			return infraerrors.BadRequest("INVALID_UPSTREAM_ERROR_RULE", fmt.Sprintf("Rule %d: %s", i+1, msg))
		}
		r.ID = strings.TrimSpace(r.ID)
		r.Name = strings.TrimSpace(r.Name)
		r.ErrorCode = strings.TrimSpace(r.ErrorCode)
		if r.ID == "" || len(r.ID) > 80 || ids[r.ID] {
			return nil, invalid("missing or duplicate ID")
		}
		ids[r.ID] = true
		if r.Name == "" || len(r.Name) > 256 || len(r.ErrorCode) > 256 || len(r.Pattern) > 512 || len(r.Keywords) > 32 {
			return nil, invalid("invalid name or oversized condition")
		}
		if r.Action != "switch" && r.Action != "return" {
			return nil, invalid("invalid action")
		}
		if r.StatusCodes != nil {
			if len(r.StatusCodes) == 0 || len(r.StatusCodes) > 200 {
				return nil, invalid("select 1–200 HTTP status codes")
			}
			r.StatusCodes = slices.Clone(r.StatusCodes)
			slices.Sort(r.StatusCodes)
			r.StatusCodes = slices.Compact(r.StatusCodes)
			if r.StatusCodes[0] < 400 || r.StatusCodes[len(r.StatusCodes)-1] > 599 {
				return nil, invalid("status_codes must be 400–599")
			}
		}
		limit := 1
		if r.MaxSwitches != nil {
			limit = *r.MaxSwitches
		}
		if limit < 0 || limit > 100 {
			return nil, invalid("max_switches must be 0–100")
		}
		r.MaxSwitches = &limit
		switch r.Scope {
		case "global":
			r.ScopeIDs = []int64{}
		case "account", "group":
			if len(r.ScopeIDs) == 0 || len(r.ScopeIDs) > 1000 {
				return nil, invalid("select 1–1000 targets")
			}
			r.ScopeIDs = slices.Clone(r.ScopeIDs)
			slices.Sort(r.ScopeIDs)
			r.ScopeIDs = slices.Compact(r.ScopeIDs)
			if r.ScopeIDs[0] <= 0 {
				return nil, invalid("invalid target ID")
			}
		default:
			return nil, invalid("invalid scope")
		}
		compiled := compiledUpstreamErrorRule{}
		keys := make([]string, 0, len(r.Keywords))
		for _, k := range r.Keywords {
			k = strings.TrimSpace(k)
			if k == "" || len(k) > 256 {
				return nil, invalid("invalid keyword")
			}
			keys = append(keys, k)
			compiled.keywords = append(compiled.keywords, strings.ToLower(k))
		}
		r.Keywords = keys
		if r.Pattern != "" {
			re, err := regexp.Compile(r.Pattern)
			if err != nil {
				return nil, invalid(err.Error())
			}
			compiled.pattern = re
		}
		compiled.UpstreamErrorRule = r
		set.rules = append(set.rules, compiled)
	}
	return set, nil
}

// Never stringify an object or array: upstreams may include the original input.
func upstreamErrorFields(body []byte) (code string, messages []string) {
	if !gjson.ValidBytes(body) {
		msg := strings.TrimSpace(string(body))
		if strings.HasPrefix(msg, "{") || strings.HasPrefix(msg, "[") {
			return "", nil
		}
		return "", []string{msg}
	}
	root := gjson.ParseBytes(body)
	if root.Type == gjson.String {
		return "", []string{root.Str}
	}
	for _, p := range []string{"error.code", "response.error.code", "code"} {
		if v := root.Get(p); v.Type == gjson.String || v.Type == gjson.Number {
			code = strings.TrimSpace(v.String())
			if code != "" {
				break
			}
		}
	}
	for _, p := range []string{"error.message", "response.error.message", "message", "error.detail", "response.error.detail", "detail", "error"} {
		if v := root.Get(p); v.Type == gjson.String && strings.TrimSpace(v.Str) != "" {
			messages = append(messages, strings.TrimSpace(v.Str))
		}
	}
	return code, messages
}

type UpstreamErrorRuleMatch struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Action      string `json:"action"`
	MaxSwitches int    `json:"max_switches"`
	Source      string `json:"source,omitempty"`
}

func (set *upstreamErrorRuleSet) match(groupID, accountID int64, status int, body []byte) (*UpstreamErrorRuleMatch, string) {
	if set == nil || len(set.rules) == 0 {
		return nil, ""
	}
	code, messages := upstreamErrorFields(body)
	for _, msg := range messages {
		if isOpenAIContextWindowError(msg, nil) {
			return nil, ""
		}
	}
	if isOpenAIContextWindowError(code, body) {
		return nil, ""
	}
	var lowered []string
	for _, r := range set.rules {
		if !r.Enabled || (r.StatusCodes == nil && status != http.StatusBadRequest) ||
			(r.StatusCodes != nil && !slices.Contains(r.StatusCodes, status)) || (r.ErrorCode != "" && !strings.EqualFold(r.ErrorCode, code)) {
			continue
		}
		if r.Scope != "global" {
			id := accountID
			if r.Scope == "group" {
				id = groupID
			}
			if _, ok := slices.BinarySearch(r.ScopeIDs, id); !ok {
				continue
			}
		}
		if len(r.keywords) > 0 {
			if lowered == nil {
				lowered = make([]string, len(messages))
				for i, m := range messages {
					lowered[i] = strings.ToLower(m)
				}
			}
			if !slices.ContainsFunc(lowered, func(m string) bool {
				return slices.ContainsFunc(r.keywords, func(k string) bool { return strings.Contains(m, k) })
			}) {
				continue
			}
		}
		if r.pattern != nil && !slices.ContainsFunc(messages, r.pattern.MatchString) {
			continue
		}
		var message string
		if len(messages) > 0 {
			message = messages[0]
		}
		return &UpstreamErrorRuleMatch{ID: r.ID, Name: r.Name, Action: r.Action, MaxSwitches: *r.MaxSwitches, Source: "custom"}, message
	}
	return nil, ""
}

// PreviewUpstreamErrorRules evaluates the draft in the same order as live HTTP
// handling. It has no account selection, persistence or upstream side effects.
func PreviewUpstreamErrorRules(input []UpstreamErrorRule, groupID, accountID int64, status int, body []byte) (*UpstreamErrorRuleMatch, error) {
	set, err := compileUpstreamErrorRules(input)
	if err != nil {
		return nil, err
	}
	if status < 400 || status > 599 {
		return nil, nil
	}
	if protectedOpenAIHTTPRule(nil, status, body) {
		return nil, nil
	}
	match, _ := set.match(groupID, accountID, status, body)
	return match, nil
}

type upstreamErrorRuleCache struct {
	mu      sync.Mutex
	current atomic.Pointer[upstreamErrorRuleSet]
	publish func(context.Context) error
	stop    func()
}

// Refreshes and saves share a lock so an older read cannot overwrite a save.
func (s *SettingService) loadUpstreamErrorRules(ctx context.Context) (*upstreamErrorRuleSet, error) {
	cache := &s.upstreamRules
	cache.mu.Lock()
	defer cache.mu.Unlock()
	set, err := s.readUpstreamErrorRules(ctx)
	if err == nil {
		cache.current.Store(set)
	}
	return set, err
}

func (s *SettingService) readUpstreamErrorRules(ctx context.Context) (*upstreamErrorRuleSet, error) {
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyUpstreamErrorRules)
	var input upstreamRuleSettings
	switch {
	case errors.Is(err, ErrSettingNotFound):
		input.Rules = defaultUpstreamErrorRules()
	case err != nil:
		return nil, upstreamRuleReadError{err}
	case strings.HasPrefix(strings.TrimSpace(raw), "{"):
		if err := json.Unmarshal([]byte(raw), &input); err != nil {
			return nil, err
		}
	default:
		if err := json.Unmarshal([]byte(raw), &input.Rules); err != nil {
			return nil, err
		}
	}
	return compileUpstreamRuleSettings(input.Rules, input.BuiltIn)
}

// A failed read must not be mistaken for corrupted data that an admin is
// replacing. Saving against a stale cache could undo another node's override.
type upstreamRuleReadError struct{ error }

func (err upstreamRuleReadError) Unwrap() error { return err.error }

func (s *SettingService) GetUpstreamErrorRules(ctx context.Context) ([]UpstreamErrorRule, error) {
	result, err := s.GetUpstreamRuleConfiguration(ctx)
	return result.Rules, err
}

func (s *SettingService) SetUpstreamErrorRules(ctx context.Context, input []UpstreamErrorRule) ([]UpstreamErrorRule, error) {
	result, err := s.SetUpstreamRuleConfiguration(ctx, input, nil)
	return result.Rules, err
}

func (s *SettingService) GetUpstreamRuleConfiguration(ctx context.Context) (UpstreamRuleConfiguration, error) {
	set, err := s.loadUpstreamErrorRules(ctx)
	if err != nil {
		return UpstreamRuleConfiguration{}, err
	}
	return set.configuration(), nil
}

func (s *SettingService) SetUpstreamRuleConfiguration(ctx context.Context, input []UpstreamErrorRule, overrides *[]BuiltInUpstreamRuleOverride) (UpstreamRuleConfiguration, error) {
	set, err := compileUpstreamErrorRules(input)
	if err != nil {
		return UpstreamRuleConfiguration{}, err
	}
	cache := &s.upstreamRules
	cache.mu.Lock()
	err = func() error {
		var saved []BuiltInUpstreamRuleOverride
		if overrides != nil {
			var err error
			set.builtIn, saved, err = compileBuiltInUpstreamOverrides(*overrides)
			if err != nil {
				return err
			}
		} else {
			// Legacy requests omit the built-ins. Prefer the persisted snapshot
			// even if invalidation from another instance is still in flight.
			prev, err := s.readUpstreamErrorRules(ctx)
			if err != nil {
				var readErr upstreamRuleReadError
				if errors.As(err, &readErr) {
					return readErr.error
				}
				prev = cache.current.Load()
				if prev == nil {
					return err
				}
			}
			set.builtIn = prev.builtIn
			for _, rule := range builtInUpstreamRules {
				if override, ok := set.builtIn[rule.ID]; ok {
					saved = append(saved, override)
				}
			}
		}
		rules := set.snapshot()
		var value any = rules
		if len(saved) > 0 {
			value = upstreamRuleSettings{Rules: rules, BuiltIn: saved}
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if err = s.settingRepo.Set(ctx, SettingKeyUpstreamErrorRules, string(raw)); err == nil {
			cache.current.Store(set)
		}
		return err
	}()
	cache.mu.Unlock()
	if err != nil {
		return UpstreamRuleConfiguration{}, err
	}
	if cache.publish != nil {
		notify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := cache.publish(notify); err != nil {
			slog.Warn("upstream_error_rules.publish_failed", "error", err)
		}
	}
	return set.configuration(), nil
}

func (s *SettingService) refreshUpstreamErrorRules(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := s.loadUpstreamErrorRules(ctx); err != nil {
		slog.Warn("upstream_error_rules.refresh_failed", "error", err)
	}
}
