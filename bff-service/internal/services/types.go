package services

import (
	"time"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/shopspring/decimal"
)

// Part names one piece of an aggregated recipe.
type Part string

const (
	PartRecipe       Part = "recipe"
	PartIngredients  Part = "ingredients"
	PartInstructions Part = "instructions"
	PartMetadata     Part = "metadata"
	PartImages       Part = "images"
	PartNames        Part = "ingredient_names"
	PartOwners       Part = "owners"
	PartFilter       Part = "filter"
	PartUsers        Part = "users"
	PartAllergens    Part = "allergens"
)

// Warning says which part of an otherwise usable answer is missing.
type Warning struct {
	Part    Part   `json:"part"`
	Message string `json:"message"`
}

// maxSectionLength is in characters.
const maxSectionLength = 100

// IngredientLine is one ingredient of a recipe. The names are filled in on
// reads and ignored on writes. Without a section it is listed without a
// heading. A quantity of 0 means that no amount is given; only then the unit
// can be left out.
type IngredientLine struct {
	IngredientID  uuid.UUID       `json:"ingredient_id"`
	Name          string          `json:"name,omitempty"`
	Section       string          `json:"section,omitempty"`
	Quantity      decimal.Decimal `json:"quantity"`
	UnitID        uuid.NullUUID   `json:"unit_id,omitzero"`
	UnitName      string          `json:"unit_name,omitempty"`
	UnitShortName string          `json:"unit_short_name,omitempty"`
	Note          string          `json:"note,omitempty"`
	Position      int             `json:"position"`
	Optional      bool            `json:"optional"`
}

// InstructionStep is one step of a recipe. ID is ignored on writes.
type InstructionStep struct {
	ID          uuid.UUID `json:"id"`
	Sequence    int       `json:"sequence"`
	Description string    `json:"description"`
	MediaID     uuid.UUID `json:"media_id"`
}

// FullRecipe is everything needed to show one recipe.
type FullRecipe struct {
	ID           uuid.UUID    `json:"id"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	ServingCount int          `json:"serving_count"`
	OwnerID      uuid.UUID    `json:"owner_id"`
	Visibility   m.Visibility `json:"visibility"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
	// Source is null for a recipe without one.
	Source       m.OptionalSource     `json:"source"`
	Ingredients  []IngredientLine     `json:"ingredients"`
	Instructions []InstructionStep    `json:"instructions"`
	Metadata     *m.RecipeMetadataDTO `json:"metadata"`
	Images       []m.ImageDataDTO     `json:"images"`
	// Allergens are all unknown when they could not be loaded.
	Allergens m.RecipeAllergensDTO `json:"allergens"`
	Warnings  []Warning            `json:"warnings"`
	// Permissions is what the caller may do, as computed by recipe-service.
	Permissions m.RecipePermissions `json:"permissions"`
}

// BrowseQuery selects one page of recipe cards.
type BrowseQuery struct {
	Pagination m.PaginationRequest
	Scope      m.RecipeListScope
	Search     string
	// Category and Tag are uuid.Nil when not filtering.
	Category  uuid.UUID
	Tag       uuid.UUID
	Allergens hh.AllergenFilter
}

// RecipeCard is the summary of a recipe shown while browsing.
type RecipeCard struct {
	ID               uuid.UUID    `json:"id"`
	Name             string       `json:"name"`
	CoverImageURL    string       `json:"cover_image_url"`
	Tags             []m.TagDTO   `json:"tags"`
	PrepTime         int          `json:"prep_time"`
	OwnerDisplayName string       `json:"owner_display_name"`
	Visibility       m.Visibility `json:"visibility"`
	// Shared is true when someone else owns the recipe and shared it with
	// the caller, as opposed to it being the caller's own or public.
	Shared bool `json:"shared"`
	// Allergens are all unknown when they could not be loaded.
	Allergens m.RecipeAllergensDTO `json:"allergens"`
}

// CardPage is one page of recipe cards.
type CardPage struct {
	m.PaginatedResponse[RecipeCard]
	// HiddenUnknown is only set when nothing was found: the number of recipes
	// that were left out because an allergen is unknown.
	HiddenUnknown int64     `json:"hidden_unknown,omitempty"`
	Warnings      []Warning `json:"warnings"`
}

// RecipeInput is a whole recipe as the client submits it. On an update, a
// part that is absent (null) is left alone and an empty list clears it.
type RecipeInput struct {
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	ServingCount int          `json:"serving_count"`
	Visibility   m.Visibility `json:"visibility"`
	// Source is checked by recipe-service. Unlike the other parts, null
	// removes it.
	Source       m.OptionalSource     `json:"source,omitzero"`
	Ingredients  []IngredientLine     `json:"ingredients"`
	Instructions []InstructionStep    `json:"instructions"`
	Metadata     *m.RecipeMetadataDTO `json:"metadata"`
}

// PartStatus is what happened to one part of a save.
type PartStatus string

const (
	StatusSaved        PartStatus = "saved"
	StatusFailed       PartStatus = "failed"
	StatusSkipped      PartStatus = "skipped" // not in the request
	StatusNotAttempted PartStatus = "not_attempted"
)

// PartResult is the outcome of saving one part.
type PartResult struct {
	Part   Part       `json:"part"`
	Status PartStatus `json:"status"`
	Error  string     `json:"error,omitempty"`
}

// SaveResult is the outcome of creating or updating a recipe.
type SaveResult struct {
	// RecipeID is absent when nothing was left behind.
	RecipeID *uuid.UUID   `json:"recipe_id,omitempty"`
	Parts    []PartResult `json:"parts"`
	// Error, FailedStep and RolledBack are only set when the save failed.
	Error      string `json:"error,omitempty"`
	FailedStep Part   `json:"failed_step,omitempty"`
	// RolledBack is only meaningful for a create. False there means the
	// incomplete recipe could not be removed and still exists as RecipeID.
	RolledBack *bool `json:"rolled_back,omitempty"`
}

// SaveError is a save that did not complete.
type SaveError struct{ Result SaveResult }

// Error implements the error interface.
func (e *SaveError) Error() string { return e.Result.Error }
