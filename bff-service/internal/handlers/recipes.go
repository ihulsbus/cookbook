// Package handlers exposes the aggregated endpoints over HTTP.
package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"bff-service/internal/clients"
	"bff-service/internal/services"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

const (
	maxSearchLength = 200
	maxBodyBytes    = 1 << 20
)

// RecipeReader builds the aggregated read models.
type RecipeReader interface {
	Recipe(ctx context.Context, id uuid.UUID) (services.FullRecipe, error)
	Browse(ctx context.Context, callerID uuid.UUID, query services.BrowseQuery) (services.CardPage, error)
}

// RecipeSaver writes whole recipes.
type RecipeSaver interface {
	Create(ctx context.Context, input services.RecipeInput) (services.SaveResult, error)
	Update(ctx context.Context, id uuid.UUID, input services.RecipeInput) (services.SaveResult, error)
}

// RecipeHandlers serves the recipes in /api/v2/bff.
type RecipeHandlers struct {
	reader RecipeReader
	saver  RecipeSaver
	logger m.LoggerInterface
}

// NewRecipeHandlers builds a RecipeHandlers.
func NewRecipeHandlers(reader RecipeReader, saver RecipeSaver, logger m.LoggerInterface) *RecipeHandlers {
	return &RecipeHandlers{reader: reader, saver: saver, logger: logger}
}

// Get serves GET /recipe/:id: a recipe with its ingredients, instructions,
// metadata and images.
func (h *RecipeHandlers) Get(ctx *gin.Context) {
	id, ok := recipeID(ctx)
	if !ok {
		return
	}

	recipe, err := h.reader.Recipe(ctx.Request.Context(), id)
	if err != nil {
		fail(ctx, h.logger, err)
		return
	}

	ctx.JSON(http.StatusOK, recipe)
}

// Browse serves GET /recipes?page=&limit=&scope=&q=&category=&tag=&without=&include_unknown=.
func (h *RecipeHandlers) Browse(ctx *gin.Context) {
	principal, ok := oidc.PrincipalFromContext(ctx)
	if !ok {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated principal"})
		return
	}
	callerID, err := uuid.Parse(principal.UserID)
	if err != nil {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "invalid principal"})
		return
	}

	query, err := browseQuery(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	page, err := h.reader.Browse(ctx.Request.Context(), callerID, query)
	if err != nil {
		fail(ctx, h.logger, err)
		return
	}

	ctx.JSON(http.StatusOK, page)
}

// Create serves POST /recipe: stores a whole recipe, or nothing.
func (h *RecipeHandlers) Create(ctx *gin.Context) {
	input, ok := recipeInput(ctx)
	if !ok {
		return
	}

	result, err := h.saver.Create(ctx.Request.Context(), input)
	if err != nil {
		fail(ctx, h.logger, err)
		return
	}

	ctx.JSON(http.StatusCreated, result)
}

// Update serves PUT /recipe/:id: replaces the parts present in the body.
func (h *RecipeHandlers) Update(ctx *gin.Context) {
	id, ok := recipeID(ctx)
	if !ok {
		return
	}
	input, ok := recipeInput(ctx)
	if !ok {
		return
	}

	result, err := h.saver.Update(ctx.Request.Context(), id, input)
	if err != nil {
		fail(ctx, h.logger, err)
		return
	}

	ctx.JSON(http.StatusOK, result)
}

// fail maps err to a response. A refusal by a downstream service keeps its
// status and text; every other failure is a 502 without internals.
func fail(ctx *gin.Context, logger m.LoggerInterface, err error) {
	var (
		validation *services.ValidationError
		save       *services.SaveError
		downstream *clients.Error
	)

	switch {
	case errors.As(err, &validation):
		ctx.JSON(http.StatusBadRequest, gin.H{"error": validation.Message})
	case errors.As(err, &save):
		ctx.JSON(http.StatusBadGateway, save.Result)
	case errors.As(err, &downstream) && downstream.IsClientError():
		ctx.JSON(downstream.StatusCode, gin.H{"error": downstream.Message})
	default:
		hh.LogWithRequestID(ctx.Request.Context(), logger).Errorf("%s %s failed: %v", ctx.Request.Method, ctx.FullPath(), err)
		ctx.JSON(http.StatusBadGateway, gin.H{"error": services.ErrUpstream.Error()})
	}
}

func recipeID(ctx *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid recipe ID"})
		return uuid.Nil, false
	}
	return id, true
}

func recipeInput(ctx *gin.Context) (services.RecipeInput, bool) {
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, maxBodyBytes)

	var input services.RecipeInput
	if err := ctx.ShouldBindJSON(&input); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			ctx.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body is too large"})
			return input, false
		}
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return input, false
	}
	return input, true
}

func browseQuery(ctx *gin.Context) (services.BrowseQuery, error) {
	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		return services.BrowseQuery{}, err
	}

	query := services.BrowseQuery{
		Pagination: pagination,
		Scope:      m.RecipeListScope(ctx.Query("scope")),
		Search:     strings.TrimSpace(ctx.Query("q")),
	}

	switch query.Scope {
	case "", m.ScopeAll, m.ScopeMine, m.ScopeShared, m.ScopePublic:
	default:
		// Trashed recipes have no cards: the other services hide their parts.
		return services.BrowseQuery{}, errors.New("scope must be one of: all, mine, shared, public")
	}
	if utf8.RuneCountInString(query.Search) > maxSearchLength {
		return services.BrowseQuery{}, errors.New("q is too long")
	}
	if query.Category, err = optionalID(ctx, "category"); err != nil {
		return services.BrowseQuery{}, err
	}
	if query.Tag, err = optionalID(ctx, "tag"); err != nil {
		return services.BrowseQuery{}, err
	}
	if query.Allergens, err = hh.ParseAllergenFilter(ctx); err != nil {
		return services.BrowseQuery{}, err
	}

	return query, nil
}

// optionalID parses query parameter param, yielding uuid.Nil when it is
// absent or empty.
func optionalID(ctx *gin.Context, param string) (uuid.UUID, error) {
	raw := ctx.Query(param)
	if raw == "" {
		return uuid.Nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, errors.New(param + " must be a valid ID")
	}
	return id, nil
}
