package handlers

import (
	"errors"
	"net/http"
	"slices"

	"metadata-service/internal/named"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

const adminRole = "cookbook-admin"

// NamedService has the rules for the entries of one kind.
type NamedService interface {
	FindAll(pagination m.PaginationRequest, withRecipeCounts bool) (m.PaginatedResponse[m.NamedDTO], error)
	FindSingle(id uuid.UUID) (m.NamedDTO, error)
	Create(entry m.NamedDTO, by uuid.UUID) (m.NamedDTO, error)
	Update(entry m.NamedDTO, by uuid.UUID) (m.NamedDTO, error)
	Delete(id uuid.UUID, by uuid.UUID) error
	Merge(from, into uuid.UUID, by uuid.UUID) (m.NamedDTO, error)
}

// NamedHandlers serves the entries of one kind.
type NamedHandlers struct {
	service NamedService
	kind    named.Kind
	logger  m.LoggerInterface
}

// NewNamedHandlers builds NamedHandlers for kind.
func NewNamedHandlers(service NamedService, kind named.Kind, logger m.LoggerInterface) *NamedHandlers {
	return &NamedHandlers{service: service, kind: kind, logger: logger}
}

// GetAll serves a page of the entries by name. Admins also get the number of
// recipes that use each one.
func (h *NamedHandlers) GetAll(ctx *gin.Context) {
	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	principal, ok := oidc.PrincipalFromContext(ctx)
	isAdmin := ok && slices.Contains(principal.Roles, adminRole)

	page, err := h.service.FindAll(pagination, isAdmin)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, page)
}

// Get serves one entry.
func (h *NamedHandlers) Get(ctx *gin.Context) {
	id, ok := h.entryID(ctx)
	if !ok {
		return
	}
	entry, err := h.service.FindSingle(id)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, entry)
}

// Create adds an entry.
func (h *NamedHandlers) Create(ctx *gin.Context) {
	by, ok := h.userID(ctx)
	if !ok {
		return
	}
	entry, ok := h.body(ctx)
	if !ok {
		return
	}
	created, err := h.service.Create(entry, by)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusCreated, created)
}

// Update renames an entry.
func (h *NamedHandlers) Update(ctx *gin.Context) {
	by, ok := h.userID(ctx)
	if !ok {
		return
	}
	id, ok := h.entryID(ctx)
	if !ok {
		return
	}
	entry, ok := h.body(ctx)
	if !ok {
		return
	}
	// Use the URL param ID, not whatever ID the body may contain.
	entry.ID = id

	renamed, err := h.service.Update(entry, by)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, renamed)
}

// Delete removes an entry.
func (h *NamedHandlers) Delete(ctx *gin.Context) {
	by, ok := h.userID(ctx)
	if !ok {
		return
	}
	id, ok := h.entryID(ctx)
	if !ok {
		return
	}
	if err := h.service.Delete(id, by); err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}

// Merge replaces an entry with the one in the body, {"into": "<id>"}, on all
// recipes, and deletes it. It answers with the entry that was kept.
func (h *NamedHandlers) Merge(ctx *gin.Context) {
	by, ok := h.userID(ctx)
	if !ok {
		return
	}
	id, ok := h.entryID(ctx)
	if !ok {
		return
	}
	var body struct {
		Into uuid.UUID `json:"into"`
	}
	if err := ctx.ShouldBindJSON(&body); err != nil || body.Into == uuid.Nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "expected the ID of the " + h.kind.Name + " to keep in into"})
		return
	}
	kept, err := h.service.Merge(id, body.Into, by)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, kept)
}

// fail answers a request that did not go through. A name that is taken comes
// with the entry that has it, so that a client can use that one.
func (h *NamedHandlers) fail(ctx *gin.Context, err error) {
	var (
		invalid  named.InvalidError
		conflict *named.ConflictError
		inUse    *named.InUseError
	)
	switch {
	case errors.As(err, &invalid):
		ctx.JSON(http.StatusBadRequest, gin.H{"error": invalid.Error()})
	case errors.As(err, &conflict):
		ctx.JSON(http.StatusConflict, gin.H{"error": conflict.Error(), h.kind.Name: conflict.Existing})
	case errors.As(err, &inUse):
		ctx.JSON(http.StatusConflict, gin.H{"error": inUse.Error(), "recipe_count": inUse.RecipeCount})
	case errors.Is(err, named.ErrNotFound):
		ctx.JSON(http.StatusNotFound, gin.H{"error": h.kind.Name + " not found"})
	default:
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}

// userID returns who makes the request, for the change log.
func (h *NamedHandlers) userID(ctx *gin.Context) (uuid.UUID, bool) {
	principal, ok := oidc.PrincipalFromContext(ctx)
	if !ok {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated principal"})
		return uuid.Nil, false
	}
	id, err := uuid.Parse(principal.UserID)
	if err != nil {
		hh.LogWithRequestID(ctx.Request.Context(), h.logger).Errorf("principal sub %q is not a UUID: %s", principal.UserID, err.Error())
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "invalid principal"})
		return uuid.Nil, false
	}
	return id, true
}

func (h *NamedHandlers) entryID(ctx *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + h.kind.Name + " ID"})
		return uuid.Nil, false
	}
	return id, true
}

func (h *NamedHandlers) body(ctx *gin.Context) (m.NamedDTO, bool) {
	var entry m.NamedDTO
	if err := ctx.ShouldBindJSON(&entry); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "expected a " + h.kind.Name + " with a name of 1 to 100 characters"})
		return m.NamedDTO{}, false
	}
	return entry, true
}
