package repositories

import (
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var trashCutoff = time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

func expectOutboxInsert(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "outbox_events"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
}

func recipeRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "name", "owner_id", "visibility", "deleted_at"})
}

func TestRecipeFindAllTrashed_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)
	deletedAt := trashCutoff.Add(24 * time.Hour)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "recipes" WHERE owner_id = $1 AND deleted_at IS NOT NULL AND deleted_at >= $2`)).
		WithArgs(recipe.OwnerID, trashCutoff).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipes" WHERE owner_id = $1 AND deleted_at IS NOT NULL AND deleted_at >= $2 ORDER BY deleted_at DESC LIMIT $3`)).
		WithArgs(recipe.OwnerID, trashCutoff, 25).
		WillReturnRows(recipeRows().AddRow(recipe.ID, recipe.Name, recipe.OwnerID, recipe.Visibility, deletedAt))

	data, total, err := r.FindAllTrashed(models.NormalizePagination(1, 25), recipe.OwnerID, trashCutoff, models.RecipeFilter{}, "", "")

	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, data, 1)
	assert.True(t, data[0].DeletedAt.Valid)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRecipeFindTrashed(t *testing.T) {
	tests := []struct {
		name    string
		rows    *sqlmock.Rows
		dbErr   error
		wantErr string
	}{
		{name: "trashed", rows: recipeRows().AddRow(recipe.ID, recipe.Name, recipe.OwnerID, recipe.Visibility, trashCutoff)},
		{name: "not trashed or missing", rows: recipeRows(), wantErr: "not found"},
		{name: "db error", dbErr: errors.New("db down"), wantErr: "db down"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMockDatabase(t)
			r := NewDatabaseRepository(db)

			q := mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipes" WHERE id = $1 AND deleted_at IS NOT NULL ORDER BY "recipes"."id" LIMIT $2`)).
				WithArgs(recipe.ID, 1)
			if tt.dbErr != nil {
				q.WillReturnError(tt.dbErr)
			} else {
				q.WillReturnRows(tt.rows)
			}

			got, err := r.FindTrashed(recipe.ID)

			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, recipe.ID, got.ID)
			}
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestRecipeRestore_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "recipes" SET "deleted_at"=$1,"updated_at"=$2 WHERE id = $3 AND deleted_at IS NOT NULL AND deleted_at >= $4`)).
		WithArgs(nil, sqlmock.AnyArg(), recipe.ID, trashCutoff).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipes" WHERE id = $1 AND "recipes"."deleted_at" IS NULL`)).
		WillReturnRows(recipeRows().AddRow(recipe.ID, recipe.Name, recipe.OwnerID, recipe.Visibility, nil))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipe_shares" WHERE recipe_id = $1`)).
		WithArgs(recipe.ID).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_id"}))
	expectOutboxInsert(mock)
	mock.ExpectCommit()

	got, err := r.Restore(recipe, trashCutoff, noopBuildOutbox)

	require.NoError(t, err)
	assert.Equal(t, recipe.ID, got.ID)
	assert.False(t, got.DeletedAt.Valid)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRecipeRestore_NothingRestorable(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "recipes" SET "deleted_at"=$1`)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	_, err := r.Restore(recipe, trashCutoff, noopBuildOutbox)

	assert.EqualError(t, err, "not found")
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRecipePurgeExpired_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)
	first, second := uuid.New(), uuid.New()
	var built []uuid.UUID

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipes" WHERE deleted_at IS NOT NULL AND deleted_at < $1 ORDER BY deleted_at LIMIT $2 FOR UPDATE SKIP LOCKED`)).
		WithArgs(trashCutoff, 10).
		WillReturnRows(recipeRows().
			AddRow(first, "a", recipe.OwnerID, recipe.Visibility, trashCutoff.Add(-time.Hour)).
			AddRow(second, "b", recipe.OwnerID, recipe.Visibility, trashCutoff.Add(-time.Minute)))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipe_shares" WHERE recipe_id IN ($1,$2)`)).
		WithArgs(first, second).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipes" WHERE "recipes"."id" IN ($1,$2)`)).
		WithArgs(first, second).
		WillReturnResult(sqlmock.NewResult(0, 2))
	expectOutboxInsert(mock)
	expectOutboxInsert(mock)
	mock.ExpectCommit()

	n, err := r.PurgeExpired(trashCutoff, 10, func(recipe models.Recipe) (rmq.OutboxEvent, error) {
		built = append(built, recipe.ID)
		return testOutbox, nil
	})

	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, []uuid.UUID{first, second}, built)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRecipePurgeExpired_NothingExpired(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipes" WHERE deleted_at IS NOT NULL AND deleted_at < $1`)).
		WillReturnRows(recipeRows())
	mock.ExpectCommit()

	n, err := r.PurgeExpired(trashCutoff, 10, func(models.Recipe) (rmq.OutboxEvent, error) {
		t.Fatal("no event expected")
		return rmq.OutboxEvent{}, nil
	})

	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRecipePurgeExpired_OutboxErrRollsBack(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)
	id := uuid.New()

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipes"`)).
		WillReturnRows(recipeRows().AddRow(id, "a", recipe.OwnerID, recipe.Visibility, trashCutoff.Add(-time.Hour)))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipe_shares"`)).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipes"`)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()

	n, err := r.PurgeExpired(trashCutoff, 10, func(models.Recipe) (rmq.OutboxEvent, error) {
		return rmq.OutboxEvent{}, errors.New("marshal failed")
	})

	assert.EqualError(t, err, "marshal failed")
	assert.Equal(t, 0, n)
	assert.NoError(t, mock.ExpectationsWereMet())
}
