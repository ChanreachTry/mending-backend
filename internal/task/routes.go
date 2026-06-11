package task

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
)

// RegisterRoutes mounts all technician task routes under /api/v1/tasks.
func RegisterRoutes(
	api *gin.RouterGroup,
	database *db.DB,
	hub *notification.Hub,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, hub, logger)
	h := NewHandler(svc, logger)

	tasks := api.Group("/tasks", requireAuth, middleware.RequireRole("technician"))
	{
		tasks.GET("", h.listTasks)
		tasks.GET("/:id", h.getTask)
		tasks.PATCH("/:id/status", h.updateTaskStatus)
		tasks.GET("/:id/report", h.getRepairReport)
		tasks.PATCH("/:id/report", h.updateRepairSummary)
		tasks.POST("/:id/report/images", h.addReportImage)
	}
}
