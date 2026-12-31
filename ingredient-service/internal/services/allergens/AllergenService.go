// Package services has the rules for allergens.
package services

import (
	"fmt"
	"slices"

	"ingredient-service/internal/services/invalid"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

// AllergenRepository stores allergens. See the repository for the details.
type AllergenRepository interface {
	FindByIngredients(ingredientIDs []uuid.UUID) (map[uuid.UUID]m.AllergenStates, error)
	Update(ingredientID, by uuid.UUID, change func(current m.AllergenStates) m.AllergenStates) (m.AllergenStates, error)
	FindAmounts(recipeIDs []uuid.UUID) ([]m.Amount, error)
	FindRecipesWithout(requester *oidc.Principal, allergens []m.Allergen, includeUnknown bool) ([]uuid.UUID, error)
}

// IngredientFinder tells whether an ingredient exists.
type IngredientFinder interface {
	FindSingle(ingredient m.Ingredient) (m.Ingredient, error)
}

// AllergenService reads and records allergens.
type AllergenService struct {
	repo        AllergenRepository
	ingredients IngredientFinder
}

// NewAllergenService builds an AllergenService.
func NewAllergenService(repo AllergenRepository, ingredients IngredientFinder) *AllergenService {
	return &AllergenService{repo: repo, ingredients: ingredients}
}

// Find returns the state of every allergen for an ingredient. It returns "not
// found" for an ingredient that does not exist, instead of 14 unknowns.
func (s AllergenService) Find(ingredientID uuid.UUID) (m.IngredientAllergensDTO, error) {
	if _, err := s.ingredients.FindSingle(m.Ingredient{ID: ingredientID}); err != nil {
		return m.IngredientAllergensDTO{}, err
	}
	found, err := s.repo.FindByIngredients([]uuid.UUID{ingredientID})
	if err != nil {
		return m.IngredientAllergensDTO{}, err
	}
	return found[ingredientID].ConvertToDTO(), nil
}

// Update records allergens on behalf of user by. An allergen that is left out
// keeps its state. It returns invalid.Error for an unknown allergen or state,
// and "not found" for an ingredient that does not exist.
func (s AllergenService) Update(ingredientID uuid.UUID, dto m.IngredientAllergensDTO, by uuid.UUID) (m.IngredientAllergensDTO, error) {
	states, err := parse(dto)
	if err != nil {
		return m.IngredientAllergensDTO{}, err
	}
	updated, err := s.repo.Update(ingredientID, by, func(current m.AllergenStates) m.AllergenStates {
		return merge(current, states)
	})
	if err != nil {
		return m.IngredientAllergensDTO{}, err
	}
	return updated.ConvertToDTO(), nil
}

func parse(dto m.IngredientAllergensDTO) (m.AllergenStates, error) {
	states := make(m.AllergenStates, len(dto.Allergens))
	for _, item := range dto.Allergens {
		if !item.Allergen.Valid() {
			return nil, invalid.Error(fmt.Sprintf("unknown allergen %q", item.Allergen))
		}
		if _, repeated := states[item.Allergen]; repeated {
			return nil, invalid.Error(fmt.Sprintf("allergen %q is given twice", item.Allergen))
		}
		switch item.State {
		case m.AllergenContains, m.AllergenFree, m.AllergenUnknown:
			states[item.Allergen] = item.State
		default:
			return nil, invalid.Error("state must be one of: contains, free, unknown")
		}
	}
	return states, nil
}

// merge puts changes over current. The result has no unknown states.
func merge(current, changes m.AllergenStates) m.AllergenStates {
	merged := m.AllergenStates{}
	for _, allergen := range m.Allergens {
		state, changed := changes[allergen]
		if !changed {
			state = current.Of(allergen)
		}
		if state != m.AllergenUnknown {
			merged[allergen] = state
		}
	}
	return merged
}

// ForRecipes derives the allergens of recipes from their ingredients, one
// answer for each ID in the given order. Access is up to the caller.
func (s AllergenService) ForRecipes(recipeIDs []uuid.UUID) ([]m.RecipeAllergensDTO, error) {
	result := make([]m.RecipeAllergensDTO, len(recipeIDs))
	if len(recipeIDs) == 0 {
		return result, nil
	}

	amounts, err := s.repo.FindAmounts(recipeIDs)
	if err != nil {
		return nil, err
	}
	var ingredientIDs []uuid.UUID
	byRecipe := make(map[uuid.UUID][]m.Amount)
	for _, amount := range amounts {
		ingredientIDs = append(ingredientIDs, amount.IngredientID)
		byRecipe[amount.RecipeID] = append(byRecipe[amount.RecipeID], amount)
	}
	states, err := s.repo.FindByIngredients(ingredientIDs)
	if err != nil {
		return nil, err
	}

	for i, id := range recipeIDs {
		result[i] = derive(id, byRecipe[id], states)
	}
	return result, nil
}

// derive combines the ingredients of one recipe. A single one that contains an
// allergen decides; otherwise a single unknown one does. Optional ingredients
// count as well. Without ingredients nothing is known.
func derive(recipeID uuid.UUID, amounts []m.Amount, states map[uuid.UUID]m.AllergenStates) m.RecipeAllergensDTO {
	if len(amounts) == 0 {
		return m.UnknownRecipeAllergens(recipeID)
	}

	result := m.RecipeAllergensDTO{
		RecipeID:             recipeID,
		Contains:             []m.ContainedAllergenDTO{},
		Unknown:              []m.Allergen{},
		UnknownIngredientIDs: []uuid.UUID{},
	}
	for _, allergen := range m.Allergens {
		contained := m.ContainedAllergenDTO{Allergen: allergen, OptionalOnly: true}
		var unknown []uuid.UUID
		for _, amount := range amounts {
			switch states[amount.IngredientID].Of(allergen) {
			case m.AllergenContains:
				contained.OptionalOnly = contained.OptionalOnly && amount.Optional
				contained.IngredientIDs = addOnce(contained.IngredientIDs, amount.IngredientID)
			case m.AllergenUnknown:
				unknown = append(unknown, amount.IngredientID)
			}
		}

		switch {
		case len(contained.IngredientIDs) > 0:
			result.Contains = append(result.Contains, contained)
		case len(unknown) > 0:
			result.Unknown = append(result.Unknown, allergen)
			for _, id := range unknown {
				result.UnknownIngredientIDs = addOnce(result.UnknownIngredientIDs, id)
			}
		}
	}
	return result
}

func addOnce(ids []uuid.UUID, id uuid.UUID) []uuid.UUID {
	if slices.Contains(ids, id) {
		return ids
	}
	return append(ids, id)
}

// FindRecipesWithout returns the recipes that requester can eat without the
// given allergens. See AllergenRepository.
func (s AllergenService) FindRecipesWithout(requester *oidc.Principal, allergens []m.Allergen, includeUnknown bool) (m.AllergenSearchResultDTO, error) {
	ids, err := s.repo.FindRecipesWithout(requester, allergens, includeUnknown)
	return m.AllergenSearchResultDTO{RecipeIDs: ids}, err
}
