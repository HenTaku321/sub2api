package admin

import (
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type TrafficHandler struct{ service *service.TrafficService }

func NewTrafficHandler(s *service.TrafficService) *TrafficHandler { return &TrafficHandler{service: s} }
func (h *TrafficHandler) Summary(c *gin.Context) {
	result, err := h.service.Summary(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Failed to get traffic statistics")
		return
	}
	response.Success(c, result)
}
func (h *TrafficHandler) Trend(c *gin.Context) {
	meta, err := h.service.Metadata(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Failed to get traffic statistics")
		return
	}
	start, end, err := service.TrafficDateRange(meta, c.Query("start_date"), c.Query("end_date"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	result, err := h.service.Trend(c.Request.Context(), meta, start, end)
	if err != nil {
		response.InternalError(c, "Failed to get traffic trend")
		return
	}
	response.Success(c, result)
}
func (h *TrafficHandler) Accounts(c *gin.Context) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 1000000 {
		response.BadRequest(c, "invalid page")
		return
	}
	size, err := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if err != nil || size < 1 || size > 100 {
		response.BadRequest(c, "page_size must be between 1 and 100")
		return
	}
	search := strings.TrimSpace(c.Query("search"))
	if len(search) > 200 {
		response.BadRequest(c, "search is too long")
		return
	}
	meta, err := h.service.Metadata(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Failed to get traffic statistics")
		return
	}
	start, end, err := service.TrafficDateRange(meta, c.Query("start_date"), c.Query("end_date"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	result, err := h.service.Accounts(c.Request.Context(), meta, start, end, search, page, size)
	if err != nil {
		response.InternalError(c, "Failed to get account traffic")
		return
	}
	response.Success(c, result)
}
