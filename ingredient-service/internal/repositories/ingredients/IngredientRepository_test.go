package repositories

import (
	"errors"
	"log"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	ingredient m.Ingredient = m.Ingredient{
		ID:        uuid.New(),
		Name:      "ingredient",
		CreatedBy: uuid.New(),
	}
)

func newMockDatabase(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {

	var mockDB *gorm.DB

	newLogger := logger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags),
		logger.Config{
			SlowThreshold:             time.Second,
			LogLevel:                  logger.Info,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		},
	)

	sqlMockDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sql mock init failed: %v", err.Error())
	}

	dialector := postgres.New(postgres.Config{
		DSN:                  "sqlmock_db_0",
		DriverName:           "postgres",
		Conn:                 sqlMockDB,
		PreferSimpleProtocol: true,
	})

	mockDB, err = gorm.Open(dialector, &gorm.Config{
		NowFunc: timeFunc,
		Logger:  newLogger,
	})
	if err != nil {
		t.Fatalf("gorm mock init failed: %v", err.Error())
	}

	return mockDB, mock
}

func timeFunc() time.Time {
	time, _ := time.Parse("2006-01-02 15:04", "2023-02-04 18:00")
	return time
}

func TestIngredientFindAll_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ingredients" WHERE "ingredients"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ingredients" WHERE "ingredients"."deleted_at" IS NULL ORDER BY normalized_name LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).
			AddRow(ingredient.ID, ingredient.Name))

	data, total, err := r.FindAll(pagination, "")

	assert.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, data, 1)
}

func TestIngredientFindAll_Empty(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ingredients" WHERE "ingredients"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ingredients" WHERE "ingredients"."deleted_at" IS NULL ORDER BY normalized_name LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))

	data, total, err := r.FindAll(pagination, "")

	assert.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.Len(t, data, 0)
}

func TestIngredientFindAll_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ingredients" WHERE "ingredients"."deleted_at" IS NULL`)).
		WillReturnError(errors.New("error"))

	data, total, err := r.FindAll(pagination, "")

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
	assert.Equal(t, int64(0), total)
	assert.Len(t, data, 0)
}

func TestIngredientFindSingle_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ingredients" WHERE "ingredients"."deleted_at" IS NULL AND "ingredients"."id" = $1 ORDER BY "ingredients"."id" LIMIT $2`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).
			AddRow(
				ingredient.ID,
				ingredient.Name,
			))

	result, err := r.FindSingle(ingredient)

	assert.NoError(t, err)
	assert.Equal(t, ingredient, result)
}

func TestIngredientFindSingle_NotFoundErr(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ingredients" WHERE "ingredients"."deleted_at" IS NULL AND "ingredients"."id" = $1 ORDER BY "ingredients"."id" LIMIT $2`)).
		WillReturnRows(&sqlmock.Rows{})

	result, err := r.FindSingle(ingredient)

	assert.Error(t, err)
	assert.EqualError(t, err, "not found")
	assert.IsType(t, m.Ingredient{}, result)
}

func TestIngredientFindSingle_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ingredients" WHERE "ingredients"."deleted_at" IS NULL AND "ingredients"."id" = $1 ORDER BY "ingredients"."id" LIMIT $2`)).
		WillReturnError(errors.New("error"))

	result, err := r.FindSingle(ingredient)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
	assert.Equal(t, m.Ingredient{}, result)
}

