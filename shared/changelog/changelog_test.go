package changelog

import (
	"context"
	"database/sql/driver"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func mockDatabase(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	conn, mock, err := sqlmock.New()
	require.NoError(t, err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()) })
	return db, mock
}

func flour(name, density string) Subject {
	return Subject{Kind: KindIngredient, ID: uuid.MustParse("0197a0aa-0000-7000-8000-000000000001"), Name: name, Values: []Value{{"density", density}, {"weight", "5"}}}
}

func TestRecord(t *testing.T) {
	t.Parallel()
	user := uuid.New()

	tests := []struct {
		name        string
		record      func(*gorm.DB) error
		wantUser    any
		wantName    string
		wantAction  Action
		wantChanges string
	}{
		{"create", func(tx *gorm.DB) error { return RecordCreate(tx, user, flour("Flour", "")) },
			user, "Flour", ActionCreated, `[{"field":"name","new":"Flour"},{"field":"weight","new":"5"}]`},
		{"create by the system", func(tx *gorm.DB) error {
			return RecordCreate(tx, System, Subject{Kind: KindIngredient, ID: flour("", "").ID, Name: "Flour"})
		},
			nil, "Flour", ActionCreated, `[{"field":"name","new":"Flour"}]`},
		{"rename", func(tx *gorm.DB) error { return RecordUpdate(tx, user, flour("Flour", "1"), flour("Wheat flour", "1")) },
			user, "Wheat flour", ActionRenamed, `[{"field":"name","old":"Flour","new":"Wheat flour"}]`},
		{"change", func(tx *gorm.DB) error { return RecordUpdate(tx, user, flour("Flour", "1"), flour("Flour", "0.53")) },
			user, "Flour", ActionChanged, `[{"field":"density","old":"1","new":"0.53"}]`},
		{"rename and clear", func(tx *gorm.DB) error { return RecordUpdate(tx, user, flour("Flour", "1"), flour("Flower", "")) },
			user, "Flower", ActionChanged, `[{"field":"name","old":"Flour","new":"Flower"},{"field":"density","old":"1"}]`},
		{"merge", func(tx *gorm.DB) error { return RecordMerge(tx, user, flour("Flower", "1"), flour("Flour", "")) },
			user, "Flower", ActionMerged, `[{"field":"merged_into","new":"Flour"}]`},
		{"delete", func(tx *gorm.DB) error { return RecordDelete(tx, user, flour("Flour", "1")) },
			user, "Flour", ActionDeleted, `[{"field":"name","old":"Flour"},{"field":"density","old":"1"},{"field":"weight","old":"5"}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db, mock := mockDatabase(t)
			mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "change_log" ("id","kind","subject_id","subject_name","action","user_id","changes","created_at")`)).
				WithArgs(sqlmock.AnyArg(), KindIngredient, flour("", "").ID, tt.wantName, tt.wantAction, tt.wantUser, tt.wantChanges, sqlmock.AnyArg()).
				WillReturnResult(sqlmock.NewResult(0, 1))

			assert.NoError(t, tt.record(db))
		})
	}
}

func TestRecordUpdateWithoutChanges(t *testing.T) {
	t.Parallel()
	db, _ := mockDatabase(t) // expects no statement

	assert.NoError(t, RecordUpdate(db, uuid.New(), flour("Flour", "1"), flour("Flour", "1")))
}

func TestRecordFails(t *testing.T) {
	t.Parallel()
	db, mock := mockDatabase(t)
	mock.ExpectExec(`INSERT INTO "change_log"`).WillReturnError(errors.New("disk full"))

	assert.EqualError(t, RecordCreate(db, System, flour("Flour", "")), "write change log: disk full")
}

func TestList(t *testing.T) {
	t.Parallel()
	subject, user, before := uuid.New(), uuid.New(), uuid.New()
	from, until := time.Unix(1, 0), time.Unix(2, 0)

	tests := []struct {
		name   string
		filter Filter
		sql    string
		args   []any
	}{
		{"everything", Filter{Limit: 5}, `SELECT * FROM "change_log" ORDER BY id DESC LIMIT $1`, []any{5}},
		{"every filter", Filter{Kind: KindTag, SubjectID: subject, UserID: user, From: from, Until: until, Before: before, Limit: 5},
			`WHERE kind = $1 AND subject_id = $2 AND user_id = $3 AND created_at >= $4 AND created_at < $5 AND id < $6 ORDER BY id DESC LIMIT $7`,
			[]any{KindTag, subject, user, from, until, before, 5}},
		{"system", Filter{SystemOnly: true, Limit: 5}, `WHERE user_id IS NULL ORDER BY`, []any{5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db, mock := mockDatabase(t)
			args := make([]driver.Value, len(tt.args))
			for i, arg := range tt.args {
				args[i] = arg
			}
			mock.ExpectQuery(regexp.QuoteMeta(tt.sql)).WithArgs(args...).WillReturnRows(sqlmock.NewRows([]string{"subject_name", "changes"}).AddRow("BBQ", `[{"field":"name","new":"BBQ"}]`))

			entries, err := NewLog(db).List(t.Context(), tt.filter)

			require.NoError(t, err)
			require.Len(t, entries, 1)
			assert.Equal(t, []Change{{Field: "name", New: "BBQ"}}, entries[0].Changes)
		})
	}
}

