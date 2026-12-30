package repositories

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"github.com/stretchr/testify/assert"

	co "metadata-service/internal/common/test"
)

// readableSQL is the access filter every search must carry. Without it, a
// result would reveal metadata of recipes the caller cannot read.
const readableSQL = `SELECT * FROM "recipe_metadata" WHERE recipe_id::text IN (SELECT readable.recipe_id::text FROM (SELECT "recipe_id" FROM "recipe_accesses" WHERE NOT deleted AND (owner_id = $1 OR visibility = $2 OR shares @> $3::jsonb)) AS readable)`

func requester() *oidc.Principal { return &oidc.Principal{UserID: uuid.NewString()} }

func shareFilter(p *oidc.Principal) string {
	return `[{"target_id":"` + p.UserID + `","target_type":"user"}]`
}

func TestSearchMetadata_AllCriteria(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	principal := requester()

	category, tag, level, cuisine, recipe := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	minPrep, maxPrep := 10, 30

	mock.ExpectQuery(regexp.QuoteMeta(readableSQL+
		` AND recipe_id = $4`+
		` AND recipe_id IN (SELECT recipe_metadata_recipe_id FROM "recipe_categories" WHERE category_id = $5)`+
		` AND recipe_id IN (SELECT recipe_metadata_recipe_id FROM "recipe_tags" WHERE tag_id = $6)`+
		` AND difficulty_level_id = $7 AND cuisine_type_id = $8`+
		` AND preparation_time >= $9 AND preparation_time <= $10 ORDER BY recipe_id DESC`)).
		WithArgs(principal.UserID, "public", shareFilter(principal), recipe, category, tag, level, cuisine, minPrep, maxPrep).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_id", "difficulty_level_id", "cuisine_type_id", "preparation_time"}).
			AddRow(recipe, level, cuisine, 20))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipe_categories"`)).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_metadata_recipe_id", "category_id"}).AddRow(recipe, category))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "categories"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(category))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipe_tags"`)).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_metadata_recipe_id", "tag_id"}).AddRow(recipe, tag))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "tags"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(tag))

	got, err := NewSearchRepository(db).SearchMetadata(m.MetadataSearchRequest{
		RecipeID: &recipe, CategoryID: &category, TagID: &tag, DifficultyLevelID: &level, CuisineTypeID: &cuisine,
		MinPrepTime: &minPrep, MaxPrepTime: &maxPrep,
	}, principal)

	assert.NoError(t, err)
	assert.Equal(t, []m.MetadataSearchResult{{
		RecipeID: recipe, CategoryIDs: []uuid.UUID{category}, TagIDs: []uuid.UUID{tag},
		DifficultyLevelID: level, CuisineTypeID: cuisine, PreparationTime: 20,
	}}, got)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// A zero ID is what an omitted JSON field decodes to, so it must not filter.
func TestSearchMetadata_ZeroIDsDoNotFilter(t *testing.T) {
	db, mock := co.NewMockDatabase(t)

	mock.ExpectQuery(regexp.QuoteMeta(readableSQL + ` ORDER BY recipe_id DESC`)).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_id"}))

	var none uuid.UUID
	got, err := NewSearchRepository(db).SearchMetadata(m.MetadataSearchRequest{CategoryID: &none, TagID: &none}, requester())

	assert.NoError(t, err)
	assert.Empty(t, got)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestGetAllRecipeMetadata(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewSearchRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(readableSQL)).WillReturnRows(sqlmock.NewRows([]string{"recipe_id"}))
	got, err := r.GetAllRecipeMetadata(requester())
	assert.NoError(t, err)
	assert.Empty(t, *got)

	mock.ExpectQuery(regexp.QuoteMeta(readableSQL)).WillReturnError(errors.New("boom"))
	_, err = r.GetAllRecipeMetadata(requester())
	assert.EqualError(t, err, "boom")
}
