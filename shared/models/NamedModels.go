package models

import "github.com/google/uuid"

// NamedDTO is a tag, category or cuisine in the lists that admins manage.
type NamedDTO struct {
	ID   uuid.UUID `json:"id,omitempty" binding:"uuid"` // ID can be omitted for create operations
	Name string    `json:"name" binding:"required,min=1,max=100"`
	// RecipeCount is only set in the list of an admin, because it includes
	// private recipes. Read-only.
	RecipeCount *int64 `json:"recipe_count,omitempty"`
}
