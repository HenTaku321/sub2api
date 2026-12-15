package admin

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetUpstreamErrorRules(c *gin.Context) {
	rules, err := h.settingService.GetUpstreamErrorRules(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"rules": rules})
}

type upstreamRulesRequest struct {
	Rules []service.UpstreamErrorRule `json:"rules" binding:"required"`
}

func (h *SettingHandler) UpdateUpstreamErrorRules(c *gin.Context) {
	var req upstreamRulesRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid rules")
		return
	}
	rules, err := h.settingService.SetUpstreamErrorRules(c.Request.Context(), req.Rules)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"rules": rules})
}

func (h *SettingHandler) TestUpstreamErrorRules(c *gin.Context) {
	var req struct {
		upstreamRulesRequest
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
	match, err := service.PreviewUpstreamErrorRules(req.Rules, req.GroupID, req.AccountID, req.Status, []byte(req.Body))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"match": match})
}
