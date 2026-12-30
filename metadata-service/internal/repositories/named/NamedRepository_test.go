package repositories

import (
	"errors"
	"regexp"
	"testing"

	co "metadata-service/internal/common/test"
	"metadata-service/internal/named"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	bbq      = named.Entry{ID: uuid.MustParse("0197a0aa-0000-7000-8000-000000000001"), Name: "BBQ"}
	barbecue = named.Entry{ID: uuid.MustParse("0197a0aa-0000-7000-8000-000000000002"), Name: "Barbecue"}
	user     = uuid.New()

	errDB     = errors.New("db down")
	duplicate = &pgconn.PgError{Code: pgUniqueViolation}
)

func setUp(t *testing.T, kind named.Kind) (*NamedRepository, sqlmock.Sqlmock) {
	t.Helper()
	db, mock := co.NewMockDatabase(t)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()) })
	return NewNamedRepository(db, kind), mock
}

func rows(entries ...named.Entry) *sqlmock.Rows {
	result := sqlmock.NewRows([]string{"id", "name"})
	for _, entry := range entries {
		result.AddRow(entry.ID, entry.Name)
	}
	return result
}

func expectLock(mock sqlmock.Sqlmock, table string, found ...named.Entry) {
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "` + table + `" WHERE id = $1 AND "` + table + `"."deleted_at" IS NULL LIMIT $2 FOR UPDATE`)).
		WillReturnRows(rows(found...))
}

func expectFreeName(mock sqlmock.Sqlmock, table, name string) {
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "` + table + `" SET "name"=id::text WHERE deleted_at IS NOT NULL AND normalized_name = lower(`)).
		WithArgs(name).WillReturnResult(sqlmock.NewResult(0, 0))
}

func expectLog(mock sqlmock.Sqlmock, kind changelog.Kind, entry named.Entry, action changelog.Action, changes string) *sqlmock.ExpectedExec {
	return mock.ExpectExec(`INSERT INTO "change_log"`).
		WithArgs(sqlmock.AnyArg(), kind, entry.ID, entry.Name, action, user, changes, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
}

func TestFindAll(t *testing.T) {
	r, mock := setUp(t, named.Cuisine)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "cuisine_types" WHERE "cuisine_types"."deleted_at" IS NULL`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(7))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "cuisine_types" WHERE "cuisine_types"."deleted_at" IS NULL ORDER BY normalized_name LIMIT $1 OFFSET $2`)).
		WithArgs(5, 5).WillReturnRows(rows(bbq))

	entries, total, err := r.FindAll(m.NormalizePagination(2, 5))

	require.NoError(t, err)
	assert.Equal(t, int64(7), total)
	assert.Equal(t, []named.Entry{bbq}, entries)
}

func TestFindAllFails(t *testing.T) {
	r, mock := setUp(t, named.Tag)
	mock.ExpectQuery(`SELECT count`).WillReturnError(errDB)
	mock.ExpectQuery(`SELECT count`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(7))
	mock.ExpectQuery(`SELECT \*`).WillReturnError(errDB)

	for range 2 {
		_, _, err := r.FindAll(m.NormalizePagination(1, 5))
		assert.Equal(t, errDB, err)
	}
}

func TestFindOne(t *testing.T) {
	r, mock := setUp(t, named.Tag)
	mock.ExpectQuery(regexp.QuoteMeta(`FROM "tags" WHERE id = $1`)).WillReturnRows(rows(bbq))
	mock.ExpectQuery(regexp.QuoteMeta(`FROM "tags" WHERE id = $1`)).WillReturnRows(rows())
	mock.ExpectQuery(regexp.QuoteMeta(`FROM "tags" WHERE normalized_name = lower(`)).WithArgs("bbq", 1).WillReturnRows(rows(bbq))

	found, err := r.FindSingle(bbq.ID)
	require.NoError(t, err)
	assert.Equal(t, bbq, found)
	_, err = r.FindSingle(bbq.ID)
	assert.Equal(t, named.ErrNotFound, err)
	found, err = r.FindByName("bbq")
	require.NoError(t, err)
	assert.Equal(t, bbq, found)
}

func TestCountRecipes(t *testing.T) {
	r, mock := setUp(t, named.Category)
	const query = `SELECT category_id AS id, count(*) AS count FROM "recipe_categories" WHERE category_id IN ($1,$2) GROUP BY "category_id"`
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(bbq.ID, barbecue.ID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "count"}).AddRow(bbq.ID, 3))
	mock.ExpectQuery(regexp.QuoteMeta(query)).WillReturnError(errDB)

	counts, err := r.CountRecipes([]uuid.UUID{bbq.ID, barbecue.ID})
	require.NoError(t, err)
	assert.Equal(t, map[uuid.UUID]int64{bbq.ID: 3}, counts)
	_, err = r.CountRecipes([]uuid.UUID{bbq.ID, barbecue.ID})
	assert.Equal(t, errDB, err)
}

