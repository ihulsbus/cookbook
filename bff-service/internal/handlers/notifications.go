package handlers

import (
	"context"
	"net/http"

	"bff-service/internal/services"

	"github.com/gin-gonic/gin"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// NotificationLister reads the caller's notifications, with names.
type NotificationLister interface {
	List(ctx context.Context, pagination m.PaginationRequest) (services.NotificationPage, error)
}

// NotificationHandlers serves /api/v2/bff/notifications.
type NotificationHandlers struct {
	reader NotificationLister
	logger m.LoggerInterface
}

// NewNotificationHandlers builds NotificationHandlers.
func NewNotificationHandlers(reader NotificationLister, logger m.LoggerInterface) *NotificationHandlers {
	return &NotificationHandlers{reader: reader, logger: logger}
}

// List serves GET /notifications?page=&limit=: the caller's notifications,
// newest first, with the names of their recipes and users.
func (h *NotificationHandlers) List(ctx *gin.Context) {
	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	page, err := h.reader.List(ctx.Request.Context(), pagination)
	if err != nil {
		fail(ctx, h.logger, err)
		return
	}
	ctx.JSON(http.StatusOK, page)
}
