package handlers

import (
	"errors"
	"ingredient-service/internal/services/inuse"
	"ingredient-service/internal/services/invalid"
	"net/http"

	m "github.com/ihulsbus/cookbook/shared/models"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/ihulsbus/cookbook/shared/models"
)

type UnitService interface {
	FindAll(pagination models.PaginationRequest) (models.PaginatedResponse[models.UnitDTO], error)
	FindByIDs(ids []uuid.UUID) ([]models.UnitDTO, error)
	FindSingle(unitDTO models.UnitDTO) (models.UnitDTO, error)
	Create(unitDTO models.UnitDTO) (models.UnitDTO, error)
	Update(unitDTO models.UnitDTO) (models.UnitDTO, error)
	Delete(unitDTO models.UnitDTO) error
}

type UnitHandlers struct {
	unitService UnitService
	logger      m.LoggerInterface
}

func NewUnitHandlers(units UnitService, logger m.LoggerInterface) *UnitHandlers {
	return &UnitHandlers{
		unitService: units,
		logger:      logger,
	}
}

// GetAll serves GET /unit: a page of the catalog, or with ?ids=a,b,c exactly
// those units, unpaged. Unknown IDs are left out.
func (h UnitHandlers) GetAll(ctx *gin.Context) {
	ids, isBatch, err := hh.ParseIDList(ctx, "ids", hh.MaxBatchIDs)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if isBatch {
		units, err := h.unitService.FindByIDs(ids)
		if err != nil {
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		ctx.JSON(http.StatusOK, models.SinglePage(units))
		return
	}

	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	unitDTO, err := h.unitService.FindAll(pagination)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, unitDTO)
}

func (h UnitHandlers) GetSingle(ctx *gin.Context) {
	var unitDTO models.UnitDTO
	var err error

	unitDTO.ID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid unit ID"})
		return
	}

	unitDTO, err = h.unitService.FindSingle(unitDTO)
	if err != nil {
		switch err.Error() {
		case "not found":
			ctx.JSON(http.StatusNotFound, gin.H{"error": "no unit found"})
			return
		default:
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	ctx.JSON(http.StatusOK, unitDTO)
}

func (h UnitHandlers) Create(ctx *gin.Context) {
	var unitDTO models.UnitDTO
	var err error

	if err = ctx.ShouldBindJSON(&unitDTO); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "unexpected JSON input"})
		return
	}

	unitDTO, err = h.unitService.Create(unitDTO)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusCreated, unitDTO)
}

func (h UnitHandlers) Update(ctx *gin.Context) {
	var unitDTO models.UnitDTO
	var err error

	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid unit ID"})
		return
	}

	if err = ctx.ShouldBindJSON(&unitDTO); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Deliberately overwritten so the URL param ID wins over any id in the body.
	unitDTO.ID = id

	unitDTO, err = h.unitService.Update(unitDTO)
	var invalidErr invalid.Error
	switch {
	case err == nil:
	case errors.As(err, &invalidErr):
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	case err.Error() == "not found":
		ctx.JSON(http.StatusNotFound, gin.H{"error": "no unit found"})
		return
	case err.Error() == "duplicate":
		ctx.JSON(http.StatusConflict, gin.H{"error": "a unit with this name or abbreviation already exists"})
		return
	default:
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, unitDTO)
}

func (h UnitHandlers) Delete(ctx *gin.Context) {
	var unitDTO models.UnitDTO
	var err error

	unitDTO.ID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid unit ID"})
		return
	}

	err = h.unitService.Delete(unitDTO)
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