func TestCreate(t *testing.T) {
	r, mock := setUp(t, named.Tag)
	mock.ExpectBegin()
	expectFreeName(mock, "tags", "BBQ")
	mock.ExpectExec(`INSERT INTO "tags"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO "change_log"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	created, err := r.Create("BBQ", user)

	require.NoError(t, err)
	assert.Equal(t, "BBQ", created.Name)
	assert.NotEqual(t, uuid.Nil, created.ID)
}

func TestCreateIsRolledBack(t *testing.T) {
	for _, tt := range []struct {
		name string
		fail func(sqlmock.Sqlmock)
		want string
	}{
		{"name is taken", func(mock sqlmock.Sqlmock) {
			expectFreeName(mock, "tags", "BBQ")
			mock.ExpectExec(`INSERT INTO "tags"`).WillReturnError(duplicate)
		}, "duplicate"},
		{"freeing the name fails", func(mock sqlmock.Sqlmock) {
			mock.ExpectExec(`UPDATE "tags"`).WillReturnError(errDB)
		}, "db down"},
		{"logging fails", func(mock sqlmock.Sqlmock) {
			expectFreeName(mock, "tags", "BBQ")
			mock.ExpectExec(`INSERT INTO "tags"`).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec(`INSERT INTO "change_log"`).WillReturnError(errDB)
		}, "write change log: db down"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, mock := setUp(t, named.Tag)
			mock.ExpectBegin()
			tt.fail(mock)
			mock.ExpectRollback()

			created, err := r.Create("BBQ", user)

			assert.EqualError(t, err, tt.want)
			assert.Equal(t, named.Entry{}, created)
		})
	}
}

func TestRename(t *testing.T) {
	r, mock := setUp(t, named.Tag)
	renamed := named.Entry{ID: bbq.ID, Name: "Grill"}
	mock.ExpectBegin()
	expectLock(mock, "tags", bbq)
	expectFreeName(mock, "tags", "Grill")
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "tags" SET "name"=$1,"updated_at"=$2 WHERE "tags"."deleted_at" IS NULL AND "id" = $3`)).
		WithArgs("Grill", sqlmock.AnyArg(), bbq.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	expectLog(mock, changelog.KindTag, renamed, changelog.ActionRenamed, `[{"field":"name","old":"BBQ","new":"Grill"}]`)
	mock.ExpectCommit()

	got, err := r.Rename(bbq.ID, "Grill", user)

	require.NoError(t, err)
	assert.Equal(t, renamed.ConvertToDTO(), got.ConvertToDTO())
}

func TestRenameFails(t *testing.T) {
	r, mock := setUp(t, named.Tag)
	mock.ExpectBegin()
	expectLock(mock, "tags")
	mock.ExpectRollback()
	mock.ExpectBegin()
	expectLock(mock, "tags", bbq)
	expectFreeName(mock, "tags", "Barbecue")
	mock.ExpectExec(`UPDATE "tags"`).WillReturnError(duplicate)
	mock.ExpectRollback()

	_, err := r.Rename(bbq.ID, "Barbecue", user)
	assert.Equal(t, named.ErrNotFound, err)
	_, err = r.Rename(bbq.ID, "Barbecue", user)
	assert.Equal(t, named.ErrDuplicate, err)
}

func TestDelete(t *testing.T) {
	r, mock := setUp(t, named.Category)
	mock.ExpectBegin()
	expectLock(mock, "categories", bbq)
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "categories" SET "deleted_at"=$1 WHERE "categories"."id" = $2`)).
		WithArgs(sqlmock.AnyArg(), bbq.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	expectLog(mock, changelog.KindCategory, bbq, changelog.ActionDeleted, `[{"field":"name","old":"BBQ"}]`)
	mock.ExpectCommit()

	assert.NoError(t, r.Delete(bbq.ID, user))
}

func TestDeleteRequiredKind(t *testing.T) {
	r, mock := setUp(t, named.Cuisine)
	count := func(n int) {
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "recipe_metadata" WHERE cuisine_type_id IN ($1)`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "count"}).AddRow(bbq.ID, n))
	}
	mock.ExpectBegin()
	expectLock(mock, "cuisine_types", bbq)
	count(2)
	mock.ExpectRollback()
	mock.ExpectBegin()
	expectLock(mock, "cuisine_types", bbq)
	count(0)
	mock.ExpectExec(`UPDATE "cuisine_types"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO "change_log"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	assert.Equal(t, &named.InUseError{Kind: named.Cuisine, RecipeCount: 2}, r.Delete(bbq.ID, user))
	assert.NoError(t, r.Delete(bbq.ID, user))
}

func expectLockBoth(mock sqlmock.Sqlmock, table string, found ...named.Entry) {
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "` + table + `" WHERE id IN ($1,$2) AND "` + table + `"."deleted_at" IS NULL ORDER BY id FOR UPDATE`)).
		WillReturnRows(rows(found...))
}