func TestIngredientCreate_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectBegin()
	expectFreeName(mock)
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "ingredients" ("name","density_g_per_ml","grams_per_piece","created_by","created_at","updated_at","deleted_at","id") VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING "id"`)).
		WithArgs(
			ingredient.Name,
			nil,
			nil,
			ingredient.CreatedBy,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			nil,
			sqlmock.AnyArg(),
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).
			AddRow(ingredient.ID))
	mock.ExpectCommit()
	result, err := r.Create(ingredient)

	assert.NoError(t, err)
	assert.IsType(t, m.Ingredient{}, result)
}

func TestIngredientCreate_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectBegin()
	expectFreeName(mock)
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "ingredients" ("name","density_g_per_ml","grams_per_piece","created_by","created_at","updated_at","deleted_at","id") VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING "id"`)).
		WithArgs(
			ingredient.Name,
			nil,
			nil,
			ingredient.CreatedBy,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			nil,
			sqlmock.AnyArg(),
		).WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	_, err := r.Create(ingredient)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestIngredientUpdate_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectBegin()
	expectFreeName(mock)
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "ingredients" SET "name"=$1,"density_g_per_ml"=$2,"grams_per_piece"=$3,"updated_at"=$4 WHERE "ingredients"."deleted_at" IS NULL AND "id" = $5`)).
		WithArgs(
			ingredient.Name,
			nil,
			nil,
			sqlmock.AnyArg(),
			ingredient.ID,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	result, err := r.Update(ingredient)

	assert.NoError(t, err)
	assert.IsType(t, m.Ingredient{}, result)
}

func TestIngredientUpdate_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectBegin()
	expectFreeName(mock)
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "ingredients" SET "name"=$1,"density_g_per_ml"=$2,"grams_per_piece"=$3,"updated_at"=$4 WHERE "ingredients"."deleted_at" IS NULL AND "id" = $5`)).
		WithArgs(
			ingredient.Name,
			nil,
			nil,
			sqlmock.AnyArg(),
			ingredient.ID,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	_, err := r.Update(ingredient)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestIngredientUpdate_Duplicate(t *testing.T) {
	db, mock := newMockDatabase(t)

	mock.ExpectBegin()
	expectFreeName(mock)
	mock.ExpectExec(`UPDATE "ingredients"`).WillReturnError(&pgconn.PgError{Code: pgUniqueViolation})
	mock.ExpectRollback()

	_, err := NewIngredientRepository(db).Update(ingredient)

	assert.EqualError(t, err, "duplicate")
}

func TestIngredientSearch(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)
	const where = `WHERE normalized_name LIKE $1 AND "ingredients"."deleted_at" IS NULL`

	mock.ExpectQuery(`SELECT lower`).WithArgs("50% Fat").WillReturnRows(sqlmock.NewRows([]string{"lower"}).AddRow("50% fat"))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ingredients" ` + where)).
		WithArgs(`%50\% fat%`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ingredients" `+where+` ORDER BY normalized_name LIMIT $2`)).
		WithArgs(`%50\% fat%`, 25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(ingredient.ID, ingredient.Name))

	data, total, err := r.FindAll(m.NormalizePagination(1, 25), "50% Fat")

	assert.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, data, 1)
}

func TestIngredientFindSuggestions(t *testing.T) {
	db, mock := newMockDatabase(t)

	mock.ExpectQuery(`SELECT lower`).WithArgs("Tom").WillReturnRows(sqlmock.NewRows([]string{"lower"}).AddRow("tom"))
	mock.ExpectQuery(`SELECT \* FROM "ingredients" WHERE \(normalized_name LIKE .* ORDER BY starts_with`).
		WithArgs("%tom%", "tom", "tom", "tom", 10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(ingredient.ID, "tomato"))

	data, err := NewIngredientRepository(db).FindSuggestions("Tom", 10)

	assert.NoError(t, err)
	assert.Len(t, data, 1)
}

func TestIngredientNormalizeErr(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)
	for range 2 {
		mock.ExpectQuery(`SELECT lower`).WillReturnError(errors.New("error"))
	}

	_, _, err := r.FindAll(m.NormalizePagination(1, 25), "x")
	assert.EqualError(t, err, "error")
	_, err = r.FindSuggestions("x", 10)
	assert.EqualError(t, err, "error")
}

// expectFreeName expects the removal of a deleted ingredient with the same name.
func expectFreeName(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT lower`).WithArgs(ingredient.Name).WillReturnRows(sqlmock.NewRows([]string{"lower"}).AddRow(ingredient.Name))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "ingredients" WHERE deleted_at IS NOT NULL AND normalized_name = $1`)).
		WithArgs(ingredient.Name).
		WillReturnResult(sqlmock.NewResult(0, 0))
}

func TestIngredientDelete_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "ingredients" SET "deleted_at"=$1 WHERE "ingredients"."id" = $2 AND "ingredients"."deleted_at" IS NULL`)).
		WithArgs(
			sqlmock.AnyArg(),
			ingredient.ID,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := r.Delete(ingredient)

	assert.NoError(t, err)
}

func TestIngredientDelete_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "ingredients" SET "deleted_at"=$1 WHERE "ingredients"."id" = $2 AND "ingredients"."deleted_at" IS NULL`)).
		WithArgs(
			sqlmock.AnyArg(),
			ingredient.ID,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	err := r.Delete(ingredient)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestIngredientFindByIDs(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewIngredientRepository(db)
	a, b := uuid.New(), uuid.New()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ingredients" WHERE id IN ($1,$2)`)).
		WithArgs(a, b).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(b))

	got, err := r.FindByIDs([]uuid.UUID{a, b})

	assert.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, b, got[0].ID)
	assert.NoError(t, mock.ExpectationsWereMet())
}
