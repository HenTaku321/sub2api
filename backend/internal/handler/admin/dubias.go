package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/dubias"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ScheduledTestHandler) RegisterDubias(g *gin.RouterGroup) {
	g.Use(func(c *gin.Context) {
		if adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
			response.Forbidden(c, "administrator required")
			c.Abort()
			return
		}
		if h == nil || h.scheduledTestSvc == nil || h.scheduledTestSvc.Dubias == nil {
			response.Error(c, 503, "Dubias unavailable")
			c.Abort()
		}
	})
	g.GET("/status", h.dubiasStatus)
	g.GET("/changes", h.dubiasChanges)
	g.POST("/refresh", h.dubiasStatus)
	g.GET("/notifications", h.dubiasNotifications)
	g.PUT("/notifications", h.dubiasNotifications)
	g.POST("/notifications/test", h.dubiasNotifications)
	plans := g.Group("/plans")
	plans.GET("", h.dubiasList)
	plans.POST("", h.dubiasSave)
	plan := plans.Group("/:id", func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id < 1 {
			response.BadRequest(c, "invalid plan ID")
			c.Abort()
			return
		}
		c.Set("dubiasID", id)
	})
	plan.PUT("", h.dubiasSave)
	plan.DELETE("", h.dubiasAction)
	plan.POST("/run", h.dubiasAction)
	plan.GET("/results", h.dubiasList)
}

func (h *ScheduledTestHandler) dubiasNotifications(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	n := h.scheduledTestSvc.Dubias.Notifications
	if n == nil {
		response.Error(c, http.StatusServiceUnavailable, "Dubias notifications unavailable")
		return
	}
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodGet {
		settings, err := n.Settings(ctx)
		if !response.ErrorFrom(c, err) {
			response.Success(c, settings)
		}
		return
	}
	var req *service.DubiasNotificationUpdate
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10))
	if err != nil || json.Unmarshal(body, &req) != nil || req == nil {
		response.BadRequest(c, "invalid Dubias notification settings")
		return
	}
	if c.Request.Method == http.MethodPost {
		dubiasReply(c, n.Test(ctx, *req))
		return
	}
	dubiasReply(c, n.Save(ctx, *req))
}

// The first request returns a cursor before the browser reads its snapshots.
// Subsequent requests wait without holding a database connection. Keep the
// timeout below the admin client's 30s deadline.
func (h *ScheduledTestHandler) dubiasChanges(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	s := h.scheduledTestSvc.Dubias
	plans, plansChanged := s.PlanChanges()
	refs, refsChanged := dubias.ReferenceChanges()
	template, templateChanged := s.CodexTemplateChanges()
	// Older clients do not send the template cursor.
	if c.Query("plans") == strconv.FormatUint(plans, 10) && c.Query("references") == strconv.FormatUint(refs, 10) &&
		(c.Query("template") == "" || c.Query("template") == strconv.FormatUint(template, 10)) {
		select {
		case <-c.Request.Context().Done():
			return
		case <-plansChanged:
		case <-refsChanged:
		case <-templateChanged:
		case <-time.After(20 * time.Second):
		}
		plans, _ = s.PlanChanges()
		refs, _ = dubias.ReferenceChanges()
		template, _ = s.CodexTemplateChanges()
	}
	response.Success(c, gin.H{"plans": plans, "references": refs, "template": template})
}

func (h *ScheduledTestHandler) dubiasStatus(c *gin.Context) {
	if c.Request.Method == http.MethodPost && !dubias.TriggerCheck() {
		response.Error(c, 503, "updater unavailable")
		return
	}
	version, source := h.scheduledTestSvc.Dubias.Version(c.Request.Context())
	template, reason := h.scheduledTestSvc.Dubias.CodexTemplateStatus()
	response.Success(c, gin.H{
		"references": dubias.Status(), "timezone": timezone.Name(), "codex_version": version, "codex_source": source,
		"codex_template": template, "codex_template_reason": reason,
	})
}
func (h *ScheduledTestHandler) dubiasList(c *gin.Context) {
	s := h.scheduledTestSvc.Dubias
	page, size := response.ParsePagination(c)
	ctx := c.Request.Context()
	var items any
	var total int64
	var err error
	if id := c.GetInt64("dubiasID"); id != 0 {
		items, total, err = s.History(ctx, id, page, size)
	} else {
		items, total, err = s.List(ctx, c.Query("search"), page, size)
	}
	if err != nil {
		response.InternalError(c, "could not read Dubias records")
		return
	}
	response.Paginated(c, items, total, page, size)
}
func (h *ScheduledTestHandler) dubiasSave(c *gin.Context) {
	var req struct {
		service.DubiasOptions
		AccountIDs []int64 `json:"account_ids"`
		Model      string  `json:"model_id"`
	}
	req.DubiasOptions = service.DubiasOptions{Enabled: true, UseCodex: true, Cron: "0 0 * * *", MaxResults: 100}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid Dubias plan")
		return
	}
	err := h.scheduledTestSvc.Dubias.Save(c.Request.Context(), c.GetInt64("dubiasID"), req.AccountIDs, req.Model, req.DubiasOptions)
	dubiasReply(c, err)
}
func (h *ScheduledTestHandler) dubiasAction(c *gin.Context) {
	s := h.scheduledTestSvc.Dubias
	id := c.GetInt64("dubiasID")
	if c.Request.Method == http.MethodDelete {
		dubiasReply(c, s.Delete(c.Request.Context(), id))
		return
	}
	dubiasReply(c, s.Queue(c.Request.Context(), id))
}
func dubiasReply(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrDubiasConflict):
		response.Error(c, http.StatusConflict, err.Error())
	case err != nil:
		response.ErrorFrom(c, err)
	default:
		response.Success(c, gin.H{"ok": true})
	}
}
