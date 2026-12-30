package service

import (
	"net/http"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	builtInModelUnavailable = "model_unavailable"
	builtInCredential       = "credential_unavailable"
	builtInCapacity         = "capacity_or_rate_limit"
	builtInCompatibility    = "account_compatibility"
	builtInClientError      = "other_4xx"
	builtInServerError      = "upstream_5xx"
	builtInAccountPolicy    = "account_error_policy"
)

type BuiltInUpstreamRuleOverride struct {
	ID          string `json:"id"`
	Enabled     *bool  `json:"enabled"`
	MaxSwitches int    `json:"max_switches"`
}

type BuiltInUpstreamRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	MaxSwitches int    `json:"max_switches"`
}

var builtInUpstreamRules = []BuiltInUpstreamRule{
	{builtInModelUnavailable, "Model unavailable", true, 0},
	{builtInCredential, "Credential or account unavailable", true, 0},
	{builtInCapacity, "Rate limit or upstream capacity", true, 0},
	{builtInCompatibility, "Account capability mismatch", true, 0},
	{builtInClientError, "Other eligible HTTP 4xx", true, 0},
	{builtInServerError, "Eligible upstream HTTP 5xx", true, 0},
	{builtInAccountPolicy, "Account error handling", true, 0},
}

type upstreamRuleSettings struct {
	Rules   []UpstreamErrorRule           `json:"rules"`
	BuiltIn []BuiltInUpstreamRuleOverride `json:"built_in_rules"`
}

type UpstreamRuleConfiguration struct {
	Rules   []UpstreamErrorRule   `json:"rules"`
	BuiltIn []BuiltInUpstreamRule `json:"built_in_rules"`
}

func compileBuiltInUpstreamOverrides(input []BuiltInUpstreamRuleOverride) (map[string]BuiltInUpstreamRuleOverride, []BuiltInUpstreamRuleOverride, error) {
	settings := make(map[string]BuiltInUpstreamRuleOverride, len(builtInUpstreamRules))
	saved := make([]BuiltInUpstreamRuleOverride, 0, len(builtInUpstreamRules))
	seen := make(map[string]bool, len(builtInUpstreamRules))
	for _, item := range input {
		if builtInUpstreamRule(nil, item.ID).ID == "" || seen[item.ID] || item.Enabled == nil || item.MaxSwitches < 0 || item.MaxSwitches > 100 {
			return nil, nil, infraerrors.BadRequest("INVALID_BUILT_IN_UPSTREAM_RULE", "Unknown or duplicate ID, missing enabled, or invalid max_switches")
		}
		seen[item.ID] = true
		if *item.Enabled && item.MaxSwitches == 0 {
			continue
		}
		enabled := *item.Enabled
		item.Enabled = &enabled
		settings[item.ID] = item
		saved = append(saved, item)
	}
	return settings, saved, nil
}

func compileUpstreamRuleSettings(rules []UpstreamErrorRule, builtIn []BuiltInUpstreamRuleOverride) (*upstreamErrorRuleSet, error) {
	set, err := compileUpstreamErrorRules(rules)
	if err != nil {
		return nil, err
	}
	set.builtIn, _, err = compileBuiltInUpstreamOverrides(builtIn)
	return set, err
}

func (s *upstreamErrorRuleSet) configuration() UpstreamRuleConfiguration {
	result := UpstreamRuleConfiguration{Rules: s.snapshot(), BuiltIn: make([]BuiltInUpstreamRule, 0, len(builtInUpstreamRules))}
	for _, rule := range builtInUpstreamRules {
		result.BuiltIn = append(result.BuiltIn, builtInUpstreamRule(s, rule.ID))
	}
	return result
}

func builtInUpstreamRule(set *upstreamErrorRuleSet, id string) BuiltInUpstreamRule {
	for _, rule := range builtInUpstreamRules {
		if rule.ID != id {
			continue
		}
		if set != nil {
			if override, ok := set.builtIn[id]; ok {
				rule.Enabled, rule.MaxSwitches = *override.Enabled, override.MaxSwitches
			}
		}
		return rule
	}
	return BuiltInUpstreamRule{}
}

func (rule BuiltInUpstreamRule) match() *UpstreamErrorRuleMatch {
	action := "switch"
	if !rule.Enabled {
		action = "return"
	}
	return &UpstreamErrorRuleMatch{ID: rule.ID, Name: rule.Name, Source: "built_in", Action: action, MaxSwitches: rule.MaxSwitches}
}

