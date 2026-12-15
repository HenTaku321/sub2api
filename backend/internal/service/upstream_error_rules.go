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

// UpstreamErrorRule applies only to OpenAI HTTP 400 responses. Array order is
// priority order. A nil switch limit defaults to one, zero uses the gateway cap.
type UpstreamErrorRule struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	Scope       string   `json:"scope"`
	ScopeIDs    []int64  `json:"scope_ids"`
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
	rules []compiledUpstreamErrorRule
}

func (set *upstreamErrorRuleSet) snapshot() []UpstreamErrorRule {
	out := make([]UpstreamErrorRule, len(set.rules))
	for i, r := range set.rules {
		out[i] = r.UpstreamErrorRule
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
}

func (set *upstreamErrorRuleSet) match(groupID, accountID int64, body []byte) (*UpstreamErrorRuleMatch, string) {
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
		if !r.Enabled || (r.ErrorCode != "" && !strings.EqualFold(r.ErrorCode, code)) {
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
		return &UpstreamErrorRuleMatch{ID: r.ID, Name: r.Name, Action: r.Action, MaxSwitches: *r.MaxSwitches}, message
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
	if status != http.StatusBadRequest {
		return nil, nil
	}
	if hit, _, _ := detectOpenAICyberPolicy(body); hit {
		return nil, nil
	}
	match, _ := set.match(groupID, accountID, body)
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
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyUpstreamErrorRules)
	var input []UpstreamErrorRule
	switch {
	case errors.Is(err, ErrSettingNotFound):
		input = defaultUpstreamErrorRules()
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal([]byte(raw), &input); err != nil {
			return nil, err
		}
	}
	set, err := compileUpstreamErrorRules(input)
	if err != nil {
		return nil, err
	}
	cache.current.Store(set)
	return set, nil
}

func (s *SettingService) GetUpstreamErrorRules(ctx context.Context) ([]UpstreamErrorRule, error) {
	set, err := s.loadUpstreamErrorRules(ctx)
	if err != nil {
		return nil, err
	}
	return set.snapshot(), nil
}

func (s *SettingService) SetUpstreamErrorRules(ctx context.Context, input []UpstreamErrorRule) ([]UpstreamErrorRule, error) {
	set, err := compileUpstreamErrorRules(input)
	if err != nil {
		return nil, err
	}
	rules := set.snapshot()
	raw, err := json.Marshal(rules)
	if err != nil {
		return nil, err
	}
	cache := &s.upstreamRules
	cache.mu.Lock()
	err = s.settingRepo.Set(ctx, SettingKeyUpstreamErrorRules, string(raw))
	if err == nil {
		cache.current.Store(set)
	}
	cache.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if cache.publish != nil {
		notify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := cache.publish(notify); err != nil {
			slog.Warn("upstream_error_rules.publish_failed", "error", err)
		}
	}
	return rules, nil
}

func (s *SettingService) refreshUpstreamErrorRules(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := s.loadUpstreamErrorRules(ctx); err != nil {
		slog.Warn("upstream_error_rules.refresh_failed", "error", err)
	}
}
