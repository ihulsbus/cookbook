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
	"github.com/stretchr/testify/assert"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	image m.ImageData = m.ImageData{
		ID:         uuid.New(),
		EntityType: "recipe",
		EntityID:   uuid.New(),
		Size:       1,
		Type:       "image/jpeg",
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

func TestImageFindAll_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "images" WHERE "images"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "images" WHERE "images"."deleted_at" IS NULL LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "entity_type", "entity_id", "size", "type"}).
			AddRow(
				image.ID,
				image.EntityType,
				image.EntityID,
				image.Size,
				image.Type,
			))

	data, total, err := r.FindAll(pagination)

	assert.NoError(t, err)
	assert.Len(t, data, 1)
	assert.Equal(t, int64(1), total)
}

func TestImageFindAll_Empty(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "images" WHERE "images"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "images" WHERE "images"."deleted_at" IS NULL LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "entity_type", "entity_id", "size", "type"}))

	data, total, err := r.FindAll(pagination)

	assert.NoError(t, err)
	assert.Len(t, data, 0)
	assert.Equal(t, int64(0), total)
}

func TestImageFindAll_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)
	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "images" WHERE "images"."deleted_at" IS NULL`)).
		WillReturnError(errors.New("error"))

	data, total, err := r.FindAll(pagination)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
	assert.Len(t, data, 0)
	assert.Equal(t, int64(0), total)
}

func TestImageFind_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "images" WHERE ("images"."id" = $1 AND "images"."entity_type" = $2 AND "images"."entity_id" = $3) AND "images"."deleted_at" IS NULL ORDER BY "images"."id" LIMIT $4`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "entity_type", "entity_id", "size", "type"}).
			AddRow(
				image.ID,
				image.EntityType,
				image.EntityID,
				image.Size,
				image.Type,
			))

	result, err := r.Find(image)

	assert.NoError(t, err)
	assert.Equal(t, image, result)
}

func TestImageFind_NotFoundErr(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "images" WHERE ("images"."id" = $1 AND "images"."entity_type" = $2 AND "images"."entity_id" = $3) AND "images"."deleted_at" IS NULL ORDER BY "images"."id" LIMIT $4`)).
		WillReturnRows(&sqlmock.Rows{})

	result, err := r.Find(image)

	assert.Error(t, err)
	assert.EqualError(t, err, "not found")
	assert.IsType(t, m.ImageData{}, result)
}

func TestImageFind_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "images" WHERE ("images"."id" = $1 AND "images"."entity_type" = $2 AND "images"."entity_id" = $3) AND "images"."deleted_at" IS NULL ORDER BY "images"."id" LIMIT $4`)).
		WillReturnError(errors.New("error"))

	result, err := r.Find(image)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
	assert.Equal(t, m.ImageData{}, result)
}

func TestImageCreate_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "images" ("entity_type","entity_id","size","type","created_at","updated_at","deleted_at","id") VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING "id"`)).
		WithArgs(
			image.EntityType,
			image.EntityID,
			image.Size,
			image.Type,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			nil,
			image.ID,
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).
			AddRow(image.ID))
	mock.ExpectCommit()
	result, err := r.Create(image)

	assert.NoError(t, err)
	assert.IsType(t, m.ImageData{}, result)
}

func TestImageCreate_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "images" ("entity_type","entity_id","size","type","created_at","updated_at","deleted_at","id") VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING "id"`)).
		WithArgs(
			image.EntityType,
			image.EntityID,
			image.Size,
			image.Type,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			nil,
			image.ID,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	_, err := r.Create(image)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestImageUpdate_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "images" SET "entity_type"=$1,"entity_id"=$2,"size"=$3,"type"=$4,"updated_at"=$5 WHERE "images"."deleted_at" IS NULL AND "id" = $6`)).
		WithArgs(
			image.EntityType,
			image.EntityID,
			image.Size,
			image.Type,
			sqlmock.AnyArg(),
			image.ID,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	result, err := r.Update(image)

	assert.NoError(t, err)
	assert.IsType(t, m.ImageData{}, result)
}

func TestImageUpdate_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "images" SET "entity_type"=$1,"entity_id"=$2,"size"=$3,"type"=$4,"updated_at"=$5 WHERE "images"."deleted_at" IS NULL AND "id" = $6`)).
		WithArgs(
			image.EntityType,
			image.EntityID,
			image.Size,
			image.Type,
			sqlmock.AnyArg(),
			image.ID,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	_, err := r.Update(image)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestImageDelete_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "images" SET "deleted_at"=$1 WHERE "images"."id" = $2 AND "images"."deleted_at" IS NULL`)).
		WithArgs(
			sqlmock.AnyArg(),
			image.ID,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := r.Delete(image)

	assert.NoError(t, err)
}

func TestImageDelete_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewDatabaseRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "images" SET "deleted_at"=$1 WHERE "images"."id" = $2 AND "images"."deleted_at" IS NULL`)).
		WithArgs(
			sqlmock.AnyArg(),
			image.ID,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	err := r.Delete(image)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

// Looking an image up by entity must filter on that entity: it used to return
// whichever image came first in the table.
func TestImageFind_ByEntity(t *testing.T) {
	db, mock := newMockDatabase(t)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "images" WHERE ("images"."entity_type" = $1 AND "images"."entity_id" = $2) AND "images"."deleted_at" IS NULL ORDER BY "images"."id" LIMIT $3`)).
		WithArgs(image.EntityType, image.EntityID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(image.ID))

	got, err := NewDatabaseRepository(db).Find(m.ImageData{EntityType: image.EntityType, EntityID: image.EntityID})

	assert.NoError(t, err)
	assert.Equal(t, image.ID, got.ID)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestImageFind_NothingToFilterOn(t *testing.T) {
	db, mock := newMockDatabase(t)

	_, err := NewDatabaseRepository(db).Find(m.ImageData{EntityType: "recipe"})

	assert.EqualError(t, err, "not found")
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestImageFindByEntities(t *testing.T) {
	db, mock := newMockDatabase(t)
	a, b := uuid.New(), uuid.New()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "images" WHERE (entity_type = $1 AND entity_id IN ($2,$3)) AND "images"."deleted_at" IS NULL ORDER BY id`)).
		WithArgs("recipe", a, b).
		WillReturnRows(sqlmock.NewRows([]string{"id", "entity_id"}).AddRow(uuid.New(), a))

	got, err := NewDatabaseRepository(db).FindByEntities("recipe", []uuid.UUID{a, b})

	assert.NoError(t, err)
	assert.Len(t, got, 1)
	assert.NoError(t, mock.ExpectationsWereMet())
}
