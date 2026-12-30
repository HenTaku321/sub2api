package admin

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetUpstreamErrorRules(c *gin.Context) {
	rules, err := h.settingService.GetUpstreamRuleConfiguration(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, rules)
}

type upstreamRulesRequest struct {
	BuiltIn *[]service.BuiltInUpstreamRuleOverride `json:"built_in_rules"`
	Rules   []service.UpstreamErrorRule            `json:"rules" binding:"required"`
}

func (h *SettingHandler) UpdateUpstreamErrorRules(c *gin.Context) {
	var req upstreamRulesRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid rules")
		return
	}
	rules, err := h.settingService.SetUpstreamRuleConfiguration(c.Request.Context(), req.Rules, req.BuiltIn)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, rules)
}

func (h *SettingHandler) TestUpstreamErrorRules(c *gin.Context) {
	var req struct {
		upstreamRulesRequest
		Path      string `json:"path"`
		GroupID   int64  `json:"group_id"`
		AccountID int64  `json:"account_id"`
		Status    int    `json:"status" binding:"required"`
		Body      string `json:"body"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 3<<20)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid rule test")
		return
	}
	var overrides []service.BuiltInUpstreamRuleOverride
	if req.BuiltIn != nil {
		overrides = *req.BuiltIn
	} else {
		config, err := h.settingService.GetUpstreamRuleConfiguration(c.Request.Context())
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		for _, rule := range config.BuiltIn {
			overrides = append(overrides, service.BuiltInUpstreamRuleOverride{ID: rule.ID, Enabled: &rule.Enabled, MaxSwitches: rule.MaxSwitches})
		}
	}
	match, depends, err := service.PreviewOpenAIUpstreamRuleConfiguration(req.Rules, overrides, req.GroupID, req.AccountID, req.Status, req.Path, []byte(req.Body))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"match": match, "requires_account_state": depends})
}
