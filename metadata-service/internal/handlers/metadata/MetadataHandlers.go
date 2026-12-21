package handlers

import (
	"context"
	"net/http"

	m "github.com/ihulsbus/cookbook/shared/models"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

type MetadataService interface {
	FindAll(pagination models.PaginationRequest) (models.PaginatedResponse[models.RecipeMetadataDTO], error)
	FindByRecipeIDs(recipeIDs []uuid.UUID) ([]models.RecipeMetadataDTO, error)
	Find(recipeID uuid.UUID) (*models.RecipeMetadataDTO, error)
	Create(recipeID uuid.UUID, meta *models.RecipeMetadataDTO) (*models.RecipeMetadataDTO, error)
	Update(recipeID uuid.UUID, meta *models.RecipeMetadataDTO) (*models.RecipeMetadataDTO, error)
	Delete(recipeID uuid.UUID) error
}

// RecipeFilter narrows a list of recipes to the ones a principal may read.
type RecipeFilter interface {
	FilterReadable(ctx context.Context, principal *oidc.Principal, recipeIDs []uuid.UUID) ([]uuid.UUID, error)
}

type MetadataHandlers struct {
	MetadataService MetadataService
	recipeFilter    RecipeFilter
	logger          m.LoggerInterface
}

func NewMetadataHandlers(metadata MetadataService, recipeFilter RecipeFilter, logger m.LoggerInterface) *MetadataHandlers {
	return &MetadataHandlers{
		MetadataService: metadata,
		recipeFilter:    recipeFilter,
		logger:          logger,
	}
}

// GetAll serves GET /metadata/recipe. With ?ids=a,b,c it returns the metadata
// of those recipes to any caller, silently leaving out the ones they may not
// read. Without it, it lists all metadata, which the router restricts to
// admins.
func (h *MetadataHandlers) GetAll(ctx *gin.Context) {
	ids, isBatch, err := hh.ParseIDList(ctx, "ids", hh.MaxBatchIDs)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if isBatch {
		h.getBatch(ctx, ids)
		return
	}

	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	metadata, err := h.MetadataService.FindAll(pagination)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, metadata)
}

func (h *MetadataHandlers) getBatch(ctx *gin.Context, ids []uuid.UUID) {
	principal, ok := oidc.PrincipalFromContext(ctx)
	if !ok {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated principal"})
		return
	}

	readable, err := h.recipeFilter.FilterReadable(ctx.Request.Context(), principal, ids)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "authorization check failed"})
		return
	}

	var metadata []models.RecipeMetadataDTO
	if len(readable) > 0 {
		metadata, err = h.MetadataService.FindByRecipeIDs(readable)
		if err != nil {
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	ctx.JSON(http.StatusOK, models.SinglePage(metadata))
}

func (h *MetadataHandlers) Get(ctx *gin.Context) {
	var recipeID uuid.UUID
	var err error

	recipeID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid Recipe ID"})
		return
	}

	metadata, err := h.MetadataService.Find(recipeID)
	if err != nil {
		switch err.Error() {
		case "not found":
			ctx.JSON(http.StatusNotFound, gin.H{"error": "recipe not found"})
			return
		default:
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	ctx.JSON(http.StatusOK, metadata)
}

func (h *MetadataHandlers) Create(ctx *gin.Context) {
	var recipeID uuid.UUID
	var metadata models.RecipeMetadataDTO
	var err error

	recipeID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid Recipe ID"})
		return
	}

	if err = ctx.ShouldBindJSON(&metadata); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	metadataResponse, err := h.MetadataService.Create(recipeID, &metadata)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusCreated, metadataResponse)
}

func (h *MetadataHandlers) Update(ctx *gin.Context) {
	var recipeID uuid.UUID
	var metadata models.RecipeMetadataDTO
	var err error

	recipeID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid recipe ID"})
		return
	}

	if err = ctx.ShouldBindJSON(&metadata); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	metadataResponse, err := h.MetadataService.Update(recipeID, &metadata)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, metadataResponse)
}

func (h *MetadataHandlers) Delete(ctx *gin.Context) {
	var recipeID uuid.UUID
	var err error

	recipeID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid recipe ID"})
		return
	}

	err = h.MetadataService.Delete(recipeID)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.Status(http.StatusNoContent)
}
