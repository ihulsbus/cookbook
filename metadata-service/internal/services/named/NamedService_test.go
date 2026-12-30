package services

import (
	"errors"
	"strings"
	"testing"

	"metadata-service/internal/named"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	italian = named.Entry{ID: uuid.New(), Name: "Italian"}
	user    = uuid.New()
	errDB   = errors.New("db down")
)

// repositoryStub answers every call with err, and records what was stored.
type repositoryStub struct {
	err, findErr error
	entries      []named.Entry
	counts       map[uuid.UUID]int64
	name         string
	by           uuid.UUID
}

func (r *repositoryStub) FindAll(m.PaginationRequest) ([]named.Entry, int64, error) {
	return r.entries, int64(len(r.entries)), r.err
}

func (r *repositoryStub) CountRecipes([]uuid.UUID) (map[uuid.UUID]int64, error) {
	return r.counts, r.findErr
}

func (r *repositoryStub) FindSingle(uuid.UUID) (named.Entry, error)   { return italian, r.err }
func (r *repositoryStub) FindByName(name string) (named.Entry, error) { return italian, r.findErr }

func (r *repositoryStub) Create(name string, by uuid.UUID) (named.Entry, error) {
	r.name, r.by = name, by
	return named.Entry{ID: italian.ID, Name: name}, r.err
}

func (r *repositoryStub) Rename(id uuid.UUID, name string, by uuid.UUID) (named.Entry, error) {
	r.name, r.by = name, by
	return named.Entry{ID: id, Name: name}, r.err
}

func (r *repositoryStub) Delete(_ uuid.UUID, by uuid.UUID) error {
	r.by = by
	return r.err
}

func (r *repositoryStub) Merge(_, into uuid.UUID, by uuid.UUID) (named.Entry, error) {
	r.by = by
	return named.Entry{ID: into, Name: "kept"}, r.err
}

func TestFindAll(t *testing.T) {
	t.Parallel()
	unused := named.Entry{ID: uuid.New(), Name: "Thai"}
	repo := &repositoryStub{entries: []named.Entry{italian, unused}, counts: map[uuid.UUID]int64{italian.ID: 3}}
	s := NewNamedService(repo, named.Cuisine)

	page, err := s.FindAll(m.NormalizePagination(1, 25), false)
	require.NoError(t, err)
	assert.Equal(t, int64(2), page.Pagination.Total)
	assert.Equal(t, []m.NamedDTO{italian.ConvertToDTO(), unused.ConvertToDTO()}, page.Data)

	page, err = s.FindAll(m.NormalizePagination(1, 25), true)
	require.NoError(t, err)
	assert.Equal(t, int64(3), *page.Data[0].RecipeCount)
	assert.Equal(t, int64(0), *page.Data[1].RecipeCount)

	empty, err := NewNamedService(&repositoryStub{}, named.Cuisine).FindAll(m.NormalizePagination(1, 25), true)
	require.NoError(t, err)
	assert.NotNil(t, empty.Data, "an empty JSON array instead of null")

	for _, broken := range []*repositoryStub{{err: errDB}, {entries: repo.entries, findErr: errDB}} {
		_, err = NewNamedService(broken, named.Cuisine).FindAll(m.NormalizePagination(1, 25), true)
		assert.Equal(t, errInternal, err)
	}
}

func TestSaveName(t *testing.T) {
	t.Parallel()
	longest := strings.Repeat("é", 100)

	tests := []struct {
		name, input, stored string
		want                error
	}{
		{"cleaned", "  New \t name ", "New name", nil},
		{"longest", longest, longest, nil},
		{"blank", " \t ", "", named.InvalidError("name is empty")},
		{"too long", longest + "e", "", named.InvalidError("name must not be longer than 100 characters")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, save := range []func(*NamedService) (m.NamedDTO, error){
				func(s *NamedService) (m.NamedDTO, error) { return s.Create(m.NamedDTO{Name: tt.input}, user) },
				func(s *NamedService) (m.NamedDTO, error) {
					return s.Update(m.NamedDTO{ID: italian.ID, Name: tt.input}, user)
				},
			} {
				repo := &repositoryStub{}
				saved, err := save(NewNamedService(repo, named.Tag))
				assert.Equal(t, tt.want, err)
				assert.Equal(t, tt.stored, repo.name)
				assert.Equal(t, tt.stored, saved.Name)
				if tt.want == nil {
					assert.Equal(t, user, repo.by)
				}
			}
		})
	}

	_, err := NewNamedService(&repositoryStub{}, named.Tag).Create(m.NamedDTO{ID: uuid.New(), Name: "x"}, user)
	assert.Equal(t, named.InvalidError("existing id on new element is not allowed"), err)
}

func TestErrors(t *testing.T) {
	t.Parallel()
	conflict := &named.ConflictError{Kind: named.Cuisine, Existing: italian.ConvertToDTO()}
	inUse := &named.InUseError{Kind: named.Cuisine, RecipeCount: 2}
	assert.EqualError(t, conflict, "cuisine already exists")
	assert.EqualError(t, inUse, "cuisine is used by 2 recipe(s)")

	calls := map[string]func(*NamedService) error{
		"find":   func(s *NamedService) error { _, err := s.FindSingle(italian.ID); return err },
		"create": func(s *NamedService) error { _, err := s.Create(m.NamedDTO{Name: "x"}, user); return err },
		"update": func(s *NamedService) error { _, err := s.Update(m.NamedDTO{Name: "x"}, user); return err },
		"merge":  func(s *NamedService) error { _, err := s.Merge(uuid.New(), uuid.New(), user); return err },
		"delete": func(s *NamedService) error { return s.Delete(italian.ID, user) },
	}
	tests := []struct {
		call string
		repo repositoryStub
		want error
	}{
		{"find", repositoryStub{}, nil},
		{"find", repositoryStub{err: named.ErrNotFound}, named.ErrNotFound},
		{"find", repositoryStub{err: errDB}, errInternal},
		{"create", repositoryStub{err: named.ErrDuplicate}, conflict},
		{"create", repositoryStub{err: named.ErrDuplicate, findErr: named.ErrNotFound}, errInternal},
		{"create", repositoryStub{err: errDB}, errInternal},
		{"update", repositoryStub{err: named.ErrDuplicate}, conflict},
		{"update", repositoryStub{err: named.ErrNotFound}, named.ErrNotFound},
		{"merge", repositoryStub{}, nil},
		{"merge", repositoryStub{err: named.ErrNotFound}, named.ErrNotFound},
		{"merge", repositoryStub{err: errDB}, errInternal},
		{"delete", repositoryStub{}, nil},
		{"delete", repositoryStub{err: named.ErrNotFound}, nil},
		{"delete", repositoryStub{err: inUse}, inUse},
		{"delete", repositoryStub{err: errDB}, errInternal},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, calls[tt.call](NewNamedService(&tt.repo, named.Cuisine)), "%s with %v", tt.call, tt.repo.err)
	}
}

func TestMergeIntoItself(t *testing.T) {
	t.Parallel()
	_, err := NewNamedService(&repositoryStub{}, named.Tag).Merge(italian.ID, italian.ID, user)
	assert.Equal(t, named.InvalidError("a tag cannot be merged into itself"), err)
}
