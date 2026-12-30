package services

import (
	"errors"
	"ingredient-service/internal/services/invalid"
	"testing"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

var (
	findAllUnit m.Unit = m.Unit{
		ID:        uuid.New(),
		FullName:  "unit",
		ShortName: "u",
	}
	unit m.Unit = m.Unit{
		ID:        uuid.New(),
		FullName:  "unit",
		ShortName: "u",
	}
)

type UnitRepositoryMock struct{}

func (UnitRepositoryMock) FindAll(pagination m.PaginationRequest) ([]m.Unit, int64, error) {
	switch findAllUnit.FullName {
	case "findall":
		return []m.Unit{unit}, 1, nil
	case "notfound":
		return nil, 0, errors.New("not found")
	default:
		return nil, 0, errors.New("error")
	}
}

func (UnitRepositoryMock) FindSingle(unitInput m.Unit) (m.Unit, error) {
	switch unitInput.FullName {
	case "find":
		return unit, nil
	case "update":
		return unit, nil
	case "updateerror":
		return unit, nil
	case "delete":
		return unit, nil
	case "deleteerror":
		return unit, nil
	case "":
		return unit, nil
	case "notfound":
		return m.Unit{}, errors.New("not found")
	default:
		return m.Unit{}, errors.New("error")
	}
}

func (UnitRepositoryMock) Create(unitInput m.Unit, by uuid.UUID) (m.Unit, error) {
	switch unitInput.FullName {
	case "create":
		return unit, nil
	default:
		return m.Unit{}, errors.New("error")
	}
}

func (UnitRepositoryMock) Update(unitInput m.Unit, by uuid.UUID) (m.Unit, error) {
	switch unitInput.FullName {
	case "update":
		return unit, nil
	case "unit":
		return unit, nil
	case "find":
		return m.Unit{}, errors.New("duplicate")
	default:
		return m.Unit{}, errors.New("error")
	}
}

func (UnitRepositoryMock) Delete(unitInput m.Unit, by uuid.UUID) error {
	switch unitInput.FullName {
	case "delete":
		return nil
	default:
		return errors.New("error")
	}
}

func TestUnitFindAll_OK(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	findAllUnit.FullName = "findall"

	result, err := s.FindAll(m.NormalizePagination(1, 25))

	assert.NoError(t, err)
	assert.IsType(t, m.PaginatedResponse[m.UnitDTO]{}, result)
	assert.Len(t, result.Data, 1)
	assert.Equal(t, "unit", result.Data[0].FullName)
}

func TestUnitFindAll_Err(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	findAllUnit.FullName = "error"

	result, err := s.FindAll(m.NormalizePagination(1, 25))

	assert.Error(t, err)
	assert.Equal(t, m.PaginatedResponse[m.UnitDTO]{}, result)
	assert.EqualError(t, err, "internal server error")
}

func TestUnitFindAll_NotFound(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	findAllUnit.FullName = "notfound"

	result, err := s.FindAll(m.NormalizePagination(1, 25))

	assert.Error(t, err)
	assert.Equal(t, m.PaginatedResponse[m.UnitDTO]{}, result)
	assert.EqualError(t, err, "internal server error")
}

func TestUnitFindSingle_OK(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "find",
	}
	result, err := s.FindSingle(unitDTO)

	assert.NoError(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.Equal(t, "unit", result.FullName)
	assert.Equal(t, unit.ID, result.ID)
}

func TestUnitFindSingle_FindErr(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "error",
	}
	result, err := s.FindSingle(unitDTO)

	assert.Error(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.EqualError(t, err, "internal server error")
}

func TestUnitFindSingle_NotFoundErr(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "notfound",
	}
	result, err := s.FindSingle(unitDTO)

	assert.Error(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.EqualError(t, err, "not found")
}

func TestUnitCreate_OK(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		FullName: "create",
	}
	result, err := s.Create(unitDTO, uuid.New())

	assert.NoError(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.Equal(t, "unit", result.FullName)
}

func TestUnitCreate_IDErr(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "create",
	}
	result, err := s.Create(unitDTO, uuid.New())

	assert.Error(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.EqualError(t, err, "existing id on new element is not allowed")
}

func TestUnitCreate_ExistsErr(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		FullName: "find",
	}
	result, err := s.Create(unitDTO, uuid.New())

	assert.Error(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.EqualError(t, err, "unit already exists")
}

func TestUnitCreate_Err(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		FullName: "error",
	}
	result, err := s.Create(unitDTO, uuid.New())

	assert.Error(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.EqualError(t, err, "error")
}

func TestUnitCreate_NoName(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		FullName: "",
	}
	result, err := s.Create(unitDTO, uuid.New())

	assert.Error(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.EqualError(t, err, "name is empty")
}

func TestUnitUpdate_Ok(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "update", ShortName: "u", Dimension: m.DimensionMass, ToBase: decimal.NewFromInt(1),
	}
	result, err := s.Update(unitDTO, uuid.New())

	assert.NoError(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.Equal(t, result.FullName, "unit")
}

func TestUnitUpdate_NotFoundErr(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "notfound",
	}
	result, err := s.Update(unitDTO, uuid.New())

	assert.Error(t, err)
	assert.IsType(t, m.UnitDTO{}, result)
	assert.EqualError(t, err, "not found")
}

