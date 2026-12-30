package services

import (
	"errors"
	"strings"

	"ingredient-service/internal/services/inuse"
	"ingredient-service/internal/services/invalid"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/shopspring/decimal"
)

type UnitRepository interface {
	FindAll(pagination m.PaginationRequest) ([]m.Unit, int64, error)
	FindByIDs(ids []uuid.UUID) ([]m.Unit, error)
	FindSingle(unit m.Unit) (m.Unit, error)
	Create(unit m.Unit, by uuid.UUID) (m.Unit, error)
	Update(unit m.Unit, by uuid.UUID) (m.Unit, error)
	Delete(unit m.Unit, by uuid.UUID) error
}

// UnitUsage counts the recipes whose amounts are measured in a unit.
// Trashed recipes still count: restoring one needs its units.
type UnitUsage interface {
	CountRecipesUsingUnit(unitID uuid.UUID) (int64, error)
}

type UnitService struct {
	repo  UnitRepository
	usage UnitUsage
}

// NewUnitService builds a UnitService. usage is consulted before every
// delete so a unit still used by a recipe is kept.
func NewUnitService(unitRepo UnitRepository, usage UnitUsage) *UnitService {
	return &UnitService{
		repo:  unitRepo,
		usage: usage,
	}
}

func (s UnitService) FindAll(pagination m.PaginationRequest) (m.PaginatedResponse[m.UnitDTO], error) {
	units, total, err := s.repo.FindAll(pagination)
	if err != nil {
		return m.PaginatedResponse[m.UnitDTO]{}, errors.New("internal server error")
	}

	return m.PaginatedResponse[m.UnitDTO]{
		Data:       m.Unit{}.ConvertAllToDTO(units),
		Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
	}, nil
}

// FindByIDs returns the units with the given IDs. Unknown IDs are left out.
func (s UnitService) FindByIDs(ids []uuid.UUID) ([]m.UnitDTO, error) {
	units, err := s.repo.FindByIDs(ids)
	if err != nil {
		return nil, errors.New("internal server error")
	}

	return m.Unit{}.ConvertAllToDTO(units), nil
}

func (s UnitService) FindSingle(unitDTO m.UnitDTO) (m.UnitDTO, error) {

	unit, err := s.repo.FindSingle(unitDTO.ConvertFromDTO())
	if err != nil {
		switch err.Error() {
		case "not found":
			return m.UnitDTO{}, err
		default:
			return m.UnitDTO{}, errors.New("internal server error")
		}
	}

	return unit.ConvertToDTO(), nil
}

// Create adds a unit on behalf of user by.
func (s UnitService) Create(unitDTO m.UnitDTO, by uuid.UUID) (m.UnitDTO, error) {
	var unit m.Unit

	if unitDTO.ID != uuid.Nil {
		return m.UnitDTO{}, errors.New("existing id on new element is not allowed")
	}

	if unitDTO.FullName == "" {
		return m.UnitDTO{}, errors.New("name is empty")
	}

	found, err := s.FindSingle(unitDTO)
	if err == nil || found.ID != uuid.Nil {
		return m.UnitDTO{}, errors.New("unit already exists")
	}

	unit, err = s.repo.Create(unitDTO.ConvertFromDTO(), by)
	if err != nil {
		return m.UnitDTO{}, err
	}

	return unit.ConvertToDTO(), nil
}

// maxToBase is what the numeric(16,6) column can hold.
var maxToBase = decimal.New(1, 10)

// Update replaces a unit on behalf of user by. It returns invalid.Error for values that cannot be
// stored and "duplicate" when the name or abbreviation is taken.
func (s UnitService) Update(unitDTO m.UnitDTO, by uuid.UUID) (m.UnitDTO, error) {
	existing, err := s.repo.FindSingle(unitDTO.ConvertFromDTO())
	if err != nil {
		if err.Error() == "not found" {
			return m.UnitDTO{}, err
		}
		return m.UnitDTO{}, errors.New("internal server error")
	}

	existing.FullName = strings.TrimSpace(unitDTO.FullName)
	existing.ShortName = strings.TrimSpace(unitDTO.ShortName)
	existing.Dimension = unitDTO.Dimension
	existing.ToBase = unitDTO.ToBase

	switch {
	case existing.FullName == "" || existing.ShortName == "":
		return m.UnitDTO{}, invalid.Error("name or abbreviation is empty")
	case !existing.Dimension.Valid():
		return m.UnitDTO{}, invalid.Error("dimension must be mass, volume or count")
	case !existing.ToBase.IsPositive() || existing.ToBase.GreaterThanOrEqual(maxToBase):
		return m.UnitDTO{}, invalid.Error("to_base must be above 0 and below 10000000000")
	}

	updated, err := s.repo.Update(existing, by)
	if err != nil {
		if err.Error() == "duplicate" {
			return m.UnitDTO{}, err
		}
		return m.UnitDTO{}, errors.New("internal server error")
	}

	return updated.ConvertToDTO(), nil
}

// Delete removes a unit from the catalog on behalf of user by. It returns *inuse.Error
// (mapped to 409 by the handler) when any recipe still uses it. See
// IngredientService.Delete for the check-then-delete caveat.
func (s UnitService) Delete(unitDTO m.UnitDTO, by uuid.UUID) error {

	_, err := s.FindSingle(unitDTO)
	if err != nil {
		return errors.New("unit does not exist. nothing to delete")
	}

	count, err := s.usage.CountRecipesUsingUnit(unitDTO.ID)
	if err != nil {
		return errors.New("internal server error")
	}
	if count > 0 {
		return &inuse.Error{Entity: "unit", RecipeCount: count}
	}

	err = s.repo.Delete(unitDTO.ConvertFromDTO(), by)
	if err != nil {
		return err
	}

	return nil
}
