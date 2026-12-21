package repositories

import (
	"errors"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"

	"gorm.io/gorm"
)

type AmountRepository struct {
	db *gorm.DB
}

func NewAmountRepository(db *gorm.DB) *AmountRepository {
	return &AmountRepository{
		db: db,
	}
}

func (r AmountRepository) Find(recipeID uuid.UUID) (*[]m.Amount, error) {
	var amount []m.Amount

	result := r.db.Order("position").Find(&amount, "recipe_id = ?", recipeID)
	if result.Error != nil {
		return nil, result.Error
	}

	if len(amount) == 0 {
		return nil, errors.New("not found")
	}

	return &amount, nil
}

func (r AmountRepository) Create(amounts *[]m.Amount) (*[]m.Amount, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Create(amounts).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return nil, err
	}

	return amounts, nil
}

// Replace makes amounts the complete set for recipeID, whatever was there
// before, in one transaction. Repeating it gives the same result; an empty
// set just clears the recipe.
func (r AmountRepository) Replace(recipeID uuid.UUID, amounts []m.Amount) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("recipe_id = ?", recipeID).Delete(&m.Amount{}).Error; err != nil {
			return err
		}
		if len(amounts) == 0 {
			return nil // GORM rejects inserting an empty slice
		}
		return tx.Create(&amounts).Error
	})
}

func (r AmountRepository) Delete(amounts m.Amount) error {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Where("recipe_id = ? AND ingredient_id = ?", amounts.RecipeID, amounts.IngredientID).Delete(&amounts).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	return nil
}

// CountRecipesUsingIngredient returns how many distinct recipes have an
// amount for ingredientID. Used to block deleting an ingredient in use.
func (r AmountRepository) CountRecipesUsingIngredient(ingredientID uuid.UUID) (int64, error) {
	return r.countRecipesWhere("ingredient_id = ?", ingredientID)
}

// CountRecipesUsingUnit returns how many distinct recipes have an amount
// measured in unitID. Used to block deleting a unit in use.
func (r AmountRepository) CountRecipesUsingUnit(unitID uuid.UUID) (int64, error) {
	return r.countRecipesWhere("unit_id = ?", unitID)
}

func (r AmountRepository) countRecipesWhere(condition string, id uuid.UUID) (int64, error) {
	var count int64
	err := r.db.Model(&m.Amount{}).Where(condition, id).Distinct("recipe_id").Count(&count).Error
	return count, err
}

// PurgeRecipe hard-deletes every amount of recipeID inside tx. It is the
// ingredient-service's authz.PurgeHook for recipe.purged; deleting
// amounts that are already gone is a no-op.
func (r AmountRepository) PurgeRecipe(tx *gorm.DB, recipeID uuid.UUID) error {
	return tx.Where("recipe_id = ?", recipeID).Delete(&m.Amount{}).Error
}