func TestUnitUpdate_Err(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "updateerror", ShortName: "u", Dimension: m.DimensionMass, ToBase: decimal.NewFromInt(1),
	}
	result, err := s.Update(unitDTO, uuid.New())

	assert.Error(t, err)
	assert.EqualError(t, err, "internal server error")
	assert.IsType(t, m.UnitDTO{}, result)
}

func TestUnitUpdate_Refused(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})
	valid := m.UnitDTO{ID: unit.ID, FullName: "find", ShortName: "u", Dimension: m.DimensionMass, ToBase: decimal.NewFromInt(1)}

	for name, change := range map[string]func(*m.UnitDTO){
		"no abbreviation":   func(u *m.UnitDTO) { u.ShortName = " " },
		"unknown dimension": func(u *m.UnitDTO) { u.Dimension = "length" },
		"no factor":         func(u *m.UnitDTO) { u.ToBase = decimal.Zero },
		"huge factor":       func(u *m.UnitDTO) { u.ToBase = maxToBase },
	} {
		changed := valid
		change(&changed)
		_, err := s.Update(changed, uuid.New())

		var invalidErr invalid.Error
		assert.ErrorAs(t, err, &invalidErr, name)
	}

	_, err := s.Update(valid, uuid.New())
	assert.EqualError(t, err, "duplicate")
}

func TestUnitDelete_Ok(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "delete",
	}
	err := s.Delete(unitDTO, uuid.New())

	assert.NoError(t, err)
}

func TestUnitDelete_NotFoundErr(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "notfound",
	}
	err := s.Delete(unitDTO, uuid.New())

	assert.Error(t, err)
	assert.EqualError(t, err, "unit does not exist. nothing to delete")
}

func TestUnitDelete_Err(t *testing.T) {
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})

	unitDTO := m.UnitDTO{
		ID:       unit.ID,
		FullName: "deleteerror",
	}
	err := s.Delete(unitDTO, uuid.New())

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func (UnitRepositoryMock) FindByIDs(ids []uuid.UUID) ([]m.Unit, error) {
	if len(ids) == 0 {
		return nil, errors.New("db down")
	}
	return []m.Unit{{ID: ids[0], FullName: "gram", ShortName: "g"}}, nil
}

func TestUnitFindByIDs(t *testing.T) {
	t.Parallel()
	s := NewUnitService(&UnitRepositoryMock{}, usageStub{})
	id := uuid.New()

	got, err := s.FindByIDs([]uuid.UUID{id})
	assert.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, id, got[0].ID)
	assert.Equal(t, "gram", got[0].FullName)

	_, err = s.FindByIDs(nil)
	assert.EqualError(t, err, "internal server error")
}
