package services

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
)

var (
	findAllTag m.Tag = m.Tag{
		ID:   uuid.New(),
		Name: "tag",
	}
	tag m.Tag = m.Tag{
		ID:   uuid.New(),
		Name: "tag",
	}
)

type TagRepositoryMock struct{}

func (*TagRepositoryMock) FindAll(pagination m.PaginationRequest) ([]m.Tag, int64, error) {
	switch findAllTag.Name {
	case "findall":
		var tags []m.Tag
		tags = append(tags, findAllTag)
		return tags, 1, nil
	default:
		return nil, 0, errors.New("error")
	}
}

func (*TagRepositoryMock) CountRecipes(ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	if ids[0] != findAllTag.ID {
		return nil, errors.New("error")
	}
	return map[uuid.UUID]int64{findAllTag.ID: 3}, nil
}

func (*TagRepositoryMock) FindByName(name string) (m.Tag, error) {
	if name == "taken" {
		return tag, nil
	}
	return m.Tag{}, errors.New("error")
}

func (*TagRepositoryMock) FindSingle(tag m.Tag) (m.Tag, error) {
	switch tag.Name {
	case "find":
		return tag, nil
	case "not found":
		return m.Tag{}, errors.New("not found")
	default:
		return m.Tag{}, errors.New("error")
	}
}

func (*TagRepositoryMock) Create(tag m.Tag) (m.Tag, error) {
	switch tag.Name {
	case "taken", "taken and gone":
		return m.Tag{}, errors.New("duplicate")
	case "missing":
		return m.Tag{}, errors.New("not found")
	case "create":
		return tag, nil
	default:
		return m.Tag{}, errors.New("error")
	}
}

func (*TagRepositoryMock) Update(tag m.Tag) (m.Tag, error) {
	switch tag.Name {
	case "taken", "taken and gone":
		return m.Tag{}, errors.New("duplicate")
	case "missing":
		return m.Tag{}, errors.New("not found")
	case "update":
		return tag, nil
	default:
		return m.Tag{}, errors.New("error")
	}
}

func (*TagRepositoryMock) Delete(tag m.Tag) error {
	switch tag.Name {
	case "delete":
		return nil
	default:
		return errors.New("error")
	}
}

func TestTagFindAll_OK(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})
	findAllTag.Name = "findall"

	result, err := s.FindAll(m.NormalizePagination(1, 25), false)

	assert.NoError(t, err)
	assert.IsType(t, m.PaginatedResponse[m.TagDTO]{}, result)
	assert.Len(t, result.Data, 1)
}

func TestTagFindAll_Err(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})
	findAllTag.Name = "fail"

	result, err := s.FindAll(m.NormalizePagination(1, 25), false)

	assert.Error(t, err)
	assert.Equal(t, m.PaginatedResponse[m.TagDTO]{}, result)
	assert.EqualError(t, err, "internal server error")
}

func TestTagFindSingle_OK(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "find",
	}
	result, err := s.FindSingle(tagDTO)

	assert.NoError(t, err)
	assert.IsType(t, m.TagDTO{}, result)
	assert.Equal(t, "find", result.Name)
	assert.Equal(t, tag.ID, result.ID)
}

func TestTagFindSingle_Err(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "error",
	}
	result, err := s.FindSingle(tagDTO)

	assert.Error(t, err)
	assert.IsType(t, m.TagDTO{}, result)
	assert.EqualError(t, err, "internal server error")
}

func TestTagFindSingle_NotFound(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "not found",
	}
	result, err := s.FindSingle(tagDTO)

	assert.Error(t, err)
	assert.IsType(t, m.TagDTO{}, result)
	assert.EqualError(t, err, "not found")
}

func TestTagCreate_OK(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		Name: "create",
	}
	result, err := s.Create(tagDTO)

	assert.NoError(t, err)
	assert.IsType(t, m.TagDTO{}, result)
}

func TestTagCreate_IDErr(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "create",
	}
	result, err := s.Create(tagDTO)

	assert.Error(t, err)
	assert.IsType(t, m.TagDTO{}, result)
	assert.EqualError(t, err, "existing id on new element is not allowed")
}

func TestTagCreate_NoNameErr(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		Name: "",
	}
	result, err := s.Create(tagDTO)

	assert.Error(t, err)
	assert.IsType(t, m.TagDTO{}, result)
	assert.EqualError(t, err, "name is empty")
}

func TestTagCreate_CreateErr(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		Name: "error",
	}
	result, err := s.Create(tagDTO)

	assert.Error(t, err)
	assert.IsType(t, m.TagDTO{}, result)
	assert.EqualError(t, err, "internal server error")
}

func TestTagUpdate_OK(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "update",
	}
	result, err := s.Update(tagDTO)

	assert.NoError(t, err)
	assert.IsType(t, m.TagDTO{}, result)
}

func TestTagUpdate_NoNameErr(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "",
	}
	result, err := s.Update(tagDTO)

	assert.Error(t, err)
	assert.IsType(t, m.TagDTO{}, result)
	assert.EqualError(t, err, "name is empty")
}

func TestTagUpdate_UpdateErr(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "error",
	}
	result, err := s.Update(tagDTO)

	assert.Error(t, err)
	assert.IsType(t, m.TagDTO{}, result)
	assert.EqualError(t, err, "internal server error")
}

func TestTagDelete_OK(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "delete",
	}
	err := s.Delete(tagDTO)

	assert.NoError(t, err)
}

func TestTagDelete_DeleteErr(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})

	tagDTO := m.TagDTO{
		ID:   tag.ID,
		Name: "error",
	}
	err := s.Delete(tagDTO)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestTagFindAll_RecipeCounts(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})
	findAllTag.Name = "findall"

	without, err := s.FindAll(m.NormalizePagination(1, 25), false)
	assert.NoError(t, err)
	assert.Nil(t, without.Data[0].RecipeCount)

	with, err := s.FindAll(m.NormalizePagination(1, 25), true)
	assert.NoError(t, err)
	assert.Equal(t, int64(3), *with.Data[0].RecipeCount)
}

func TestTagSave_Name(t *testing.T) {
	s := NewTagService(&TagRepositoryMock{})
	longest := strings.Repeat("é", 100)

	tests := []struct {
		name, tagName string
		want          error
	}{
		{"blank", " \t ", InvalidError("name is empty")},
		{"too long", longest + "e", InvalidError("name must not be longer than 100 characters")},
		{"longest", longest, errors.New("internal server error")}, // reaches the mock
		{"taken", "  taken ", &ConflictError{Existing: tag.ConvertToDTO()}},
		{"taken, but gone by now", "taken  and gone", errors.New("internal server error")},
		{"missing", "missing", errors.New("not found")},
	}
	for _, tt := range tests {
		for operation, save := range map[string]func(m.TagDTO) (m.TagDTO, error){"create": s.Create, "update": s.Update} {
			t.Run(tt.name+" "+operation, func(t *testing.T) {
				_, err := save(m.TagDTO{Name: tt.tagName})
				assert.Equal(t, tt.want, err)
			})
		}
	}
}
