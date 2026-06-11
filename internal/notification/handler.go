package notification

import (
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Handler struct {
	hub     *Hub
	queries *sqlc.Queries
	logger  *zap.Logger
}

func NewHandler(hub *Hub, queries *sqlc.Queries, logger *zap.Logger) *Handler {
	return &Handler{hub: hub, queries: queries, logger: logger}
}

// stream opens a Server-Sent Events connection and pushes notifications in real time.
func (h *Handler) stream(c *gin.Context) {
	userID := mustUserID(c)

	ch, unsubscribe := h.hub.Subscribe(userID)
	defer unsubscribe()

	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no") // disable nginx buffering

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	c.Stream(func(w io.Writer) bool {
		select {
		case event, ok := <-ch:
			if !ok {
				return false
			}
			c.SSEvent(event.Type, event)
			return true
		case <-ticker.C:
			// heartbeat keeps the connection alive through proxies
			c.SSEvent("heartbeat", gin.H{})
			return true
		case <-c.Request.Context().Done():
			return false
		}
	})
}

func (h *Handler) list(c *gin.Context) {
	userID := mustUserID(c)

	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	notifs, err := h.queries.ListNotifications(c.Request.Context(), sqlc.ListNotificationsParams{
		UserID: userID,
		Off:    int32(offset),
		Lim:    int32(limit),
	})
	if err != nil {
		h.logger.Error("list notifications failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list notifications"})
		return
	}

	unread, err := h.queries.GetUnreadNotificationCount(c.Request.Context(), userID)
	if err != nil {
		h.logger.Error("get unread count failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get unread count"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"notifications": notifs,
		"unread_count":  unread,
	})
}

func (h *Handler) markRead(c *gin.Context) {
	userID := mustUserID(c)

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid notification id"})
		return
	}

	if err := h.queries.MarkNotificationRead(c.Request.Context(), sqlc.MarkNotificationReadParams{
		ID:     id,
		UserID: userID,
	}); err != nil {
		h.logger.Error("mark notification read failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mark notification read"})
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) markAllRead(c *gin.Context) {
	userID := mustUserID(c)

	if err := h.queries.MarkAllNotificationsRead(c.Request.Context(), userID); err != nil {
		h.logger.Error("mark all notifications read failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mark all notifications read"})
		return
	}

	c.Status(http.StatusNoContent)
}

func mustClaims(c *gin.Context) *auth.Claims {
	v, _ := c.Get("claims")
	return v.(*auth.Claims)
}

func mustUserID(c *gin.Context) uuid.UUID {
	return mustClaims(c).UserID
}
