package admin

import (
	"context"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func ProvideUsageHandler(usage *service.UsageService, keys *service.APIKeyService, admin service.AdminService, cleanup *service.UsageCleanupService, reprice *service.UsageRepriceService) *UsageHandler {
	h := NewUsageHandler(usage, keys, admin, cleanup)
	h.reprice = reprice
	return h
}

func (h *UsageHandler) RegisterReprice(group *gin.RouterGroup, stepUp middleware.StepUpAuthMiddleware) {
	group.Use(func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 || c.GetString("auth_method") != "jwt" {
			response.Error(c, http.StatusForbidden, "Administrator login required")
			c.Abort()
			return
		}
		if h == nil || h.reprice == nil {
			response.Error(c, http.StatusServiceUnavailable, "Usage repricing unavailable")
			c.Abort()
			return
		}
		c.Next()
	})
	group.POST("/summary", h.previewReprice(true))
	group.POST("/preview", h.previewReprice(false))
	group.POST("/tasks", gin.HandlerFunc(stepUp), h.confirmReprice)
	group.GET("/tasks", func(c *gin.Context) {
		gid, err := strconv.ParseInt(c.Query("group_id"), 10, 64)
		if err != nil || gid <= 0 {
			response.BadRequest(c, "Invalid group_id")
			return
		}
		tasks, err := h.reprice.Tasks(c.Request.Context(), gid)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, tasks)
	})
	group.GET("/tasks/:id", func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "Invalid task ID")
			return
		}
		task, err := h.reprice.Task(c.Request.Context(), id)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, task)
	})
	group.POST("/tasks/:id/cancel", gin.HandlerFunc(stepUp), func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "Invalid task ID")
			return
		}
		subject, _ := middleware.GetAuthSubjectFromContext(c)
		executeAdminIdempotentJSON(c, "admin.usage.reprice.cancel", []int64{subject.UserID, id}, service.DefaultWriteIdempotencyTTL(), func(ctx context.Context) (any, error) { return h.reprice.Cancel(ctx, subject.UserID, id) })
	})
}

func (h *UsageHandler) previewReprice(summary bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var f service.RepriceFilter
		if err := c.ShouldBindJSON(&f); err != nil {
			response.BadRequest(c, "Invalid pricing filters")
			return
		}
		subject, _ := middleware.GetAuthSubjectFromContext(c)
		result, err := h.reprice.Preview(c.Request.Context(), f, subject.UserID, summary)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, result)
	}
}

func (h *UsageHandler) confirmReprice(c *gin.Context) {
	var request struct {
		PreviewID int64   `json:"preview_id" binding:"required,gt=0"`
		IDs       []int64 `json:"ids" binding:"required,min=1,max=500,dive,gt=0"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BadRequest(c, "Invalid preview or selection")
		return
	}
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	executeAdminIdempotentJSON(c, "admin.usage.reprice.confirm", gin.H{"actor": subject.UserID, "request": request}, service.DefaultWriteIdempotencyTTL(), func(ctx context.Context) (any, error) {
		return h.reprice.Confirm(ctx, subject.UserID, request.PreviewID, request.IDs)
	})
}
