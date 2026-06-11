package notification

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

func RegisterRoutes(rg *gin.RouterGroup, hub *Hub, queries *sqlc.Queries, logger *zap.Logger, requireAuth gin.HandlerFunc) {
	h := NewHandler(hub, queries, logger)

	protected := rg.Group("", requireAuth)
	protected.GET("/stream", h.stream)
	protected.GET("", h.list)
	protected.PATCH("/:id/read", h.markRead)
	protected.PATCH("/read-all", h.markAllRead)
}