func TestMerge(t *testing.T) {
	for _, tt := range []struct {
		name string
		kind named.Kind
		move func(sqlmock.Sqlmock)
	}{
		{"links", named.Tag, func(mock sqlmock.Sqlmock) {
			mock.ExpectExec(`INSERT INTO recipe_tags .* ON CONFLICT DO NOTHING`).WithArgs(barbecue.ID, bbq.ID).WillReturnResult(sqlmock.NewResult(0, 2))
			mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM recipe_tags WHERE tag_id = $1`)).WithArgs(bbq.ID).WillReturnResult(sqlmock.NewResult(0, 3))
		}},
		{"a column", named.Cuisine, func(mock sqlmock.Sqlmock) {
			mock.ExpectExec(regexp.QuoteMeta(`UPDATE recipe_metadata SET cuisine_type_id = $1 WHERE cuisine_type_id = $2`)).
				WithArgs(barbecue.ID, bbq.ID).WillReturnResult(sqlmock.NewResult(0, 3))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, mock := setUp(t, tt.kind)
			mock.ExpectBegin()
			expectLockBoth(mock, tt.kind.Table, bbq, barbecue)
			tt.move(mock)
			mock.ExpectExec(`UPDATE "`+tt.kind.Table+`" SET "deleted_at"`).WithArgs(sqlmock.AnyArg(), bbq.ID).WillReturnResult(sqlmock.NewResult(0, 1))
			expectLog(mock, changelog.Kind(tt.kind.Name), bbq, changelog.ActionMerged, `[{"field":"merged_into","new":"Barbecue"}]`)
			mock.ExpectCommit()

			kept, err := r.Merge(bbq.ID, barbecue.ID, user)

			require.NoError(t, err)
			assert.Equal(t, barbecue, kept)
		})
	}
}

func TestMergeFails(t *testing.T) {
	r, mock := setUp(t, named.Tag)
	mock.ExpectBegin()
	expectLockBoth(mock, "tags", barbecue)
	mock.ExpectRollback()
	mock.ExpectBegin()
	expectLockBoth(mock, "tags", bbq, barbecue)
	mock.ExpectExec(`INSERT INTO recipe_tags`).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(`DELETE FROM recipe_tags`).WillReturnError(errDB)
	mock.ExpectRollback()

	_, err := r.Merge(bbq.ID, barbecue.ID, user)
	assert.Equal(t, named.ErrNotFound, err)
	// The other way around, so into comes first.
	kept, err := r.Merge(barbecue.ID, bbq.ID, user)
	assert.Equal(t, errDB, err)
	assert.Equal(t, named.Entry{}, kept)
}

func TestSeedDefaults(t *testing.T) {
	expectState := func(mock sqlmock.Sqlmock, seeded []string, existing int) {
		mock.ExpectBegin()
		mock.ExpectExec(`LOCK TABLE seeded_defaults`).WillReturnResult(sqlmock.NewResult(0, 0))
		names := sqlmock.NewRows([]string{"name"})
		for _, name := range seeded {
			names.AddRow(name)
		}
		mock.ExpectQuery(`SELECT "name" FROM "seeded_defaults"`).WithArgs("category").WillReturnRows(names)
		if len(seeded) == 0 {
			mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "categories"`)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(existing))
		}
	}
	expectAdded := func(mock sqlmock.Sqlmock, rowsAdded int64) {
		mock.ExpectExec(`INSERT INTO "categories" .* ON CONFLICT DO NOTHING`).WillReturnResult(sqlmock.NewResult(0, rowsAdded))
		if rowsAdded > 0 {
			mock.ExpectExec(`INSERT INTO "change_log"`).
				WithArgs(sqlmock.AnyArg(), "category", sqlmock.AnyArg(), sqlmock.AnyArg(), changelog.ActionCreated, nil, sqlmock.AnyArg(), sqlmock.AnyArg()).
				WillReturnResult(sqlmock.NewResult(0, 1))
		}
	}
	expectRemembered := func(mock sqlmock.Sqlmock, name string) {
		mock.ExpectExec(`INSERT INTO "seeded_defaults"`).WithArgs("category", name).WillReturnResult(sqlmock.NewResult(0, 1))
	}

	for _, tt := range []struct {
		name   string
		expect func(sqlmock.Sqlmock)
	}{
		{"a new database gets all, except names that exist", func(mock sqlmock.Sqlmock) {
			expectState(mock, nil, 0)
			expectAdded(mock, 1)
			expectRemembered(mock, "Fish")
			expectAdded(mock, 0)
			expectRemembered(mock, "Meat")
		}},
		{"a database from before gets none", func(mock sqlmock.Sqlmock) {
			expectState(mock, nil, 12)
			expectRemembered(mock, "Fish")
			expectRemembered(mock, "Meat")
		}},
		{"only a new default is added", func(mock sqlmock.Sqlmock) {
			expectState(mock, []string{"Fish"}, 0)
			expectAdded(mock, 1)
			expectRemembered(mock, "Meat")
		}},
		{"nothing is added twice", func(mock sqlmock.Sqlmock) { expectState(mock, []string{"Meat", "Fish"}, 0) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, mock := setUp(t, named.Category)
			tt.expect(mock)
			mock.ExpectCommit()
			assert.NoError(t, SeedDefaults(r.db, named.Category, []string{"Fish", "Meat"}))
		})
	}
}
