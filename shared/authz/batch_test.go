package authz

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"

	"github.com/ihulsbus/cookbook/shared/oidc"
)

const filterReadableSQL = `SELECT * FROM "recipe_accesses" WHERE recipe_id IN ($1,$2,$3,$4,$5)`

func TestFilterReadable(t *testing.T) {
	db, mock := newMockDatabase(t)
	a := NewAuthorizer(db, loggerMock{})

	own, private, shared, deleted, unknown := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	principal := &oidc.Principal{UserID: "me", Groups: []string{"household"}}

	// Returned out of order: the result must follow the requested order.
	mock.ExpectQuery(regexp.QuoteMeta(filterReadableSQL)).
		WithArgs(own, private, shared, deleted, unknown).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_id", "owner_id", "visibility", "shares", "deleted"}).
			AddRow(shared, "other", "private", sharesJSON(t, []rmq.ShareEntry{{TargetType: "group", TargetID: "household", Permission: "read"}}), false).
			AddRow(private, "other", "private", nil, false).
			AddRow(deleted, "me", "private", nil, true).
			AddRow(own, "me", "private", nil, false))

	got, err := a.FilterReadable(context.Background(), principal, []uuid.UUID{own, private, shared, deleted, unknown})

	assert.NoError(t, err)
	assert.Equal(t, []uuid.UUID{own, shared}, got)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// A recipe created moments ago is resolved through the fallback, but only a
// bounded number of unknown IDs may trigger it.
func TestFilterReadable_BoundedFallback(t *testing.T) {
	db, mock := newMockDatabase(t)
	a := NewAuthorizer(db, loggerMock{})

	ids := make([]uuid.UUID, maxBatchFallbacks+3)
	for i := range ids {
		ids[i] = uuid.New()
	}

	calls := 0
	a.SetMissFallback(func(_ context.Context, id uuid.UUID) error {
		calls++
		if id != ids[0] {
			return errors.New("unknown recipe")
		}
		mock.ExpectQuery("SELECT").WithArgs(id, 1).WillReturnRows(
			sqlmock.NewRows([]string{"recipe_id", "owner_id", "visibility"}).AddRow(id, "me", "private"))
		return nil
	})

	empty := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"recipe_id"}) }
	mock.MatchExpectationsInOrder(false)
	mock.ExpectQuery(regexp.QuoteMeta("recipe_id IN")).WillReturnRows(empty())
	for _, id := range ids[:maxBatchFallbacks] {
		mock.ExpectQuery(regexp.QuoteMeta("recipe_id = $1")).WithArgs(id, 1).WillReturnRows(empty())
	}

	got, err := a.FilterReadable(context.Background(), &oidc.Principal{UserID: "me"}, ids)

	assert.NoError(t, err)
	assert.Equal(t, []uuid.UUID{ids[0]}, got)
	assert.Equal(t, maxBatchFallbacks, calls)
}

func TestFilterReadable_NoIDs(t *testing.T) {
	db, mock := newMockDatabase(t)

	got, err := NewAuthorizer(db, loggerMock{}).FilterReadable(context.Background(), &oidc.Principal{UserID: "me"}, nil)

	assert.NoError(t, err)
	assert.Empty(t, got)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestFilterReadable_Errors(t *testing.T) {
	id := uuid.New()
	principal := &oidc.Principal{UserID: "me"}

	t.Run("database error", func(t *testing.T) {
		db, mock := newMockDatabase(t)
		mock.ExpectQuery("SELECT").WillReturnError(errors.New("boom"))

		_, err := NewAuthorizer(db, loggerMock{}).FilterReadable(context.Background(), principal, []uuid.UUID{id})
		assert.EqualError(t, err, "boom")
	})

	t.Run("corrupt shares deny rather than allow", func(t *testing.T) {
		db, mock := newMockDatabase(t)
		mock.ExpectQuery("SELECT").WillReturnRows(sqlmock.NewRows([]string{"recipe_id", "owner_id", "visibility", "shares"}).
			AddRow(id, "other", "private", []byte("{")))

		got, err := NewAuthorizer(db, loggerMock{}).FilterReadable(context.Background(), principal, []uuid.UUID{id})
		assert.Error(t, err)
		assert.Empty(t, got)
	})
}

func TestReadableRecipes(t *testing.T) {
	db, mock := newMockDatabase(t)

	mock.ExpectQuery(regexp.QuoteMeta(
		`SELECT * FROM "things" WHERE recipe_id IN (SELECT "recipe_id" FROM "recipe_accesses" WHERE NOT deleted AND (owner_id = $1 OR visibility = $2 OR shares @> $3::jsonb OR shares @> $4::jsonb))`)).
		WithArgs("me", "public",
			`[{"target_id":"me","target_type":"user"}]`,
			`[{"target_id":"household","target_type":"group"}]`).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_id"}))

	readable, err := ReadableRecipes(db, &oidc.Principal{UserID: "me", Groups: []string{"household"}})
	assert.NoError(t, err)

	var rows []map[string]interface{}
	assert.NoError(t, db.Session(&gorm.Session{}).Table("things").Where("recipe_id IN (?)", readable).Find(&rows).Error)
	assert.NoError(t, mock.ExpectationsWereMet())
}
