package models

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

// Allergen is one of the allergens that EU law wants to be named.
type Allergen string

// Allergens are the 14 allergens of EU Regulation 1169/2011, Annex II, in the
// order of that list.
var Allergens = []Allergen{
	"gluten", "crustaceans", "eggs", "fish", "peanuts", "soy", "milk", "nuts",
	"celery", "mustard", "sesame", "sulphites", "lupin", "molluscs",
}

// Valid reports whether a is on the list.
func (a Allergen) Valid() bool { return slices.Contains(Allergens, a) }

// AllergenState says whether an ingredient contains an allergen.
type AllergenState string

const (
	AllergenContains AllergenState = "contains"
	AllergenFree     AllergenState = "free"
	// AllergenUnknown is the state of everything that nobody recorded. It must
	// never be shown or treated as free.
	AllergenUnknown AllergenState = "unknown"
)

// AllergenStates are the allergens of one ingredient. An allergen that is not
// in it is unknown.
type AllergenStates map[Allergen]AllergenState

// Of returns the state of allergen.
func (s AllergenStates) Of(allergen Allergen) AllergenState {
	if state, ok := s[allergen]; ok {
		return state
	}
	return AllergenUnknown
}

// ConvertToDTO lists all allergens, whatever is known.
func (s AllergenStates) ConvertToDTO() IngredientAllergensDTO {
	dto := IngredientAllergensDTO{Allergens: make([]AllergenStateDTO, len(Allergens))}
	for i, allergen := range Allergens {
		dto.Allergens[i] = AllergenStateDTO{Allergen: allergen, State: s.Of(allergen)}
	}
	return dto
}

// IngredientAllergen records that an ingredient contains an allergen or is free
// from it. There is no row for what is unknown.
type IngredientAllergen struct {
	IngredientID uuid.UUID     `gorm:"type:uuid;primaryKey"`
	Allergen     Allergen      `gorm:"type:varchar(20);primaryKey"`
	State        AllergenState `gorm:"type:varchar(10);not null"`
	// ChangedBy is nil for a change by the system, such as an import.
	ChangedBy  *uuid.UUID  `gorm:"type:uuid"`
	ChangedAt  time.Time   `gorm:"not null"`
	Ingredient *Ingredient `gorm:"constraint:OnDelete:CASCADE"`
}

// AllergenStateDTO is the state of one allergen.
type AllergenStateDTO struct {
	Allergen Allergen      `json:"allergen" example:"gluten"`
	State    AllergenState `json:"state" example:"contains"`
}

// IngredientAllergensDTO holds the allergens of an ingredient.
type IngredientAllergensDTO struct {
	Allergens []AllergenStateDTO `json:"allergens"`
}

// ContainedAllergenDTO is an allergen that a recipe contains.
type ContainedAllergenDTO struct {
	Allergen Allergen `json:"allergen"`
	// OptionalOnly is true when only optional ingredients contain it.
	OptionalOnly  bool        `json:"optional_only"`
	IngredientIDs []uuid.UUID `json:"ingredient_ids"`
}

// RecipeAllergensDTO is what is known about the allergens of a recipe. An
// allergen in neither list is one that every ingredient is free from.
type RecipeAllergensDTO struct {
	RecipeID uuid.UUID              `json:"recipe_id"`
	Contains []ContainedAllergenDTO `json:"contains"`
	Unknown  []Allergen             `json:"unknown"`
	// UnknownIngredientIDs are the ingredients that Unknown is due to. Empty for
	// a recipe without ingredients.
	UnknownIngredientIDs []uuid.UUID `json:"unknown_ingredient_ids"`
}

// UnknownRecipeAllergens is the answer for a recipe nothing is known about.
func UnknownRecipeAllergens(recipeID uuid.UUID) RecipeAllergensDTO {
	return RecipeAllergensDTO{
		RecipeID:             recipeID,
		Contains:             []ContainedAllergenDTO{},
		Unknown:              slices.Clone(Allergens),
		UnknownIngredientIDs: []uuid.UUID{},
	}
}

// AllergenSearchResultDTO lists recipes, newest first.
type AllergenSearchResultDTO struct {
	RecipeIDs []uuid.UUID `json:"recipe_ids"`
}
