// Package handlers serves the notification API.
package handlers

import (
	"context"
	"errors"
	"net/http"

	m "notification-service/internal/models"
	"notification-service/internal/services"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	sm "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

// NotificationService gives users access to their own notifications.
type NotificationService interface {
	List(ctx context.Context, userID uuid.UUID, pagination sm.PaginationRequest) (m.NotificationPage, error)
	MarkRead(ctx context.Context, userID, id uuid.UUID) error
	MarkAllRead(ctx context.Context, userID uuid.UUID) error
}

// HttpHandlers serves /api/v2/notification.
type HttpHandlers struct {
	service NotificationService
	logger  sm.LoggerInterface
}

// NewHttpHandlers builds HttpHandlers.
func NewHttpHandlers(service NotificationService, logger sm.LoggerInterface) *HttpHandlers {
	return &HttpHandlers{service: service, logger: logger}
}

// List serves GET /notification?page=&limit=: the caller's notifications,
// newest first, and how many are unread.
func (h *HttpHandlers) List(ctx *gin.Context) {
	userID, ok := callerID(ctx)
	if !ok {
		return
	}
	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	page, err := h.service.List(ctx.Request.Context(), userID, pagination)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, page)
}

// MarkRead serves POST /notification/:id/read. Someone else's notification is
// a 404, the same as one that does not exist.
func (h *HttpHandlers) MarkRead(ctx *gin.Context) {
	userID, ok := callerID(ctx)
	if !ok {
		return
	}
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid notification id"})
		return
	}

	if err := h.service.MarkRead(ctx.Request.Context(), userID, id); err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}

// MarkAllRead serves POST /notification/read-all.
func (h *HttpHandlers) MarkAllRead(ctx *gin.Context) {
	userID, ok := callerID(ctx)
	if !ok {
		return
	}

	if err := h.service.MarkAllRead(ctx.Request.Context(), userID); err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}

func (h *HttpHandlers) fail(ctx *gin.Context, err error) {
	if errors.Is(err, services.ErrNotFound) {
		ctx.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	hh.LogWithRequestID(ctx.Request.Context(), h.logger).Errorf("%s %s failed: %v", ctx.Request.Method, ctx.FullPath(), err)
	ctx.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
}

// callerID returns the ID of the logged-in user, or answers 401.
func callerID(ctx *gin.Context) (uuid.UUID, bool) {
	principal, ok := oidc.PrincipalFromContext(ctx)
	if !ok {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated principal"})
		return uuid.Nil, false
	}
	id, err := uuid.Parse(principal.UserID)
	if err != nil {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "invalid principal"})
		return uuid.Nil, false
	}
	return id, true
}
