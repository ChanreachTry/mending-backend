package task

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

// RegisterRoutes mounts all technician task routes under /api/v1/tasks.
func RegisterRoutes(
	api *gin.RouterGroup,
	database *db.DB,
	hub *notification.Hub,
	store storage.Storage,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, hub, logger)
	h := NewHandler(svc, store, logger)

	tasks := api.Group("/tasks", requireAuth, middleware.RequireRole("technician"))
	{
		tasks.GET("", h.listTasks)
		tasks.GET("/:id", h.getTask)
		tasks.PATCH("/:id/status", h.updateTaskStatus)
		tasks.POST("/:id/notes", h.addNote)
		tasks.GET("/:id/report", h.getRepairReport)
		tasks.PATCH("/:id/report", h.updateRepairSummary)
	}
}
