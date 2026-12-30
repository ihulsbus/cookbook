package repositories

import (
	"github.com/google/uuid"
	az "github.com/ihulsbus/cookbook/shared/authz"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"gorm.io/gorm"
)

type SearchRepository struct {
	db *gorm.DB
}

func NewSearchRepository(db *gorm.DB) *SearchRepository {
	return &SearchRepository{
		db: db,
	}
}

// GetAllRecipeMetadata returns the metadata links of every recipe requester
// may read, newest recipe first.
func (r *SearchRepository) GetAllRecipeMetadata(requester *oidc.Principal) (*[]m.MetadataSearchResult, error) {
	results, err := r.SearchMetadata(m.MetadataSearchRequest{}, requester)
	if err != nil {
		return nil, err
	}
	return &results, nil
}

// SearchMetadata returns the metadata links of every recipe that matches all
// criteria in request and that requester may read, newest recipe first. A nil
// or zero ID, or a nil time, is no criterion. Restricting the result to
// readable recipes is what keeps it from revealing that a private recipe
// exists.
func (r *SearchRepository) SearchMetadata(request m.MetadataSearchRequest, requester *oidc.Principal) ([]m.MetadataSearchResult, error) {
	readable, err := az.ReadableRecipes(r.db, requester)
	if err != nil {
		return nil, err
	}

	query := r.db.
		Preload("Categories").
		Preload("Tags").
		// recipe_accesses has the IDs as uuid, recipe_metadata as text.
		Where("recipe_id::text IN (SELECT readable.recipe_id::text FROM (?) AS readable)", readable)

	if isSet(request.RecipeID) {
		query = query.Where("recipe_id = ?", *request.RecipeID)
	}
	if isSet(request.CategoryID) {
		query = query.Where("recipe_id IN (?)", r.linkedTo("recipe_categories", "category_id", *request.CategoryID))
	}
	if isSet(request.TagID) {
		query = query.Where("recipe_id IN (?)", r.linkedTo("recipe_tags", "tag_id", *request.TagID))
	}
	if isSet(request.DifficultyLevelID) {
		query = query.Where("difficulty_level_id = ?", *request.DifficultyLevelID)
	}
	if isSet(request.CuisineTypeID) {
		query = query.Where("cuisine_type_id = ?", *request.CuisineTypeID)
	}
	if request.MinPrepTime != nil {
		query = query.Where("preparation_time >= ?", *request.MinPrepTime)
	}
	if request.MaxPrepTime != nil {
		query = query.Where("preparation_time <= ?", *request.MaxPrepTime)
	}

	// Recipe IDs are time-ordered (UUIDv7).
	var metas []m.RecipeMetadata
	if err := query.Order("recipe_id DESC").Find(&metas).Error; err != nil {
		return nil, err
	}

	results := make([]m.MetadataSearchResult, len(metas))
	for i, meta := range metas {
		results[i] = m.MetadataSearchResult{
			RecipeID:          meta.RecipeID,
			DifficultyLevelID: meta.DifficultyLevelID,
			CuisineTypeID:     meta.CuisineTypeID,
			PreparationTime:   meta.PreparationTime,
		}
		for _, category := range meta.Categories {
			results[i].CategoryIDs = append(results[i].CategoryIDs, category.ID)
		}
		for _, tag := range meta.Tags {
			results[i].TagIDs = append(results[i].TagIDs, tag.ID)
		}
	}

	return results, nil
}

// linkedTo selects the recipes joined to id in a many2many table. GORM names
// the recipe column after the RecipeMetadata model.
func (r *SearchRepository) linkedTo(joinTable, column string, id uuid.UUID) *gorm.DB {
	return r.db.Table(joinTable).Select("recipe_metadata_recipe_id").Where(column+" = ?", id)
}

func isSet(id *uuid.UUID) bool {
	return id != nil && *id != uuid.Nil
}
