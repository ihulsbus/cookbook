package services

import (
	"errors"
	"strings"
	"unicode/utf8"

	"metadata-service/internal/named"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// NamedReader reads the entries of one kind.
type NamedReader interface {
	FindAll(pagination m.PaginationRequest) ([]named.Entry, int64, error)
	CountRecipes(ids []uuid.UUID) (map[uuid.UUID]int64, error)
	FindSingle(id uuid.UUID) (named.Entry, error)
	FindByName(name string) (named.Entry, error)
}

// NamedWriter changes the entries of one kind on behalf of user by.
type NamedWriter interface {
	Create(name string, by uuid.UUID) (named.Entry, error)
	Rename(id uuid.UUID, name string, by uuid.UUID) (named.Entry, error)
	Delete(id uuid.UUID, by uuid.UUID) error
	Merge(from, into uuid.UUID, by uuid.UUID) (named.Entry, error)
}

// NamedRepository stores the entries of one kind.
type NamedRepository interface {
	NamedReader
	NamedWriter
}

// maxNameLength is in characters, and what the columns can hold.
const maxNameLength = 100

var errInternal = errors.New("internal server error")

// NamedService has the rules for the entries of one kind.
type NamedService struct {
	repo NamedRepository
	kind named.Kind
}

// NewNamedService builds a NamedService for kind.
func NewNamedService(repo NamedRepository, kind named.Kind) *NamedService {
	return &NamedService{repo: repo, kind: kind}
}

// FindAll returns a page of the entries. withRecipeCounts adds the number of
// recipes per entry, which includes private ones and is therefore for admins only.
func (s *NamedService) FindAll(pagination m.PaginationRequest, withRecipeCounts bool) (m.PaginatedResponse[m.NamedDTO], error) {
	entries, total, err := s.repo.FindAll(pagination)
	if err != nil {
		return m.PaginatedResponse[m.NamedDTO]{}, errInternal
	}

	data := make([]m.NamedDTO, len(entries))
	ids := make([]uuid.UUID, len(entries))
	for i, entry := range entries {
		data[i], ids[i] = entry.ConvertToDTO(), entry.ID
	}
	if withRecipeCounts && len(ids) > 0 {
		counts, err := s.repo.CountRecipes(ids)
		if err != nil {
			return m.PaginatedResponse[m.NamedDTO]{}, errInternal
		}
		for i := range data {
			count := counts[data[i].ID]
			data[i].RecipeCount = &count
		}
	}

	return m.PaginatedResponse[m.NamedDTO]{
		Data:       data,
		Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
	}, nil
}

// FindSingle returns the entry with id, or named.ErrNotFound.
func (s *NamedService) FindSingle(id uuid.UUID) (m.NamedDTO, error) {
	entry, err := s.repo.FindSingle(id)
	return s.result(entry, "", err)
}

// Create adds an entry. It returns named.InvalidError for a name that cannot be
// stored, and *named.ConflictError when an entry with that name exists.
func (s *NamedService) Create(entry m.NamedDTO, by uuid.UUID) (m.NamedDTO, error) {
	if entry.ID != uuid.Nil {
		return m.NamedDTO{}, named.InvalidError("existing id on new element is not allowed")
	}
	name, err := cleanName(entry.Name)
	if err != nil {
		return m.NamedDTO{}, err
	}
	created, err := s.repo.Create(name, by)
	return s.result(created, name, err)
}

// Update renames an entry. It returns named.InvalidError for a name that cannot
// be stored, *named.ConflictError when another entry has that name, and
// named.ErrNotFound.
func (s *NamedService) Update(entry m.NamedDTO, by uuid.UUID) (m.NamedDTO, error) {
	name, err := cleanName(entry.Name)
	if err != nil {
		return m.NamedDTO{}, err
	}
	renamed, err := s.repo.Rename(entry.ID, name, by)
	return s.result(renamed, name, err)
}

// Delete removes an entry; one that is already gone is fine. It returns
// *named.InUseError when recipes use it and cannot do without.
func (s *NamedService) Delete(id uuid.UUID, by uuid.UUID) error {
	err := s.repo.Delete(id, by)
	var inUse *named.InUseError
	switch {
	case err == nil, errors.Is(err, named.ErrNotFound):
		return nil
	case errors.As(err, &inUse):
		return err
	default:
		return errInternal
	}
}

// Merge gives all recipes with from the entry into instead, deletes from, and
// returns into. It returns named.InvalidError when they are the same, and
// named.ErrNotFound when either does not exist.
func (s *NamedService) Merge(from, into uuid.UUID, by uuid.UUID) (m.NamedDTO, error) {
	if from == into {
		return m.NamedDTO{}, named.InvalidError("a " + s.kind.Name + " cannot be merged into itself")
	}
	kept, err := s.repo.Merge(from, into, by)
	return s.result(kept, "", err)
}

// result turns the outcome of the repository into that of the service. name is
// the one that was to be saved, if any.
func (s *NamedService) result(entry named.Entry, name string, err error) (m.NamedDTO, error) {
	switch {
	case err == nil:
		return entry.ConvertToDTO(), nil
	case errors.Is(err, named.ErrNotFound):
		return m.NamedDTO{}, named.ErrNotFound
	case errors.Is(err, named.ErrDuplicate):
		existing, err := s.repo.FindByName(name)
		if err != nil {
			return m.NamedDTO{}, errInternal
		}
		return m.NamedDTO{}, &named.ConflictError{Kind: s.kind, Existing: existing.ConvertToDTO()}
	default:
		return m.NamedDTO{}, errInternal
	}
}

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", named.InvalidError("name is empty")
	}
	if utf8.RuneCountInString(name) > maxNameLength {
		return "", named.InvalidError("name must not be longer than 100 characters")
	}
	return name, nil
}
