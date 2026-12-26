package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type TelegramNotificationHandler struct {
	notifications *service.TelegramNotifications
}

func NewTelegramNotificationHandler(notifications *service.TelegramNotifications) *TelegramNotificationHandler {
	return &TelegramNotificationHandler{notifications: notifications}
}

func (h *TelegramNotificationHandler) Register(g *gin.RouterGroup) {
	g.Use(func(c *gin.Context) {
		if adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
			response.Forbidden(c, "administrator required")
			c.Abort()
			return
		}
		if h == nil || h.notifications == nil {
			response.Error(c, http.StatusServiceUnavailable, "Telegram notifications unavailable")
			c.Abort()
		}
	})
	g.GET("/telegram", h.get)
	g.PUT("/telegram", h.save)
	g.POST("/telegram/test", h.test)
}

func (h *TelegramNotificationHandler) get(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	settings, err := h.notifications.Settings(c.Request.Context())
	if !response.ErrorFrom(c, err) {
		response.Success(c, settings)
	}
}

func decodeTelegramNotificationUpdate(c *gin.Context) (*service.TelegramNotificationUpdate, bool) {
	var req *service.TelegramNotificationUpdate
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10))
	if err != nil || json.Unmarshal(body, &req) != nil || req == nil {
		response.BadRequest(c, "invalid Telegram notification settings")
		return nil, false
	}
	return req, true
}

func (h *TelegramNotificationHandler) save(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	req, ok := decodeTelegramNotificationUpdate(c)
	if !ok {
		return
	}
	if response.ErrorFrom(c, h.notifications.Save(c.Request.Context(), *req)) {
		return
	}
	response.Success(c, gin.H{"saved": true})
}

func (h *TelegramNotificationHandler) test(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	req, ok := decodeTelegramNotificationUpdate(c)
	if !ok {
		return
	}
	if response.ErrorFrom(c, h.notifications.Test(c.Request.Context(), *req)) {
		return
	}
	response.Success(c, gin.H{"sent": true})
}
