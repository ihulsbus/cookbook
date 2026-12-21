package repositories

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

func TestAmountPurgeRecipe(t *testing.T) {
	tests := []struct {
		name    string
		dbErr   error
		wantErr bool
	}{
		{name: "deletes every amount of the recipe"},
		{name: "db error is returned", dbErr: errors.New("db down"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMockDatabase(t)
			r := NewAmountRepository(db)
			recipeID := uuid.New()

			mock.ExpectBegin()
			exec := mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "amounts" WHERE recipe_id = $1`)).WithArgs(recipeID)
			if tt.dbErr != nil {
				exec.WillReturnError(tt.dbErr)
				mock.ExpectRollback()
			} else {
				exec.WillReturnResult(sqlmock.NewResult(0, 3))
				mock.ExpectCommit()
			}

			err := db.Transaction(func(tx *gorm.DB) error { return r.PurgeRecipe(tx, recipeID) })

			assert.Equal(t, tt.wantErr, err != nil)
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
