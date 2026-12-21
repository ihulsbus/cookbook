package repositories

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

func TestInstructionPurgeRecipe_HardDeletes(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewInstructionRepository(db)
	recipeID := uuid.New()

	mock.ExpectBegin()

	// A hard DELETE, not the soft-delete UPDATE, so rows that were
	// already soft-deleted go too.
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "instructions" WHERE entity_type = $1 AND entity_id = $2`)).
		WithArgs("recipe", recipeID).
		WillReturnResult(sqlmock.NewResult(0, 4))
	mock.ExpectCommit()

	assert.NoError(t, db.Transaction(func(tx *gorm.DB) error { return r.PurgeRecipe(tx, recipeID) }))
	assert.NoError(t, mock.ExpectationsWereMet())
}
