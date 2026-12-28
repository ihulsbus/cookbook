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
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	amount m.Amount = m.Amount{
		RecipeID:     uuid.New(),
		IngredientID: uuid.New(),
		Quantity:     decimal.RequireFromString("0.0025"),
		Section:      "For the topping",
		UnitID:       uuid.NullUUID{UUID: uuid.New(), Valid: true},
		Note:         "finely chopped",
		Position:     1,
		Optional:     true,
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
	timestamp, _ := time.Parse("2006-01-02 15:04", "2023-02-04 18:00")
	return timestamp
}

func TestAmountFind_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewAmountRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "amounts" WHERE recipe_id = $1`)).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_id", "ingredient_id", "section", "quantity", "unit_id", "note", "position", "optional"}).
			AddRow(
				amount.RecipeID,
				amount.IngredientID,
				amount.Section,
				amount.Quantity,
				amount.UnitID,
				amount.Note,
				amount.Position,
				amount.Optional,
			))

	result, err := r.Find(amount.RecipeID)

	var expectedResponse []m.Amount
	expectedResponse = append(expectedResponse, amount)

	assert.NoError(t, err)
	assert.Equal(t, &expectedResponse, result)
}

func TestAmountFind_NotFoundErr(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewAmountRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "amounts" WHERE recipe_id = $1`)).
		WillReturnError(errors.New("not found"))

	result, err := r.Find(amount.RecipeID)

	assert.Error(t, err)
	assert.EqualError(t, err, "not found")
	assert.IsType(t, &[]m.Amount{}, result)
}

func TestAmountFind_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewAmountRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "amounts" WHERE recipe_id = $1`)).
		WillReturnError(errors.New("error"))

	_, err := r.Find(amount.RecipeID)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestAmountCreate_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewAmountRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "amounts" ("recipe_id","ingredient_id","section","quantity","unit_id","note","position","optional") VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`)).
		WithArgs(
			amount.RecipeID,
			amount.IngredientID,
			amount.Section,
			amount.Quantity,
			amount.UnitID,
			amount.Note,
			amount.Position,
			amount.Optional,
		).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	var createRequest []m.Amount
	createRequest = append(createRequest, amount)
	result, err := r.Create(&createRequest)

	assert.NoError(t, err)
	assert.IsType(t, &[]m.Amount{}, result)
}

func TestAmountCreate_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewAmountRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "amounts" ("recipe_id","ingredient_id","section","quantity","unit_id","note","position","optional") VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`)).
		WithArgs(
			amount.RecipeID,
			amount.IngredientID,
			amount.Section,
			amount.Quantity,
			amount.UnitID,
			amount.Note,
			amount.Position,
			amount.Optional,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	var createRequest []m.Amount
	createRequest = append(createRequest, amount)
	_, err := r.Create(&createRequest)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestAmountDelete_OK(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewAmountRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "amounts" WHERE (recipe_id = $1 AND ingredient_id = $2) AND ("amounts"."recipe_id","amounts"."ingredient_id","amounts"."section") IN (($3,$4,$5))`)).
		WithArgs(
			amount.RecipeID,
			amount.IngredientID,
			amount.RecipeID,
			amount.IngredientID,
			amount.Section,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := r.Delete(amount)

	assert.NoError(t, err)
}

func TestAmountDelete_Err(t *testing.T) {
	db, mock := newMockDatabase(t)
	r := NewAmountRepository(db)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "amounts" WHERE (recipe_id = $1 AND ingredient_id = $2) AND ("amounts"."recipe_id","amounts"."ingredient_id","amounts"."section") IN (($3,$4,$5))`)).
		WithArgs(
			amount.RecipeID,
			amount.IngredientID,
			amount.RecipeID,
			amount.IngredientID,
			amount.Section,
		).
		WillReturnError(errors.New("error"))
	mock.ExpectRollback()

	err := r.Delete(amount)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

func TestAmountCountRecipesUsing(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	tests := []struct {
		name    string
		column  string
		count   func(r *AmountRepository) (int64, error)
		dbErr   error
		want    int64
		wantErr bool
	}{
		{name: "ingredient in use", column: "ingredient_id", count: func(r *AmountRepository) (int64, error) { return r.CountRecipesUsingIngredient(id) }, want: 4},
		{name: "unit unused", column: "unit_id", count: func(r *AmountRepository) (int64, error) { return r.CountRecipesUsingUnit(id) }, want: 0},
		{name: "query fails", column: "unit_id", count: func(r *AmountRepository) (int64, error) { return r.CountRecipesUsingUnit(id) }, dbErr: errors.New("db down"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db, mock := newMockDatabase(t)
			r := NewAmountRepository(db)

			q := mock.ExpectQuery(`SELECT COUNT\(DISTINCT\("recipe_id"\)\) FROM "amounts" WHERE ` + tt.column + ` = \$1`).WithArgs(id)
			if tt.dbErr != nil {
				q.WillReturnError(tt.dbErr)
			} else {
				q.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(tt.want))
			}

			got, err := tt.count(r)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestAmountReplace(t *testing.T) {
	const deleteSQL = `DELETE FROM "amounts" WHERE recipe_id = $1`
	recipeID := uuid.New()

	t.Run("deletes then inserts in one transaction", func(t *testing.T) {
		db, mock := newMockDatabase(t)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(deleteSQL)).WithArgs(recipeID).WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "amounts"`)).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		assert.NoError(t, NewAmountRepository(db).Replace(recipeID, []m.Amount{{RecipeID: recipeID, IngredientID: uuid.New()}}))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("an empty set only deletes", func(t *testing.T) {
		db, mock := newMockDatabase(t)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(deleteSQL)).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		assert.NoError(t, NewAmountRepository(db).Replace(recipeID, nil))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("a failure rolls back", func(t *testing.T) {
		db, mock := newMockDatabase(t)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(deleteSQL)).WillReturnError(errors.New("boom"))
		mock.ExpectRollback()

		assert.EqualError(t, NewAmountRepository(db).Replace(recipeID, nil), "boom")
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

// What the statement does is tested against a real database in
// integration-tests.
func TestMigrateSections(t *testing.T) {
	for name, dbErr := range map[string]error{"succeeds": nil, "reports a failure": errors.New("boom")} {
		t.Run(name, func(t *testing.T) {
			db, mock := newMockDatabase(t)
			exec := mock.ExpectExec(regexp.QuoteMeta(`ADD PRIMARY KEY (recipe_id, ingredient_id, section)`))
			if dbErr != nil {
				exec.WillReturnError(dbErr)
			} else {
				exec.WillReturnResult(sqlmock.NewResult(0, 0))
			}

			assert.Equal(t, dbErr, MigrateSections(db))
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
