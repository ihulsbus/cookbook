package handlers

import (
	m "github.com/ihulsbus/cookbook/shared/models"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

type SearchService interface {
	GetAllRecipeMetadata(requester *oidc.Principal) (*[]models.MetadataSearchResultDTO, error)
	SearchMetadata(request models.MetadataSearchRequestDTO, requester *oidc.Principal) ([]models.MetadataSearchResultDTO, error)
}

type SearchHandlers struct {
	searchService SearchService
	logger        m.LoggerInterface
}

func NewSearchHandlers(searchs SearchService, logger m.LoggerInterface) *SearchHandlers {
	return &SearchHandlers{
		searchService: searchs,
		logger:        logger,
	}
}

// principal extracts the caller (set by oidc.Module.RequireAuth)
// so results can be filtered to recipes they may read; without this, results
// would leak the existence of private recipes to any authenticated caller.
func (h *SearchHandlers) principal(ctx *gin.Context) (*oidc.Principal, bool) {
	principal, ok := oidc.PrincipalFromContext(ctx)
	if !ok {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated principal"})
		return nil, false
	}

	if _, err := uuid.Parse(principal.UserID); err != nil {
		hh.LogWithRequestID(ctx.Request.Context(), h.logger).Errorf("principal sub %q is not a UUID: %s", principal.UserID, err.Error())
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "invalid principal"})
		return nil, false
	}

	return principal, true
}

func (h *SearchHandlers) GetAllMetadata(ctx *gin.Context) {
	requester, ok := h.principal(ctx)
	if !ok {
		return
	}

	MetadataDTO, err := h.searchService.GetAllRecipeMetadata(requester)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, MetadataDTO)
}

func (h *SearchHandlers) SearchMetadata(ctx *gin.Context) {
	requester, ok := h.principal(ctx)
	if !ok {
		return
	}

	var searchRequestDTO models.MetadataSearchRequestDTO
	var err error

	if err = ctx.ShouldBindJSON(&searchRequestDTO); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	searchResultDTO, err := h.searchService.SearchMetadata(searchRequestDTO, requester)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, searchResultDTO)
}
