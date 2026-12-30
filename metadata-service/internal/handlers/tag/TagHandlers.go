package handlers

import (
	"errors"
	"net/http"
	"slices"

	services "metadata-service/internal/services/tag"

	m "github.com/ihulsbus/cookbook/shared/models"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

const adminRole = "cookbook-admin"

// invalidBody explains a body that does not fit the binding rules of TagDTO.
const invalidBody = "expected a tag with a name of 1 to 100 characters"

type TagService interface {
	FindAll(pagination models.PaginationRequest, withRecipeCounts bool) (models.PaginatedResponse[models.TagDTO], error)
	FindSingle(tagDTO models.TagDTO) (models.TagDTO, error)
	Create(tagDTO models.TagDTO) (models.TagDTO, error)
	Update(tagDTO models.TagDTO) (models.TagDTO, error)
	Delete(tagDTO models.TagDTO) error
}

type TagHandlers struct {
	tagService TagService
	logger     m.LoggerInterface
}

func NewTagHandlers(tags TagService, logger m.LoggerInterface) *TagHandlers {
	return &TagHandlers{
		tagService: tags,
		logger:     logger,
	}
}

// GetAll serves GET /metadata/tag: a page of the tags by name. Admins also get
// the number of recipes that use each tag.
func (h *TagHandlers) GetAll(ctx *gin.Context) {
	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	principal, ok := oidc.PrincipalFromContext(ctx)
	isAdmin := ok && slices.Contains(principal.Roles, adminRole)

	tagDTO, err := h.tagService.FindAll(pagination, isAdmin)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, tagDTO)
}

func (h *TagHandlers) Get(ctx *gin.Context) {
	var tagDTO models.TagDTO
	var err error

	tagDTO.ID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid tag ID"})
		return
	}

	tagDTO, err = h.tagService.FindSingle(tagDTO)
	if err != nil {
		switch err.Error() {
		case "not found":
			ctx.JSON(http.StatusNotFound, gin.H{"error": "tag not found"})
			return
		default:
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	ctx.JSON(http.StatusOK, tagDTO)
}

// saveFailed answers a create or update that did not go through. A name that is
// taken comes with the tag that has it, so that a client can use that one.
func saveFailed(ctx *gin.Context, err error) {
	var invalid services.InvalidError
	var conflict *services.ConflictError
	switch {
	case errors.As(err, &invalid):
		ctx.JSON(http.StatusBadRequest, gin.H{"error": invalid.Error()})
	case errors.As(err, &conflict):
		ctx.JSON(http.StatusConflict, gin.H{"error": conflict.Error(), "tag": conflict.Existing})
	case err.Error() == "not found":
		ctx.JSON(http.StatusNotFound, gin.H{"error": "tag not found"})
	default:
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}

// Create serves POST /metadata/tag, for every logged-in user.
func (h *TagHandlers) Create(ctx *gin.Context) {
	var tagDTO models.TagDTO
	var err error

	if err = ctx.ShouldBindJSON(&tagDTO); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": invalidBody})
		return
	}

	tagDTO, err = h.tagService.Create(tagDTO)
	if err != nil {
		saveFailed(ctx, err)
		return
	}

	ctx.JSON(http.StatusCreated, tagDTO)
}

// Update serves PUT /metadata/tag/:id, which renames a tag. Admin only.
func (h *TagHandlers) Update(ctx *gin.Context) {
	var tagDTO models.TagDTO
	var err error

	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid tag ID"})
		return
	}

	if err = ctx.ShouldBindJSON(&tagDTO); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": invalidBody})
		return
	}

	// Use the URL param ID, not whatever ID the body may contain.
	tagDTO.ID = id

	tagDTO, err = h.tagService.Update(tagDTO)
	if err != nil {
		saveFailed(ctx, err)
		return
	}

	ctx.JSON(http.StatusOK, tagDTO)
}

func (h *TagHandlers) Delete(ctx *gin.Context) {
	var tagDTO models.TagDTO
	var err error

	tagDTO.ID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid tag ID"})
		return
	}

	err = h.tagService.Delete(tagDTO)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.Status(http.StatusNoContent)
}
