// Package repositories stores the allergens of ingredients.
package repositories

import (
	"errors"
	"time"

	"github.com/google/uuid"
	az "github.com/ihulsbus/cookbook/shared/authz"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AllergenRepository stores the allergens of ingredients and looks up what they
// mean for recipes.
type AllergenRepository struct {
	db *gorm.DB
}

// NewAllergenRepository builds an AllergenRepository.
func NewAllergenRepository(db *gorm.DB) *AllergenRepository {
	return &AllergenRepository{db: db}
}

// FindByIngredients returns what is recorded for each of the ingredients. Those
// without anything are left out.
func (r AllergenRepository) FindByIngredients(ingredientIDs []uuid.UUID) (map[uuid.UUID]m.AllergenStates, error) {
	return find(r.db, ingredientIDs)
}

func find(db *gorm.DB, ingredientIDs []uuid.UUID) (map[uuid.UUID]m.AllergenStates, error) {
	var rows []m.IngredientAllergen
	if err := db.Where("ingredient_id IN ?", ingredientIDs).Find(&rows).Error; err != nil {
		return nil, err
	}

	found := make(map[uuid.UUID]m.AllergenStates)
	for _, row := range rows {
		if found[row.IngredientID] == nil {
			found[row.IngredientID] = m.AllergenStates{}
		}
		found[row.IngredientID][row.Allergen] = row.State
	}
	return found, nil
}

// Update changes the allergens of an ingredient on behalf of user by, and logs
// it. change gets what is recorded and returns what it has to become; nobody
// else can change the ingredient in the meantime. It returns "not found" for an
// ingredient that does not exist.
func (r AllergenRepository) Update(ingredientID, by uuid.UUID, change func(current m.AllergenStates) m.AllergenStates) (m.AllergenStates, error) {
	var updated m.AllergenStates
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var ingredient m.Ingredient
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&ingredient, "id = ?", ingredientID).Error; err != nil {
			return err
		}
		found, err := find(tx, []uuid.UUID{ingredientID})
		if err != nil {
			return err
		}
		current := found[ingredientID]
		updated = change(current)

		if err := save(tx, ingredientID, by, current, updated); err != nil {
			return err
		}
		return changelog.RecordUpdate(tx, by, subject(ingredient, current), subject(ingredient, updated))
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errors.New("not found")
	}
	return updated, err
}

// save stores only what differs, so that the rest keeps its user and time.
func save(tx *gorm.DB, ingredientID, by uuid.UUID, current, updated m.AllergenStates) error {
	var changedBy *uuid.UUID
	if by != changelog.System {
		changedBy = &by
	}

	var changed []m.IngredientAllergen
	var cleared []m.Allergen
	for _, allergen := range m.Allergens {
		state := updated.Of(allergen)
		switch {
		case state == current.Of(allergen):
		case state == m.AllergenUnknown:
			cleared = append(cleared, allergen)
		default:
			changed = append(changed, m.IngredientAllergen{IngredientID: ingredientID, Allergen: allergen, State: state, ChangedBy: changedBy, ChangedAt: time.Now()})
		}
	}

	if len(cleared) > 0 {
		if err := tx.Where("ingredient_id = ? AND allergen IN ?", ingredientID, cleared).Delete(&m.IngredientAllergen{}).Error; err != nil {
			return err
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&changed).Error
}

// subject describes the allergens of ingredient for the change log.
func subject(ingredient m.Ingredient, states m.AllergenStates) changelog.Subject {
	values := make([]changelog.Value, len(m.Allergens))
	for i, allergen := range m.Allergens {
		values[i] = changelog.Value{Field: "allergen_" + string(allergen), Text: string(states[allergen])}
	}
	return changelog.Subject{Kind: changelog.KindIngredient, ID: ingredient.ID, Name: ingredient.Name, Values: values}
}

// FindAmounts returns the ingredient lines of all the given recipes.
func (r AllergenRepository) FindAmounts(recipeIDs []uuid.UUID) ([]m.Amount, error) {
	var amounts []m.Amount
	err := r.db.Where("recipe_id IN ?", recipeIDs).Order("recipe_id, position").Find(&amounts).Error
	return amounts, err
}

// IDs in amounts are text or uuid, depending on the age of the database. Hence
// the casts in the conditions below.
const (
	containsAny = `EXISTS (
		SELECT 1 FROM amounts
		JOIN ingredient_allergens known ON known.ingredient_id = amounts.ingredient_id::uuid
		WHERE amounts.recipe_id::uuid = recipe_accesses.recipe_id
		  AND known.state = ? AND known.allergen IN ?
	)`
	hasIngredients = `EXISTS (SELECT 1 FROM amounts WHERE amounts.recipe_id::uuid = recipe_accesses.recipe_id)`
	// anyUnproven finds a line whose ingredient is not known to be free from all
	// of the allergens.
	anyUnproven = `EXISTS (
		SELECT 1 FROM amounts
		WHERE amounts.recipe_id::uuid = recipe_accesses.recipe_id
		  AND ? > (
			SELECT count(*) FROM ingredient_allergens known
			WHERE known.ingredient_id = amounts.ingredient_id::uuid
			  AND known.state = ? AND known.allergen IN ?
		  )
	)`
)

// FindRecipesWithout returns the recipes that requester may read and that are
// free from all the given allergens, newest first. With includeUnknown it also
// returns those that might contain one, but never those that do.
func (r AllergenRepository) FindRecipesWithout(requester *oidc.Principal, allergens []m.Allergen, includeUnknown bool) ([]uuid.UUID, error) {
	query, err := az.ReadableRecipes(r.db, requester)
	if err != nil {
		return nil, err
	}

	query = query.Where("NOT "+containsAny, m.AllergenContains, allergens)
	if !includeUnknown {
		query = query.Where(hasIngredients).Where("NOT "+anyUnproven, len(allergens), m.AllergenFree, allergens)
	}

	ids := []uuid.UUID{}
	// Recipe IDs are time-ordered (UUIDv7).
	err = query.Order("recipe_id DESC").Find(&ids).Error
	return ids, err
}
