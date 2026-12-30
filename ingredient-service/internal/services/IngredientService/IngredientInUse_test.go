package services

import (
	"errors"
	"testing"

	"ingredient-service/internal/services/inuse"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
)

// usageStub reports a fixed recipe count (or error) for any ID.
type usageStub struct {
	count int64
	err   error
}

func (u usageStub) CountRecipesUsingIngredient(uuid.UUID) (int64, error) {
	return u.count, u.err
}

func TestIngredientDelete_InUse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		usage     usageStub
		wantErr   string
		wantInUse int64
	}{
		{name: "unused is deleted", usage: usageStub{}},
		{name: "used by recipes is blocked", usage: usageStub{count: 3}, wantErr: "ingredient is used by 3 recipe(s)", wantInUse: 3},
		{name: "usage lookup fails", usage: usageStub{err: errors.New("db down")}, wantErr: "internal server error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := NewIngredientService(&IngredientRepositoryMock{}, tt.usage)

			err := s.Delete(models.IngredientDTO{ID: ingredient.ID, Name: "delete"}, uuid.New())

			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tt.wantErr)
			var inUse *inuse.Error
			if tt.wantInUse > 0 {
				assert.ErrorAs(t, err, &inUse)
				assert.Equal(t, tt.wantInUse, inUse.RecipeCount)
			} else {
				assert.False(t, errors.As(err, &inUse))
			}
		})
	}
}
