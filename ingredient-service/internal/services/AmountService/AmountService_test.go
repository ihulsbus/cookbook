package services

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
)

// replaceRecorder records what Update asks the repository to store. Any other
// repository call panics.
type replaceRecorder struct {
	AmountRepository
	recipeID uuid.UUID
	stored   []m.Amount
	err      error
}

func (r *replaceRecorder) Replace(recipeID uuid.UUID, amounts []m.Amount) error {
	r.recipeID, r.stored = recipeID, amounts
	return r.err
}

func TestAmountUpdate(t *testing.T) {
	t.Parallel()

	recipeID, ingredientID := uuid.New(), uuid.New()

	t.Run("replaces the recipe's amounts", func(t *testing.T) {
		t.Parallel()
		repo := &replaceRecorder{}

		got, err := NewAmountService(repo).Update(recipeID, &[]m.AmountDTO{{IngredientID: ingredientID}})

		assert.NoError(t, err)
		assert.Len(t, *got, 1)
		assert.Equal(t, recipeID, repo.recipeID)
		assert.Equal(t, recipeID, repo.stored[0].RecipeID)
		assert.Equal(t, ingredientID, repo.stored[0].IngredientID)
	})

	t.Run("an empty list clears and is not null", func(t *testing.T) {
		t.Parallel()
		got, err := NewAmountService(&replaceRecorder{}).Update(recipeID, &[]m.AmountDTO{})

		assert.NoError(t, err)
		assert.NotNil(t, *got)
		assert.Empty(t, *got)
	})

	t.Run("a failure is returned", func(t *testing.T) {
		t.Parallel()
		_, err := NewAmountService(&replaceRecorder{err: errors.New("db down")}).Update(recipeID, &[]m.AmountDTO{})

		assert.EqualError(t, err, "an error occured updating ingredients: db down")
	})
}
