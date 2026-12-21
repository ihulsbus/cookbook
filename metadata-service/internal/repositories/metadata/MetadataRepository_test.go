package repositories

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	m "github.com/ihulsbus/cookbook/shared/models"
	co "metadata-service/internal/common/test"
)

var (
	sampleMeta = m.RecipeMetadata{
		RecipeID:          uuid.New(),
		PreparationTime:   20,
		ServingCount:      4,
		CuisineTypeID:     uuid.New(),
		DifficultyLevelID: uuid.New(),
	}
)

func TestMetadataFindAll_OK(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewRecipeMetadataRepository(db)

	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "recipe_metadata"`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipe_metadata" LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{
			"recipe_id", "preparation_time", "serving_count", "cuisine_type_id", "difficulty_level_id",
		}).AddRow(
			sampleMeta.RecipeID,
			sampleMeta.PreparationTime,
			sampleMeta.ServingCount,
			sampleMeta.CuisineTypeID,
			sampleMeta.DifficultyLevelID,
		))
	// many2many preloads: GORM uses "recipe_metadata_recipe_id" for the join column.
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipe_categories" WHERE "recipe_categories"."recipe_metadata_recipe_id" = $1`)).
		WithArgs(sampleMeta.RecipeID).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_metadata_recipe_id", "category_id"}))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "cuisine_types" WHERE "cuisine_types"."id" = $1`)).
		WithArgs(sampleMeta.CuisineTypeID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(sampleMeta.CuisineTypeID, "Test Cuisine"))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "difficulty_levels" WHERE "difficulty_levels"."id" = $1`)).
		WithArgs(sampleMeta.DifficultyLevelID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(sampleMeta.DifficultyLevelID, "Test Difficulty"))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipe_tags" WHERE "recipe_tags"."recipe_metadata_recipe_id" = $1`)).
		WithArgs(sampleMeta.RecipeID).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_metadata_recipe_id", "tag_id"}))

	data, total, err := r.FindAll(pagination)
	assert.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, data, 1)
	assert.Equal(t, sampleMeta.RecipeID, data[0].RecipeID)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMetadataFindAll_Empty(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewRecipeMetadataRepository(db)

	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "recipe_metadata"`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipe_metadata" LIMIT $1`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{
			"recipe_id", "preparation_time", "serving_count", "cuisine_type_id", "difficulty_level_id",
		}))

	data, total, err := r.FindAll(pagination)
	assert.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.Len(t, data, 0)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMetadataFindAll_Err(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewRecipeMetadataRepository(db)

	pagination := m.NormalizePagination(1, 25)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "recipe_metadata"`)).
		WillReturnError(errors.New("error"))

	data, total, err := r.FindAll(pagination)
	assert.Error(t, err)
	assert.Equal(t, int64(0), total)
	assert.Len(t, data, 0)
	assert.EqualError(t, err, "error")
}

func TestMetadataFindByRecipeIDs(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	r := NewRecipeMetadataRepository(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recipe_metadata" WHERE recipe_id IN ($1)`)).
		WithArgs(sampleMeta.RecipeID).
		WillReturnRows(sqlmock.NewRows([]string{"recipe_id"}))

	got, err := r.FindByRecipeIDs([]uuid.UUID{sampleMeta.RecipeID})

	assert.NoError(t, err)
	assert.Empty(t, got)
	require.NoError(t, mock.ExpectationsWereMet())
}

// taggedMeta links a category and a tag. sqlmock fails on any statement that
// is not expected, so these tests also prove that saving a recipe's metadata
// never writes to the tag, category, cuisine or difficulty catalogs.
func taggedMeta() *m.RecipeMetadata {
	return &m.RecipeMetadata{
		RecipeID:          uuid.New(),
		Categories:        []m.Category{{ID: uuid.New(), Name: "renamed"}},
		Tags:              []m.Tag{{ID: uuid.New(), Name: "renamed"}},
		CuisineTypeID:     uuid.New(),
		CuisineType:       m.CuisineType{ID: uuid.New(), Name: "renamed"},
		DifficultyLevelID: uuid.New(),
		DifficultyLevel:   m.DifficultyLevel{ID: uuid.New(), Level: 5},
		PreparationTime:   20,
	}
}

func expectJoinRows(mock sqlmock.Sqlmock, meta *m.RecipeMetadata) {
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "recipe_categories" ("recipe_metadata_recipe_id","category_id") VALUES ($1,$2) ON CONFLICT DO NOTHING`)).
		WithArgs(meta.RecipeID, meta.Categories[0].ID).WillReturnRows(sqlmock.NewRows([]string{"category_id"}).AddRow(meta.Categories[0].ID))
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "recipe_tags" ("recipe_metadata_recipe_id","tag_id") VALUES ($1,$2) ON CONFLICT DO NOTHING`)).
		WithArgs(meta.RecipeID, meta.Tags[0].ID).WillReturnRows(sqlmock.NewRows([]string{"tag_id"}).AddRow(meta.Tags[0].ID))
}

func TestMetadataCreate_LinksWithoutTouchingCatalogs(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	meta := taggedMeta()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "recipe_metadata"`)).WillReturnResult(sqlmock.NewResult(0, 1))
	expectJoinRows(mock, meta)
	mock.ExpectCommit()

	_, err := NewRecipeMetadataRepository(db).Create(meta)

	assert.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMetadataUpdate_ReplacesLinks(t *testing.T) {
	db, mock := co.NewMockDatabase(t)
	meta := taggedMeta()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipe_categories" WHERE "recipe_categories"."recipe_metadata_recipe_id" = $1`)).
		WithArgs(meta.RecipeID).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipe_tags" WHERE "recipe_tags"."recipe_metadata_recipe_id" = $1`)).
		WithArgs(meta.RecipeID).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(`INSERT INTO "recipe_metadata" .* ON CONFLICT \("recipe_id"\) DO UPDATE SET`).WillReturnResult(sqlmock.NewResult(0, 1))
	expectJoinRows(mock, meta)
	mock.ExpectCommit()

	_, err := NewRecipeMetadataRepository(db).Update(meta)

	assert.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMetadataUpdate_RollsBack(t *testing.T) {
	db, mock := co.NewMockDatabase(t)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "recipe_categories"`)).WillReturnError(errors.New("boom"))
	mock.ExpectRollback()

	_, err := NewRecipeMetadataRepository(db).Update(taggedMeta())

	assert.EqualError(t, err, "boom")
	require.NoError(t, mock.ExpectationsWereMet())
}
