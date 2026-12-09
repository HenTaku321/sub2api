package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type TrafficHandler struct{ service *service.TrafficService }

func NewTrafficHandler(s *service.TrafficService) *TrafficHandler { return &TrafficHandler{service: s} }

func (h *TrafficHandler) BatchAccounts(c *gin.Context) {
	var input struct {
		AccountIDs []int64 `json:"account_ids" binding:"required,min=1,max=1000,dive,gt=0"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		response.BadRequest(c, "account_ids must contain 1 to 1000 positive IDs")
		return
	}
	result, err := h.service.BatchAccounts(c.Request.Context(), input.AccountIDs)
	if err != nil {
		response.InternalError(c, "Failed to get account traffic")
		return
	}
	response.Success(c, result)
}

// Summary reads daily rollups, including failures and retries, without scanning usage logs.
func (h *TrafficHandler) Summary(c *gin.Context) {
	result, err := h.service.Summary(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Failed to get traffic summary")
		return
	}
	response.Success(c, result)
}
