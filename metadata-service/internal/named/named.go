// Package named describes the lists of names that recipes are sorted under:
// tags, categories and cuisines. They have the same rules and share their
// repository, service and handlers; a Kind says how they differ.
package named

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"gorm.io/gorm"
)

// Kind is one of the lists. Its strings end up in SQL, so they are constants.
type Kind struct {
	// Name is used in messages, as the key of an entry in a response, and in
	// the change log.
	Name  string
	Table string
	// LinkTable holds which recipe uses which entry, in LinkColumn.
	LinkTable, LinkColumn string
	// Required means that a recipe has exactly one entry and cannot do without.
	Required bool
}

// The kinds. A cuisine is required because a recipe's metadata, such as its
// cooking time and tags, cannot be saved without one.
var (
	Tag      = Kind{Name: string(changelog.KindTag), Table: "tags", LinkTable: "recipe_tags", LinkColumn: "tag_id"}
	Category = Kind{Name: string(changelog.KindCategory), Table: "categories", LinkTable: "recipe_categories", LinkColumn: "category_id"}
	Cuisine  = Kind{Name: string(changelog.KindCuisine), Table: "cuisine_types", LinkTable: "recipe_metadata", LinkColumn: "cuisine_type_id", Required: true}
)

// Entry is a row of any Kind. It has the columns of m.Tag, m.Category and
// m.CuisineType, which define the tables.
type Entry struct {
	ID        uuid.UUID
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt
}

// ConvertToDTO returns what the API shows of e.
func (e Entry) ConvertToDTO() m.NamedDTO { return m.NamedDTO{ID: e.ID, Name: e.Name} }

var (
	// ErrNotFound means that there is no entry with the ID or name.
	ErrNotFound = errors.New("not found")
	// ErrDuplicate means that another entry has the name.
	ErrDuplicate = errors.New("duplicate")
)

// InvalidError says what is wrong with a request.
type InvalidError string

// Error implements the error interface.
func (e InvalidError) Error() string { return string(e) }

// ConflictError reports that the name is taken by Existing.
type ConflictError struct {
	Kind     Kind
	Existing m.NamedDTO
}

// Error implements the error interface.
func (e *ConflictError) Error() string { return e.Kind.Name + " already exists" }

// InUseError reports that an entry of a required kind cannot be deleted because
// RecipeCount recipes use it.
type InUseError struct {
	Kind        Kind
	RecipeCount int64
}

// Error implements the error interface.
func (e *InUseError) Error() string {
	return fmt.Sprintf("%s is used by %d recipe(s)", e.Kind.Name, e.RecipeCount)
}
