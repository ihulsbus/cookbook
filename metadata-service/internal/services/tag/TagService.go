package services

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
)

type TagRepository interface {
	FindAll(pagination m.PaginationRequest) ([]m.Tag, int64, error)
	CountRecipes(ids []uuid.UUID) (map[uuid.UUID]int64, error)
	FindSingle(tag m.Tag) (m.Tag, error)
	FindByName(name string) (m.Tag, error)
	Create(tag m.Tag) (m.Tag, error)
	Update(tag m.Tag) (m.Tag, error)
	Delete(tag m.Tag) error
}

// maxNameLength is in characters, and what the column can hold.
const maxNameLength = 100

// InvalidError says what is wrong with a tag that cannot be saved.
type InvalidError string

// Error implements the error interface.
func (e InvalidError) Error() string { return string(e) }

// ConflictError reports that the name is taken by Existing.
type ConflictError struct{ Existing m.TagDTO }

// Error implements the error interface.
func (e *ConflictError) Error() string { return "tag already exists" }

type TagService struct {
	repo TagRepository
}

func NewTagService(tagRepo TagRepository) *TagService {
	return &TagService{
		repo: tagRepo,
	}
}

// FindAll returns a page of the tags. withRecipeCounts adds the number of recipes
// per tag, which includes private ones and is therefore for admins only.
func (s TagService) FindAll(pagination m.PaginationRequest, withRecipeCounts bool) (m.PaginatedResponse[m.TagDTO], error) {
	tags, total, err := s.repo.FindAll(pagination)
	if err != nil {
		return m.PaginatedResponse[m.TagDTO]{}, errors.New("internal server error")
	}

	data := m.Tag{}.ConvertAllToDTO(tags)
	if withRecipeCounts && len(data) > 0 {
		ids := make([]uuid.UUID, len(data))
		for i, tag := range data {
			ids[i] = tag.ID
		}
		counts, err := s.repo.CountRecipes(ids)
		if err != nil {
			return m.PaginatedResponse[m.TagDTO]{}, errors.New("internal server error")
		}
		for i := range data {
			count := counts[data[i].ID]
			data[i].RecipeCount = &count
		}
	}

	return m.PaginatedResponse[m.TagDTO]{
		Data:       data,
		Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
	}, nil
}

func (s TagService) FindSingle(tagDTO m.TagDTO) (m.TagDTO, error) {

	tag, err := s.repo.FindSingle(tagDTO.ConvertFromDTO())
	if err != nil {
		switch err.Error() {
		case "not found":
			return m.TagDTO{}, err
		default:
			return m.TagDTO{}, errors.New("internal server error")
		}
	}

	return tag.ConvertToDTO(), nil
}

// Create adds a tag, which any user may do. It returns InvalidError for a name
// that cannot be stored, and *ConflictError when a tag with that name exists.
func (s TagService) Create(tagDTO m.TagDTO) (m.TagDTO, error) {
	if tagDTO.ID != uuid.Nil {
		return m.TagDTO{}, InvalidError("existing id on new element is not allowed")
	}
	return s.save(tagDTO, s.repo.Create)
}

// Update renames a tag. It returns InvalidError for a name that cannot be
// stored, *ConflictError when another tag has that name, and "not found".
func (s TagService) Update(tagDTO m.TagDTO) (m.TagDTO, error) {
	return s.save(tagDTO, s.repo.Update)
}

func (s TagService) save(tagDTO m.TagDTO, store func(m.Tag) (m.Tag, error)) (m.TagDTO, error) {
	tag := tagDTO.ConvertFromDTO()
	tag.Name = strings.Join(strings.Fields(tag.Name), " ")
	if tag.Name == "" {
		return m.TagDTO{}, InvalidError("name is empty")
	}
	if utf8.RuneCountInString(tag.Name) > maxNameLength {
		return m.TagDTO{}, InvalidError("name must not be longer than 100 characters")
	}

	saved, err := store(tag)
	if err == nil {
		return saved.ConvertToDTO(), nil
	}
	switch err.Error() {
	case "not found":
		return m.TagDTO{}, err
	case "duplicate":
		existing, err := s.repo.FindByName(tag.Name)
		if err != nil {
			return m.TagDTO{}, errors.New("internal server error")
		}
		return m.TagDTO{}, &ConflictError{Existing: existing.ConvertToDTO()}
	default:
		return m.TagDTO{}, errors.New("internal server error")
	}
}

func (s TagService) Delete(tagDTO m.TagDTO) error {

	err := s.repo.Delete(tagDTO.ConvertFromDTO())
	if err != nil {
		return err
	}

	return nil
}
