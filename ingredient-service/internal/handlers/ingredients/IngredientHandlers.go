package handlers

import (
	"errors"
	"ingredient-service/internal/handlers/respond"
	"ingredient-service/internal/services/inuse"
	"ingredient-service/internal/services/invalid"
	"net/http"

	m "github.com/ihulsbus/cookbook/shared/models"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/ihulsbus/cookbook/shared/models"
)

type IngredientService interface {
	FindAll(pagination models.PaginationRequest, query string) (models.PaginatedResponse[models.IngredientDTO], error)
	FindGaps(pagination models.PaginationRequest, query string) (models.PaginatedResponse[models.IngredientDTO], error)
	FindUnknownAllergens(pagination models.PaginationRequest, query string) (models.PaginatedResponse[models.IngredientDTO], error)
	FindByIDs(ids []uuid.UUID) ([]models.IngredientDTO, error)
	FindSingle(ingredientDTO models.IngredientDTO) (models.IngredientDTO, error)
	Create(ingredientDTO models.IngredientDTO, createdBy uuid.UUID, force bool) (models.IngredientDTO, []models.IngredientDTO, error)
	Update(ingredientDTO models.IngredientDTO, by uuid.UUID) (models.IngredientDTO, error)
	Delete(ingredientDTO models.IngredientDTO, by uuid.UUID) error
	Suggest(q string) ([]models.IngredientDTO, error)
}

type IngredientHandlers struct {
	ingredientService IngredientService
	logger            m.LoggerInterface
}

func NewIngredientHandlers(ingredients IngredientService, logger m.LoggerInterface) *IngredientHandlers {
	return &IngredientHandlers{
		ingredientService: ingredients,
		logger:            logger,
	}
}

// GetAll serves GET /ingredient: a page of the catalog, with ?q= only the
// ingredients whose name contains it, or with ?ids=a,b,c exactly
// those ingredients, unpaged. Unknown IDs are left out. ?missing=true, for
// admins only, narrows the page to ingredients without a density or weight that
// recipes need, and ?missing=allergens to those with an unknown allergen.
func (h IngredientHandlers) GetAll(ctx *gin.Context) {
	ids, isBatch, err := hh.ParseIDList(ctx, "ids", hh.MaxBatchIDs)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if isBatch {
		ingredients, err := h.ingredientService.FindByIDs(ids)
		if err != nil {
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		ctx.JSON(http.StatusOK, models.SinglePage(ingredients))
		return
	}

	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	find := h.ingredientService.FindAll
	if missing, ok := ctx.GetQuery("missing"); ok {
		switch missing {
		case "true":
			find = h.ingredientService.FindGaps
		case "allergens":
			find = h.ingredientService.FindUnknownAllergens
		default:
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "missing must be true or allergens, or left out"})
			return
		}
	}

	ingredientDTO, err := find(pagination, ctx.Query("q"))
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, ingredientDTO)
}

func (h IngredientHandlers) GetSingle(ctx *gin.Context) {
	var ingredientDTO models.IngredientDTO
	var err error

	ingredientDTO.ID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid ingredient ID"})
		return
	}

	ingredientDTO, err = h.ingredientService.FindSingle(ingredientDTO)
	if err != nil {
		switch err.Error() {
		case "not found":
			ctx.JSON(http.StatusNotFound, gin.H{"error": "no ingredient found"})
			return
		default:
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	ctx.JSON(http.StatusOK, ingredientDTO)
}

// Create adds an ingredient to the shared catalog. Any authenticated
// user may do this - duplicate prevention, not an admin gate, keeps the
// catalog clean. ?force=true skips the near-duplicate block; an exact
// normalized duplicate always blocks regardless.
func (h IngredientHandlers) Create(ctx *gin.Context) {
	createdBy, ok := respond.UserID(ctx, h.logger)
	if !ok {
		return
	}

	var ingredientDTO models.IngredientDTO
	if err := ctx.ShouldBindJSON(&ingredientDTO); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "unexpected JSON input"})
		return
	}

	force := ctx.Query("force") == "true"

	created, candidates, err := h.ingredientService.Create(ingredientDTO, createdBy, force)
	var invalidErr invalid.Error
	if errors.As(err, &invalidErr) {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": invalidErr.Error()})
		return
	}
	if err != nil {
		switch err.Error() {
		case "name is empty", "existing id on new element is not allowed":
			ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case "duplicate":
			ctx.JSON(http.StatusConflict, gin.H{"error": "ingredient already exists", "candidates": candidates})
		case "similar ingredients exist":
			ctx.JSON(http.StatusConflict, gin.H{"error": "similar ingredient exists - did you mean one of these? pass force=true to create anyway", "candidates": candidates})
		default:
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		}
		return
	}

	ctx.JSON(http.StatusCreated, created)
}

// Suggest returns the ingredients that best match q, for a type-ahead
// "pick an existing ingredient" UI.
func (h IngredientHandlers) Suggest(ctx *gin.Context) {
	candidates, err := h.ingredientService.Suggest(ctx.Query("q"))
	if err != nil {
		switch err.Error() {
		case "query is required":
			ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		}
		return
	}

	ctx.JSON(http.StatusOK, candidates)
}

func (h IngredientHandlers) Update(ctx *gin.Context) {
	by, ok := respond.UserID(ctx, h.logger)
	if !ok {
		return
	}

	var ingredientDTO models.IngredientDTO
	var err error

	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid ingredient ID"})
		return
	}

	if err = ctx.ShouldBindJSON(&ingredientDTO); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Deliberately overwritten so the URL param ID wins over any id in the body.
	ingredientDTO.ID = id

	ingredientDTO, err = h.ingredientService.Update(ingredientDTO, by)
	if err != nil {
		respond.UpdateError(ctx, err, "ingredient", "ingredient already exists")
		return
	}

	ctx.JSON(http.StatusOK, ingredientDTO)
}

func (h IngredientHandlers) Delete(ctx *gin.Context) {
	by, ok := respond.UserID(ctx, h.logger)
	if !ok {
		return
	}

	var ingredientDTO models.IngredientDTO
	var err error

	ingredientDTO.ID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid ingredient ID"})
		return
	}

	err = h.ingredientService.Delete(ingredientDTO, by)
	var inUse *inuse.Error
	if errors.As(err, &inUse) {
		ctx.JSON(http.StatusConflict, gin.H{"error": inUse.Error(), "recipe_count": inUse.RecipeCount})
		return
	}
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.Status(http.StatusNoContent)
}
