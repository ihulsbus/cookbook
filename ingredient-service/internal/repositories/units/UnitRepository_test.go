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
	unit m.Unit = m.Unit{
		ID:        uuid.New(),
		FullName:  "unit",
		ShortName: "u",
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

func TestUnitFindAll_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "units" WHERE "units"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "units" WHERE "units"."deleted_at" IS NULL ORDER BY full_name LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "full_name", "short_name"}).
			AddRow(unit.ID, unit.FullName, unit.ShortName))

	data, total, err := r.FindAll(pagination)

	assert.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, data, 1)
}

func TestUnitFindAll_Empty(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "units" WHERE "units"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "units" WHERE "units"."deleted_at" IS NULL ORDER BY full_name LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "full_name", "short_name"}))

	data, total, err := r.FindAll(pagination)

	assert.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.Len(t, data, 0)
}

func TestUnitFindAll_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "units" WHERE "units"."deleted_at" IS NULL`)).
		WillReturnError(errors.New("error"))

	data, total, err := r.FindAll(pagination)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
	assert.Equal(t, int64(0), total)
	assert.Len(t, data, 0)
}

func TestUnitFindSingle_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "units" WHERE "units"."deleted_at" IS NULL AND "units"."id" = $1 ORDER BY "units"."id" LIMIT $2`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).
			AddRow(
				unit.ID,
				unit.FullName,
			))

	result, err := r.FindSingle(unit)

	assert.NoError(t, err)
	assert.Equal(t, unit, result)
}

func TestUnitFindSingle_NotFoundErr(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "units" WHERE "units"."deleted_at" IS NULL AND "units"."id" = $1 ORDER BY "units"."id" LIMIT $2`)).
		WillReturnRows(&sqlmock.Rows{})

	result, err := r.FindSingle(unit)

	assert.Error(t, err)
	assert.EqualError(t, err, "not found")
	assert.IsType(t, m.Unit{}, result)
}

func TestUnitFindSingle_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "units" WHERE "units"."deleted_at" IS NULL AND "units"."id" = $1 ORDER BY "units"."id" LIMIT $2`)).
		WillReturnError(errors.New("error"))

	result, err := r.FindSingle(unit)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
	assert.Equal(t, m.Unit{}, result)
}

func TestUnitCreate_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "units" ("full_name","short_name","dimension","to_base","created_at","updated_at","deleted_at","id") VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING "id"`)).
		WithArgs(
			unit.FullName,
			unit.ShortName,
			unit.Dimension,
			unit.ToBase,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).
			AddRow(unit.ID))
	mock.ExpectCommit()
	result, err := r.Create(unit)

	assert.NoError(t, err)
	assert.IsType(t, m.Unit{}, result)
}

func TestUnitCreate_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "units" ("full_name","short_name","dimension","to_base","created_at","updated_at","deleted_at","id") VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING "id"`)).
		WithArgs(
			unit.FullName,
			unit.ShortName,
			unit.Dimension,
			unit.ToBase,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	_, err := r.Create(unit)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestUnitUpdate_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "units" SET "full_name"=$1,"short_name"=$2,"dimension"=$3,"to_base"=$4,"updated_at"=$5 WHERE "units"."deleted_at" IS NULL AND "id" = $6`)).
		WithArgs(
			unit.FullName,
			unit.ShortName,
			unit.Dimension,
			unit.ToBase,
			sqlmock.AnyArg(),
			unit.ID,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	result, err := r.Update(unit)

	assert.NoError(t, err)
	assert.IsType(t, m.Unit{}, result)
}

func TestUnitUpdate_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "units" SET "full_name"=$1,"short_name"=$2,"dimension"=$3,"to_base"=$4,"updated_at"=$5 WHERE "units"."deleted_at" IS NULL AND "id" = $6`)).
		WithArgs(
			unit.FullName,
			unit.ShortName,
			unit.Dimension,
			unit.ToBase,
			sqlmock.AnyArg(),
			unit.ID,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	_, err := r.Update(unit)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestUnitUpdate_Duplicate(t *testing.T) {
	db, mock := newMockDatabase(t)

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "units"`).WillReturnError(&pgconn.PgError{Code: pgUniqueViolation})
	mock.ExpectRollback()

	_, err := NewUnitRepository(db).Update(unit)

	assert.EqualError(t, err, "duplicate")
}

func TestUnitDelete_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "units" SET "deleted_at"=$1 WHERE "units"."id" = $2 AND "units"."deleted_at" IS NULL`)).
		WithArgs(
			sqlmock.AnyArg(),
			unit.ID,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := r.Delete(unit)

	assert.NoError(t, err)
}

func TestUnitDelete_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "units" SET "deleted_at"=$1 WHERE "units"."id" = $2 AND "units"."deleted_at" IS NULL`)).
		WithArgs(
			sqlmock.AnyArg(),
			unit.ID,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	err := r.Delete(unit)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestUnitFindByIDs(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewUnitRepository(db)
	a, b := uuid.New(), uuid.New()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "units" WHERE id IN ($1,$2)`)).
		WithArgs(a, b).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(b))

	got, err := r.FindByIDs([]uuid.UUID{a, b})

	assert.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, b, got[0].ID)
	assert.NoError(t, mock.ExpectationsWereMet())
}
