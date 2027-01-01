package repositories

import (
	"errors"
	"testing"
	"time"

	m "notification-service/internal/models"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	sm "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The integration tests run these queries on a real database.
func newRepository(t *testing.T) (*DatabaseRepository, sqlmock.Sqlmock) {
	t.Helper()
	connection, mock, err := sqlmock.New()
	require.NoError(t, err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: connection, PreferSimpleProtocol: true}),
		&gorm.Config{Logger: logger.Discard, SkipDefaultTransaction: true})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()) })
	return NewDatabaseRepository(db), mock
}

func TestList(t *testing.T) {
	t.Parallel()
	r, mock := newRepository(t)
	user, id := uuid.New(), uuid.New()
	mock.ExpectQuery(`SELECT count.* WHERE user_id = \$1`).WithArgs(user).
		WillReturnRows(sqlmock.NewRows([]string{"total", "unread"}).AddRow(12, 3))
	mock.ExpectQuery(`WHERE user_id = \$1 ORDER BY created_at DESC, id DESC LIMIT \$2 OFFSET \$3`).WithArgs(user, 5, 5).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))

	notifications, total, unread, err := r.List(t.Context(), user, sm.PaginationRequest{Page: 2, Limit: 5})

	require.NoError(t, err)
	assert.Equal(t, id, notifications[0].ID)
	assert.EqualValues(t, 12, total)
	assert.EqualValues(t, 3, unread)
}

func TestListFails(t *testing.T) {
	t.Parallel()
	r, mock := newRepository(t)
	mock.ExpectQuery(`SELECT count`).WillReturnError(errors.New("down"))

	_, _, _, err := r.List(t.Context(), uuid.New(), sm.PaginationRequest{})

	assert.EqualError(t, err, "down")
}

func TestMarkRead(t *testing.T) {
	t.Parallel()
	r, mock := newRepository(t)
	now, id, user := time.Now(), uuid.New(), uuid.New()
	for _, rows := range []int64{1, 0} {
		mock.ExpectExec(`UPDATE "notifications" SET "read_at"=COALESCE\(read_at, \$1\) WHERE id = \$2 AND user_id = \$3`).
			WithArgs(now, id, user).WillReturnResult(sqlmock.NewResult(0, rows))

		found, err := r.MarkRead(t.Context(), user, id, now)

		require.NoError(t, err)
		assert.Equal(t, rows == 1, found)
	}

	mock.ExpectExec(`UPDATE "notifications" SET "read_at"=\$1 WHERE user_id = \$2 AND read_at IS NULL`).
		WithArgs(now, user).WillReturnResult(sqlmock.NewResult(0, 4))
	assert.NoError(t, r.MarkAllRead(t.Context(), user, now))
}

func TestCreate(t *testing.T) {
	t.Parallel()
	r, mock := newRepository(t)
	require.NoError(t, r.Create(t.Context(), nil), "without a query")

	mock.ExpectExec(`INSERT INTO "notifications" .* ON CONFLICT \("event_id","user_id"\) DO NOTHING`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	assert.NoError(t, r.Create(t.Context(), []m.Notification{{ID: uuid.New(), Data: []byte(`{}`)}}))
}

func TestToldAboutRecipe(t *testing.T) {
	t.Parallel()
	r, mock := newRepository(t)
	told, err := r.ToldAboutRecipe(t.Context(), m.TypeRecipeShared, uuid.New(), nil, time.Now())
	require.NoError(t, err)
	assert.Empty(t, told)

	user := uuid.New()
	mock.ExpectQuery(`SELECT DISTINCT "user_id" FROM "notifications"`).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(user))
	told, err = r.ToldAboutRecipe(t.Context(), m.TypeRecipeShared, uuid.New(), []uuid.UUID{user}, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{user}, told)
}

func TestDeleteBefore(t *testing.T) {
	t.Parallel()
	r, mock := newRepository(t)
	cutoff := time.Now()
	mock.ExpectExec(`DELETE FROM "notifications" WHERE id IN \(SELECT "id" FROM "notifications" WHERE created_at < \$1 LIMIT \$2\)`).
		WithArgs(cutoff, 10).WillReturnResult(sqlmock.NewResult(0, 7))

	deleted, err := r.DeleteBefore(t.Context(), cutoff, 10)

	require.NoError(t, err)
	assert.Equal(t, 7, deleted)
}

func TestMembers(t *testing.T) {
	t.Parallel()
	r, mock := newRepository(t)
	mock.ExpectExec(`INSERT INTO "household_members" .* ON CONFLICT .* DO UPDATE SET .* WHERE household_members.version < excluded.version`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, r.SaveMember(t.Context(), m.HouseholdMember{HouseholdID: uuid.New(), UserID: uuid.New()}))

	members, err := r.Members(t.Context(), nil)
	require.NoError(t, err)
	assert.Empty(t, members)

	home, user := uuid.New(), uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "household_members" WHERE household_id IN \(\$1\) AND NOT removed`).WithArgs(home).
		WillReturnRows(sqlmock.NewRows([]string{"household_id", "user_id"}).AddRow(home, user))
	members, err = r.Members(t.Context(), []uuid.UUID{home})
	require.NoError(t, err)
	assert.Equal(t, []m.HouseholdMember{{HouseholdID: home, UserID: user}}, members)
}
