// Package handlers serves the allergens of ingredients and recipes.
package handlers

import (
	"context"
	"errors"
	"net/http"

	"ingredient-service/internal/handlers/respond"
	"ingredient-service/internal/services/invalid"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

// AllergenService reads and records allergens.
type AllergenService interface {
	Find(ingredientID uuid.UUID) (m.IngredientAllergensDTO, error)
	Update(ingredientID uuid.UUID, dto m.IngredientAllergensDTO, by uuid.UUID) (m.IngredientAllergensDTO, error)
	ForRecipes(recipeIDs []uuid.UUID) ([]m.RecipeAllergensDTO, error)
	FindRecipesWithout(requester *oidc.Principal, allergens []m.Allergen, includeUnknown bool) (m.AllergenSearchResultDTO, error)
}

// ReadableFilter keeps the recipes that a user may read.
type ReadableFilter interface {
	FilterReadable(ctx context.Context, principal *oidc.Principal, recipeIDs []uuid.UUID) ([]uuid.UUID, error)
}

// AllergenHandlers serves allergens.
type AllergenHandlers struct {
	service  AllergenService
	readable ReadableFilter
	logger   m.LoggerInterface
}

// NewAllergenHandlers builds AllergenHandlers.
func NewAllergenHandlers(service AllergenService, readable ReadableFilter, logger m.LoggerInterface) *AllergenHandlers {
	return &AllergenHandlers{service: service, readable: readable, logger: logger}
}

// Get serves GET /ingredient/:id/allergens: all allergens with their state.
func (h *AllergenHandlers) Get(ctx *gin.Context) {
	id, ok := ingredientID(ctx)
	if !ok {
		return
	}
	allergens, err := h.service.Find(id)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, allergens)
}

// Update serves PUT /ingredient/:id/allergens, for admins only. Allergens that
// are left out keep their state.
func (h *AllergenHandlers) Update(ctx *gin.Context) {
	id, ok := ingredientID(ctx)
	if !ok {
		return
	}
	by, ok := respond.UserID(ctx, h.logger)
	if !ok {
		return
	}
	var body m.IngredientAllergensDTO
	if err := ctx.ShouldBindJSON(&body); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "unexpected JSON input"})
		return
	}
	allergens, err := h.service.Update(id, body, by)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, allergens)
}

// ForRecipes serves GET /amount/allergens?ids=a,b,c: the allergens of recipes.
// Those that the caller cannot read are left out.
func (h *AllergenHandlers) ForRecipes(ctx *gin.Context) {
	principal, ok := requester(ctx)
	if !ok {
		return
	}
	ids, given, err := hh.ParseIDList(ctx, "ids", hh.MaxBatchIDs)
	if err == nil && !given {
		err = errors.New("ids is required")
	}
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	readable, err := h.readable.FilterReadable(ctx.Request.Context(), principal, ids)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	allergens, err := h.service.ForRecipes(readable)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, m.SinglePage(allergens))
}

// Search serves GET /amount/allergens/search?without=gluten,milk&include_unknown=:
// the IDs of the readable recipes without these allergens, newest first.
func (h *AllergenHandlers) Search(ctx *gin.Context) {
	principal, ok := requester(ctx)
	if !ok {
		return
	}
	filter, err := hh.ParseAllergenFilter(ctx)
	if err == nil && len(filter.Without) == 0 {
		err = errors.New("without is required")
	}
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	found, err := h.service.FindRecipesWithout(principal, filter.Without, filter.IncludeUnknown)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, found)
}

func (h *AllergenHandlers) fail(ctx *gin.Context, err error) {
	var invalidErr invalid.Error
	switch {
	case errors.As(err, &invalidErr):
		ctx.JSON(http.StatusBadRequest, gin.H{"error": invalidErr.Error()})
	case err.Error() == "not found":
		ctx.JSON(http.StatusNotFound, gin.H{"error": "no ingredient found"})
	default:
		hh.LogWithRequestID(ctx.Request.Context(), h.logger).Errorf("allergens: %v", err)
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
	}
}

func ingredientID(ctx *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid ingredient ID"})
		return uuid.Nil, false
	}
	return id, true
}

func requester(ctx *gin.Context) (*oidc.Principal, bool) {
	principal, ok := oidc.PrincipalFromContext(ctx)
	if !ok {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated principal"})
	}
	return principal, ok
}
