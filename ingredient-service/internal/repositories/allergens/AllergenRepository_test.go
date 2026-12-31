package repositories

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var errDatabase = errors.New("connection lost")

func newMock(t *testing.T) (*AllergenRepository, sqlmock.Sqlmock) {
	t.Helper()
	conn, mock, err := sqlmock.New()
	require.NoError(t, err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()) })
	return NewAllergenRepository(db), mock
}

func rows(id uuid.UUID, states ...string) *sqlmock.Rows {
	found := sqlmock.NewRows([]string{"ingredient_id", "allergen", "state"})
	for i := 0; i < len(states); i += 2 {
		found.AddRow(id, states[i], states[i+1])
	}
	return found
}

func TestUpdateStoresOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	id, admin := uuid.New(), uuid.New()
	for _, by := range []uuid.UUID{admin, changelog.System} {
		r, mock := newMock(t)
		var changedBy any
		if by == admin {
			changedBy = admin
		}
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM "ingredients" .* FOR UPDATE`).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(id, "butter"))
		mock.ExpectQuery(`SELECT \* FROM "ingredient_allergens"`).WithArgs(id).WillReturnRows(rows(id, "milk", "free", "nuts", "free", "eggs", "free"))
		mock.ExpectExec(`DELETE FROM "ingredient_allergens" WHERE ingredient_id = \$1 AND allergen IN \(\$2\)`).WithArgs(id, "nuts").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`INSERT INTO "ingredient_allergens" .* ON CONFLICT`).WithArgs(id, "milk", "contains", changedBy, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`INSERT INTO "change_log`).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		got, err := r.Update(id, by, func(current m.AllergenStates) m.AllergenStates {
			assert.Equal(t, m.AllergenStates{"milk": m.AllergenFree, "nuts": m.AllergenFree, "eggs": m.AllergenFree}, current)
			return m.AllergenStates{"milk": m.AllergenContains, "eggs": m.AllergenFree}
		})

		require.NoError(t, err)
		assert.Equal(t, m.AllergenContains, got.Of("milk"))
	}
}

func TestUpdateFailures(t *testing.T) {
	t.Parallel()
	for want, databaseErr := range map[string]error{"not found": gorm.ErrRecordNotFound, "connection lost": errDatabase} {
		r, mock := newMock(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM "ingredients"`).WillReturnError(databaseErr)
		mock.ExpectRollback()

		_, err := r.Update(uuid.New(), uuid.New(), func(current m.AllergenStates) m.AllergenStates { return current })

		assert.EqualError(t, err, want)
	}
}

func TestQueriesReturnErrors(t *testing.T) {
	t.Parallel()
	requester := &oidc.Principal{UserID: uuid.NewString()}
	r, mock := newMock(t)
	mock.ExpectQuery(`ingredient_allergens`).WillReturnError(errDatabase)
	mock.ExpectQuery(`amounts`).WillReturnError(errDatabase)
	mock.ExpectQuery(`recipe_accesses`).WillReturnError(errDatabase)

	_, err := r.FindByIngredients([]uuid.UUID{uuid.New()})
	assert.ErrorIs(t, err, errDatabase)
	_, err = r.FindAmounts([]uuid.UUID{uuid.New()})
	assert.ErrorIs(t, err, errDatabase)
	_, err = r.FindRecipesWithout(requester, []m.Allergen{"milk"}, false)
	assert.ErrorIs(t, err, errDatabase)
}