// Classify only a failure already eligible on this forwarding path.
func builtInOpenAIHTTPRuleID(account *Account, status int, msg string, body []byte, failure *UpstreamFailoverError, secondary bool) string {
	switch {
	case isUpstreamModelNotFoundError(status, body),
		status == http.StatusUnauthorized && account != nil && account.Type == AccountTypeAPIKey && isOpenAICompatibleModelNotFoundBody(body),
		status == http.StatusBadRequest && isOpenAICompatibleModelNotFoundBody(body),
		account != nil && account.IsOpenAIOAuthLike() && isOpenAICodexPlanGatedModelError(status, body):
		return builtInModelUnavailable
	case isOpenAIHTTPUpstreamAccessStateError(status, msg, body), status == 401, status == 402, status == 403,
		failure != nil && (failure.IsCredentialFailure() || failure.Reason == OpenAIImagesInsufficientBalanceReason):
		return builtInCredential
	case status == 429, status == 529, isOpenAITransientProcessingError(status, msg, body):
		return builtInCapacity
	case failure != nil && failure.Stage == GatewayFailureStageRequestCompatibility,
		isOpenAIRequestBodyTooLargeError(status, msg, body), openAIImageSizeLimitMessage(status, msg, body) != "":
		return builtInCompatibility
	case secondary:
		return builtInAccountPolicy
	case status >= 500:
		return builtInServerError
	default:
		return builtInClientError
	}
}

func protectedOpenAIHTTPRule(account *Account, status int, body []byte, models ...string) bool {
	hit, _, _ := detectCyberError(body, true)
	return hit || isOpenAIContextWindowError(extractUpstreamErrorMessage(body), body) || isClaudeSafeguardForAccount(account, status, body, models...) || isOpenAIUpstreamSafetyRefusal(status, body)
}

// Preview reports only the static part of the decision; a supplied account ID
// is enough for rule scope but not for inferring its capabilities or health.
func PreviewOpenAIUpstreamRuleConfiguration(rules []UpstreamErrorRule, overrides []BuiltInUpstreamRuleOverride, groupID, accountID int64, status int, path string, body []byte) (*UpstreamErrorRuleMatch, bool, error) {
	set, err := compileUpstreamRuleSettings(rules, overrides)
	if err != nil {
		return nil, false, err
	}
	if status < 400 || status > 599 {
		return nil, false, infraerrors.BadRequest("INVALID_UPSTREAM_RULE_STATUS", "HTTP status must be 400–599")
	}
	switch path {
	case "", "responses", "passthrough", "chat", "messages", "images", "embeddings":
	default:
		return nil, false, infraerrors.BadRequest("INVALID_UPSTREAM_RULE_PATH", "Unknown forwarding path")
	}
	if protectedOpenAIHTTPRule(nil, status, body) {
		return nil, false, nil
	}
	filtered := status == http.StatusBadRequest && isOpenAIRequestFiltered(body)
	nativeResponses := path == "" || path == "responses"
	if match, _ := set.match(groupID, accountID, status, body); match != nil {
		if !filtered || match.Action != "switch" {
			return match, false, nil
		}
		if nativeResponses {
			return match, true, nil // requires the dedicated Responses replay checks
		}
	}
	msg := strings.TrimSpace(extractUpstreamErrorMessage(body))
	// Use the forwarding predicates without an account retry policy. Never
	// turn a conditional match into an unconditional failover in the preview.
	apiKey := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	oauth := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	id := builtInOpenAIHTTPRuleID(apiKey, status, msg, body, nil, false)
	depends := false
	switch {
	case filtered && nativeResponses:
		id, depends = builtInCompatibility, true
	case path == "passthrough":
		if !shouldFailoverOpenAIPassthroughResponse(apiKey, status, body) {
			return nil, true, nil
		}
		depends = !shouldFailoverOpenAIPassthroughResponse(oauth, status, body)
	case path == "images" && isOpenAIImagesInsufficientBalance(body):
		id, depends = builtInCredential, true
	case isUpstreamModelNotFoundError(status, body):
		if path == "embeddings" {
			return nil, true, nil
		}
		depends = true // secondary failover requires model/account handling
	case isOpenAICodexPlanGatedModelError(status, body):
		id, depends = builtInModelUnavailable, true
	case id == builtInModelUnavailable:
		depends = true // provider type, selected protocol and model support
	case !(&OpenAIGatewayService{}).shouldFailoverOpenAIUpstreamResponse(apiKey, status, msg, body):
		return nil, true, nil
	}
	return builtInUpstreamRule(set, id).match(), depends, nil
}