func TestUsersAndPurge(t *testing.T) {
	t.Parallel()
	db, mock := mockDatabase(t)
	user, cutoff := uuid.New(), time.Unix(1, 0)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT DISTINCT "user_id" FROM "change_log" WHERE user_id IS NOT NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(user))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "change_log" WHERE created_at < $1`)).
		WithArgs(cutoff).WillReturnResult(sqlmock.NewResult(0, 3))

	users, err := NewLog(db).Users(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{user}, users)

	purged, err := NewLog(db).Purge(t.Context(), cutoff)
	require.NoError(t, err)
	assert.Equal(t, int64(3), purged)
}

// daysAgo matches a time that many days before now.
type daysAgo int

func (d daysAgo) Match(value driver.Value) bool {
	at, ok := value.(time.Time)
	return ok && at.Sub(time.Now().AddDate(0, 0, -int(d))).Abs() < time.Minute
}

func TestStartPurgeRetention(t *testing.T) {
	t.Parallel()
	for configured, want := range map[int]daysAgo{10: 10, 0: DefaultRetentionDays, -1: DefaultRetentionDays} {
		db, mock := mockDatabase(t)
		ctx, cancel := context.WithCancel(t.Context())
		mock.ExpectExec(`DELETE FROM "change_log"`).WithArgs(want).WillReturnResult(sqlmock.NewResult(0, 1))

		done := make(chan struct{})
		go func() {
			defer close(done)
			NewLog(db).StartPurge(ctx, nopLogger{}, func() int { return configured })
		}()
		assert.Eventually(t, func() bool { return mock.ExpectationsWereMet() == nil }, time.Second, time.Millisecond, "%d days", configured)
		cancel()
		<-done
	}
}

type nopLogger struct{}

func (nopLogger) Debugf(string, ...any) {}
func (nopLogger) Infof(string, ...any)  {}
func (nopLogger) Warnf(string, ...any)  {}
func (nopLogger) Errorf(string, ...any) {}

type stubLog struct {
	filter Filter
	err    error
}

func (s *stubLog) List(_ context.Context, filter Filter) ([]Entry, error) {
	s.filter = filter
	return []Entry{}, s.err
}

func (s *stubLog) Users(context.Context) ([]uuid.UUID, error) { return []uuid.UUID{}, s.err }

func serve(log Reader, target string) *httptest.ResponseRecorder {
	router := gin.New()
	h := NewHandlers(log, nopLogger{})
	router.GET("/changes", h.List)
	router.GET("/changes/users", h.Users)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func TestFilterRoundTrip(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)

	for _, filter := range []Filter{
		{Limit: 25},
		{Kind: KindCuisine, SystemOnly: true, Limit: 100},
		{SubjectID: uuid.New(), UserID: uuid.New(), Before: uuid.New(), From: at, Until: at.AddDate(0, 0, 1), Limit: 7},
	} {
		log := &stubLog{}
		w := serve(log, "/changes?"+url.Values(filter.Query()).Encode())

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "[]", w.Body.String())
		assert.Equal(t, filter, log.filter)
	}
}

func TestHandlerErrors(t *testing.T) {
	t.Parallel()
	for _, query := range []string{"kind=recipe", "user=x", "subject=x", "before=x", "from=yesterday", "until=x", "limit=x"} {
		assert.Equal(t, http.StatusBadRequest, serve(&stubLog{}, "/changes?"+query).Code, query)
	}
	for _, path := range []string{"/changes", "/changes/users"} {
		w := serve(&stubLog{err: errors.New("secret")}, path)
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.NotContains(t, w.Body.String(), "secret")
	}
	assert.Equal(t, http.StatusOK, serve(&stubLog{}, "/changes/users").Code)
}
