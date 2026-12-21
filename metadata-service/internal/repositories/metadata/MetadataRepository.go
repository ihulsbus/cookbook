package repositories

import (
	"errors"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type RecipeMetadataRepository struct {
	db *gorm.DB
}

func NewRecipeMetadataRepository(db *gorm.DB) *RecipeMetadataRepository {
	return &RecipeMetadataRepository{db: db}
}

func (r *RecipeMetadataRepository) FindAll(pagination m.PaginationRequest) ([]m.RecipeMetadata, int64, error) {
	var metas []m.RecipeMetadata
	var total int64

	if err := r.db.Model(&m.RecipeMetadata{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := r.db.
		Preload("Categories").
		Preload("CuisineType").
		Preload("DifficultyLevel").
		Preload("Tags").
		Limit(pagination.Limit).Offset(pagination.Offset()).
		Find(&metas).Error
	if err != nil {
		return nil, 0, err
	}

	return metas, total, nil
}

// FindByRecipeIDs returns the metadata of the given recipes, in no particular
// order. Recipes without metadata are left out.
func (r *RecipeMetadataRepository) FindByRecipeIDs(recipeIDs []uuid.UUID) ([]m.RecipeMetadata, error) {
	var metas []m.RecipeMetadata
	err := r.db.
		Preload("Categories").
		Preload("CuisineType").
		Preload("DifficultyLevel").
		Preload("Tags").
		Where("recipe_id IN ?", recipeIDs).
		Find(&metas).Error
	return metas, err
}

func (r *RecipeMetadataRepository) FindSingle(recipeID uuid.UUID) (*m.RecipeMetadata, error) {
	var meta m.RecipeMetadata
	err := r.db.
		Preload("Categories").
		Preload("CuisineType").
		Preload("DifficultyLevel").
		Preload("Tags").
		First(&meta, "recipe_id = ?", recipeID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("not found")
		}
		return nil, err
	}
	return &meta, nil
}

// catalogAssociations are linked to by ID only. Omitting them keeps a save
// from writing to the shared, admin-managed catalogs: a recipe may use a tag,
// but saving that recipe must not rename or create one. The join rows are
// still written.
var catalogAssociations = []string{"Categories.*", "Tags.*", "CuisineType", "DifficultyLevel"}

// Create stores metadata for a recipe that has none yet.
func (r *RecipeMetadataRepository) Create(meta *m.RecipeMetadata) (*m.RecipeMetadata, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Omit(catalogAssociations...).Create(meta).Error
	}); err != nil {
		return nil, err
	}
	return meta, nil
}

// Update makes meta the recipe's complete metadata, whether or not it had any
// before. Repeating it gives the same result.
func (r *RecipeMetadataRepository) Update(meta *m.RecipeMetadata) (*m.RecipeMetadata, error) {
	if err := r.db.Transaction(func(tx *gorm.DB) error {
		// GORM only ever adds join rows on a save, so drop the old ones first.
		existing := &m.RecipeMetadata{RecipeID: meta.RecipeID}
		for _, association := range []string{"Categories", "Tags"} {
			if err := tx.Model(existing).Association(association).Clear(); err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Omit(catalogAssociations...).Create(meta).Error
	}); err != nil {
		return nil, err
	}
	return meta, nil
}

// Delete also cascades through the join tables.
func (r *RecipeMetadataRepository) Delete(meta *m.RecipeMetadata) error {
	if err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&meta).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	return nil
}

// PurgeRecipe hard-deletes recipeID's metadata row and its category and
// tag join rows inside tx. It is the metadata-service's authz.PurgeHook
// for recipe.purged; repeat calls are a no-op.
func (r *RecipeMetadataRepository) PurgeRecipe(tx *gorm.DB, recipeID uuid.UUID) error {
	return tx.Select("Categories", "Tags").Delete(&m.RecipeMetadata{RecipeID: recipeID}).Error
}
