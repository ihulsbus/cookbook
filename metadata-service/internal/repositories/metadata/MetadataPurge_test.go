package repositories

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
	co "metadata-service/internal/common/test"
)

func TestMetadataPurgeRecipe_DeletesJoinRowsAndMetadata(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewRecipeMetadataRepository(db)
	recipeID := uuid.New()

	mock.MatchExpectationsInOrder(false) // GORM clears the join tables in random order
	mock.ExpectBegin()

	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipe_categories" WHERE "recipe_categories"."recipe_metadata_recipe_id" = $1`)).
		WithArgs(recipeID).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipe_tags" WHERE "recipe_tags"."recipe_metadata_recipe_id" = $1`)).
		WithArgs(recipeID).
		WillReturnResult(sqlmock.NewResult(0, 3))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipe_metadata" WHERE "recipe_metadata"."recipe_id" = $1`)).
		WithArgs(recipeID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	assert.NoError(t, db.Transaction(func(tx *gorm.DB) error { return r.PurgeRecipe(tx, recipeID) }))
	assert.NoError(t, mock.ExpectationsWereMet())
}
