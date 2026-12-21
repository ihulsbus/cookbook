package repositories

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

var (
	selectRecipeImagesSQL = regexp.QuoteMeta(`SELECT * FROM "images" WHERE entity_type = $1 AND entity_id = $2`)
	deleteRecipeImagesSQL = regexp.QuoteMeta(`DELETE FROM "images" WHERE entity_type = $1 AND entity_id = $2`)
)

func TestImagePurgeEntity(t *testing.T) {
	recipeID := uuid.New()
	first, second := uuid.New(), uuid.New()

	tests := []struct {
		name        string
		imageIDs    []uuid.UUID
		failObject  uuid.UUID
		wantDeleted []uuid.UUID
		wantErr     bool
		wantRows    bool
	}{
		{name: "no images is a no-op", wantDeleted: nil},
		{name: "objects go before rows", imageIDs: []uuid.UUID{first, second}, wantDeleted: []uuid.UUID{first, second}, wantRows: true},
		{name: "object failure keeps the rows", imageIDs: []uuid.UUID{first, second}, failObject: second, wantDeleted: []uuid.UUID{first}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMockDatabase(t)
			r := NewDatabaseRepository(db)

			rows := sqlmock.NewRows([]string{"id", "entity_type", "entity_id", "type"})
			for _, id := range tt.imageIDs {
				rows.AddRow(id, "recipe", recipeID, "image/png")
			}

			mock.ExpectBegin()
			mock.ExpectQuery(selectRecipeImagesSQL).WithArgs("recipe", recipeID).WillReturnRows(rows)
			if tt.wantRows {
				mock.ExpectExec(deleteRecipeImagesSQL).WithArgs("recipe", recipeID).
					WillReturnResult(sqlmock.NewResult(0, int64(len(tt.imageIDs))))
			}
			if tt.wantErr {
				mock.ExpectRollback()
			} else {
				mock.ExpectCommit()
			}

			var deleted []uuid.UUID
			deleteObject := func(image m.ImageData) error {
				if image.ID == tt.failObject {
					return errors.New("s3 down")
				}
				deleted = append(deleted, image.ID)
				return nil
			}

			err := db.Transaction(func(tx *gorm.DB) error {
				return r.PurgeEntity(tx, "recipe", recipeID, deleteObject)
			})

			assert.Equal(t, tt.wantErr, err != nil)
			assert.Equal(t, tt.wantDeleted, deleted)
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
