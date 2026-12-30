package repositories

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"

	co "metadata-service/internal/common/test"
)

var (
	tag m.Tag = m.Tag{
		ID:   uuid.New(),
		Name: "tag",
	}
)

func TestTagFindAll_OK(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "tags" WHERE "tags"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "tags" WHERE "tags"."deleted_at" IS NULL ORDER BY normalized_name LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(tag.ID, tag.Name))

	data, total, err := r.FindAll(pagination)

	assert.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, data, 1)

	if data[0].Name != tag.Name {
		t.Errorf("expected tag name %v, but got %v", tag.Name, data[0].Name)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %v", err)
	}
}

func TestTagFindAll_Empty(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "tags" WHERE "tags"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "tags" WHERE "tags"."deleted_at" IS NULL ORDER BY normalized_name LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))

	data, total, err := r.FindAll(pagination)

	assert.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.Len(t, data, 0)

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %v", err)
	}
}

func TestTagFindAll_Err(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "tags" WHERE "tags"."deleted_at" IS NULL`)).
		WillReturnError(errors.New("error"))

	data, total, err := r.FindAll(pagination)

	assert.Error(t, err)
	assert.Equal(t, int64(0), total)
	assert.Len(t, data, 0)
	assert.EqualError(t, err, "error")
}

func TestTagFindSingle_OK(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "tags" WHERE "tags"."deleted_at" IS NULL AND "tags"."id" = $1 ORDER BY "tags"."id" LIMIT $2`)).
		WithArgs(
			tag.ID,
			1,
		).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(tag.ID, tag.Name))

	result, err := r.FindSingle(tag)

	assert.NoError(t, err)
	assert.IsType(t, m.Tag{}, result)
	assert.Equal(t, tag.ID, result.ID)
}

func TestTagFindSingle_Err(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "tags" WHERE "tags"."deleted_at" IS NULL AND "tags"."id" = $1 ORDER BY "tags"."id" LIMIT $2`)).
		WithArgs(
			tag.ID,
			1,
		).
		WillReturnError(errors.New("error"))

	_, err := r.FindSingle(tag)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestTagCreate_OK(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT "id" FROM "tags" WHERE deleted_at IS NOT NULL AND normalized_name = `)).
		WithArgs(tag.Name).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "tags" ("name","created_at","updated_at","deleted_at","id") VALUES ($1,$2,$3,$4,$5) RETURNING "id"`)).
		WithArgs(
			tag.Name,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
		).
		WillReturnRows(
			sqlmock.NewRows([]string{"id", "name"}).AddRow(tag.ID, tag.Name),
		)
	mock.ExpectCommit()

	result, err := r.Create(tag)

	assert.NoError(t, err)
	assert.IsType(t, m.Tag{}, result)
	assert.Equal(t, tag.ID, result.ID)
}

func TestTagCreate_Err(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT "id" FROM "tags" WHERE deleted_at IS NOT NULL AND normalized_name = `)).
		WithArgs(tag.Name).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "tags" ("name","created_at","updated_at","deleted_at","id") VALUES ($1,$2,$3,$4,$5) RETURNING "id"`)).
		WithArgs(
			tag.Name,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
		).WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	result, err := r.Create(tag)

	assert.Error(t, err)
	assert.IsType(t, m.Tag{}, result)
	assert.EqualError(t, err, "error")

}

func TestTagUpdate_OK(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT "id" FROM "tags" WHERE deleted_at IS NOT NULL AND normalized_name = `)).
		WithArgs(tag.Name).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "tags" SET "name"=$1,"updated_at"=$2 WHERE "tags"."deleted_at" IS NULL AND "id" = $3`)).
		WithArgs(
			tag.Name,
			sqlmock.AnyArg(),
			tag.ID,
		).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	result, err := r.Update(tag)

	assert.NoError(t, err)
	assert.IsType(t, m.Tag{}, result)
	assert.Equal(t, tag.ID, result.ID)

}

func TestTagUpdate_Err(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT "id" FROM "tags" WHERE deleted_at IS NOT NULL AND normalized_name = `)).
		WithArgs(tag.Name).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "tags" SET "name"=$1,"updated_at"=$2 WHERE "tags"."deleted_at" IS NULL AND "id" = $3`)).
		WithArgs(
			tag.Name,
			sqlmock.AnyArg(),
			tag.ID,
		).WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	result, err := r.Update(tag)

	assert.Error(t, err)
	assert.IsType(t, m.Tag{}, result)
	assert.EqualError(t, err, "error")

}

func TestTagDelete_OK(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "tags" SET "deleted_at"=$1 WHERE "tags"."id" = $2 AND "tags"."deleted_at" IS NULL`)).
		WithArgs(
			sqlmock.AnyArg(),
			tag.ID,
		).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := r.Delete(tag)

	assert.NoError(t, err)
}

func TestTagDelete_Err(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewTagRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "tags" SET "deleted_at"=$1 WHERE "tags"."id" = $2 AND "tags"."deleted_at" IS NULL`)).
		WithArgs(
			sqlmock.AnyArg(),
			tag.ID,
		).WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	err := r.Delete(tag)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")

}

func TestTagCreate_FreesTheNameOfADeletedTag(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	deleted := uuid.New()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT "id" FROM "tags" WHERE deleted_at IS NOT NULL`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(deleted))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM recipe_tags WHERE tag_id IN ($1)`)).
		WithArgs(deleted).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "tags" WHERE id IN ($1)`)).
		WithArgs(deleted).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`INSERT INTO "tags"`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(tag.ID))
	mock.ExpectCommit()

	_, err := NewTagRepository(db).Create(tag)

	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestTagSave_Duplicate(t *testing.T) {
	taken := &pgconn.PgError{Code: "23505"}
	for operation, expect := range map[string]func(sqlmock.Sqlmock){
		"create": func(mock sqlmock.Sqlmock) { mock.ExpectQuery(`INSERT INTO "tags"`).WillReturnError(taken) },
		"update": func(mock sqlmock.Sqlmock) { mock.ExpectExec(`UPDATE "tags"`).WillReturnError(taken) },
	} {
		t.Run(operation, func(t *testing.T) {
			db, mock := co.NewMockDatabase(t)
			r := NewTagRepository(db)
			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT "id" FROM "tags"`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
			expect(mock)
			mock.ExpectRollback()

			save := map[string]func(m.Tag) (m.Tag, error){"create": r.Create, "update": r.Update}[operation]
			_, err := save(tag)

			assert.EqualError(t, err, "duplicate")
		})
	}
}

func TestTagUpdate_NotFound(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT "id" FROM "tags"`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec(`UPDATE "tags"`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	_, err := NewTagRepository(db).Update(tag)

	assert.EqualError(t, err, "not found")
}
