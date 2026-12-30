package handlers

import (
	"context"
	"net/http"

	"bff-service/internal/services"

	"github.com/gin-gonic/gin"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// AdminReader combines what the services know for the admin area.
type AdminReader interface {
	Problems(ctx context.Context) []services.Problem
	Changes(ctx context.Context, filter changelog.Filter) (services.ChangePage, error)
	ChangeUsers(ctx context.Context) ([]services.ChangeUser, error)
}

// AdminHandlers serves /api/v2/bff/admin, for admins only.
type AdminHandlers struct {
	reader AdminReader
	logger m.LoggerInterface
}

// NewAdminHandlers builds AdminHandlers.
func NewAdminHandlers(reader AdminReader, logger m.LoggerInterface) *AdminHandlers {
	return &AdminHandlers{reader: reader, logger: logger}
}

// Problems serves GET /admin/problems: how much data there is to fix, by kind.
func (h *AdminHandlers) Problems(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, gin.H{"problems": h.reader.Problems(ctx.Request.Context())})
}

// Changes serves GET /admin/changes?kind=&subject=&user=&from=&until=&before=&limit=:
// who changed shared data, newest first.
func (h *AdminHandlers) Changes(ctx *gin.Context) {
	filter, err := changelog.ParseFilter(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	page, err := h.reader.Changes(ctx.Request.Context(), filter)
	if err != nil {
		fail(ctx, h.logger, err)
		return
	}
	ctx.JSON(http.StatusOK, page)
}

// ChangeUsers serves GET /admin/changes/users: everyone who changed something.
func (h *AdminHandlers) ChangeUsers(ctx *gin.Context) {
	users, err := h.reader.ChangeUsers(ctx.Request.Context())
	if err != nil {
		fail(ctx, h.logger, err)
		return
	}
	ctx.JSON(http.StatusOK, users)
}
