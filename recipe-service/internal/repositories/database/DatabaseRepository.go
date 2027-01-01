package repositories

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const byID = "id = ?"

type DatabaseRepository struct {
	db *gorm.DB
}

func NewDatabaseRepository(db *gorm.DB) *DatabaseRepository {
	return &DatabaseRepository{
		db: db,
	}
}

// Every share/visibility mutation below takes a buildOutbox callback
// written out in full at each call site rather than as a named type,
// since a named func type is distinct for Go interface satisfaction and
// RecipeRepository declares these methods with the literal func type.
// buildOutbox is always called with shares read inside the same
// transaction as the mutation, never a separate query afterwards, which
// would race a concurrent share write and could publish a stale list.

// FindAll retrieves a paginated list of recipes visible to requesterID,
// narrowed by scope:
//   - ScopeMine: only recipes requesterID owns.
//   - ScopeShared: recipes shared with requesterID directly or via one
//     of requesterGroups, excluding ones requesterID owns.
//   - ScopePublic: every public recipe, including ones requesterID owns.
//   - ScopeAll (default): recipes requesterID owns, public recipes, and
//     recipes shared with requesterID as in ScopeShared.
//
// sortColumn/sortDirection are pre-validated by the caller
// (RecipeService.parseSort) against a fixed allowlist, so interpolating
// them directly into ORDER BY is safe here.
func (r DatabaseRepository) FindAll(pagination m.PaginationRequest, requesterID uuid.UUID, requesterGroups []string, scope m.RecipeListScope, filter m.RecipeFilter, sortColumn string, sortDirection string) ([]m.Recipe, int64, error) {
	var recipes []m.Recipe
	var total int64

	var where string
	var args []interface{}

	switch scope {
	case m.ScopeMine:
		where = "owner_id = ?"
		args = []interface{}{requesterID}
	case m.ScopeShared:
		shared, sharedArgs := sharedWith(requesterID, requesterGroups)
		where = "owner_id != ? AND " + shared
		args = append([]interface{}{requesterID}, sharedArgs...)
	case m.ScopePublic:
		where = "visibility = ?"
		args = []interface{}{m.VisibilityPublic}
	default: // ScopeAll
		shared, sharedArgs := sharedWith(requesterID, requesterGroups)
		where = "owner_id = ? OR visibility = ? OR " + shared
		args = append([]interface{}{requesterID, m.VisibilityPublic}, sharedArgs...)
	}

	if err := r.db.Model(&m.Recipe{}).Where(where, args...).Scopes(matching(filter)).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	query := r.db.Where(where, args...).Scopes(matching(filter))
	if sortColumn != "" {
		query = query.Order(sortColumn + " " + sortDirection)
	}
	if err := query.Limit(pagination.Limit).Offset(pagination.Offset()).Find(&recipes).Error; err != nil {
		return nil, 0, err
	}

	return recipes, total, nil
}

// sharedWith is the condition, with its arguments, for recipes shared with
// requesterID directly or via one of requesterGroups.
func sharedWith(requesterID uuid.UUID, requesterGroups []string) (string, []interface{}) {
	if len(requesterGroups) == 0 {
		return `id IN (SELECT recipe_id FROM recipe_shares WHERE target_type = 'user' AND target_id = ?)`,
			[]interface{}{requesterID.String()}
	}
	return `id IN (SELECT recipe_id FROM recipe_shares WHERE (target_type = 'user' AND target_id = ?) OR (target_type = 'group' AND target_id IN ?))`,
		[]interface{}{requesterID.String(), requesterGroups}
}

// likeEscaper makes a search text match literally inside a LIKE pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// matching applies filter to a recipe query.
func matching(filter m.RecipeFilter) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if filter.Query != "" {
			db = db.Where("name ILIKE ?", "%"+likeEscaper.Replace(filter.Query)+"%")
		}
		if filter.IDs != nil {
			db = db.Where("id IN ?", filter.IDs)
		}
		return db
	}
}

func (r DatabaseRepository) FindSingle(recipe m.Recipe) (m.Recipe, error) {

	result := r.db.First(&recipe)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return m.Recipe{}, errors.New("not found")
		} else {
			return m.Recipe{}, result.Error
		}
	}

	return recipe, nil
}

// FindShares returns every recipe_shares row for recipeID, oldest first.
func (r DatabaseRepository) FindShares(recipeID uuid.UUID) ([]m.RecipeShare, error) {
	var shares []m.RecipeShare
	err := r.db.Where("recipe_id = ?", recipeID).Order("created_at").Find(&shares).Error
	return shares, err
}

// Create inserts outbox in the same transaction as the recipe row, so a
// recipe is never committed without its event becoming durable. A brand
// new recipe can't have any shares yet, so unlike Update/Delete, Create
// takes a precomputed outbox rather than a buildOutbox callback.
func (r DatabaseRepository) Create(recipe m.Recipe, outbox rmq.OutboxEvent) (m.Recipe, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {
		var err error

		if err = tx.Create(&recipe).Error; err != nil {
			return err
		}

		if err = tx.Create(&outbox).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return recipe, err
	}

	return recipe, nil
}

// Update applies changes to recipe and writes buildOutbox's event in the
// same transaction, passing it shares read inside that same transaction
// so the event's access state is never stale relative to a concurrent
// share change.
//
// The columns are named because Updates skips empty values otherwise, and a
// source that is removed or loses a field has to be emptied.
func (r DatabaseRepository) Update(recipe m.Recipe, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) (m.Recipe, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Select(
			"name", "description", "serving_count", "owner_id", "visibility",
			"source_type", "source_title", "source_author", "source_url", "source_isbn", "source_issue", "source_page",
		).Updates(&recipe).Error; err != nil {
			return err
		}

		var shares []m.RecipeShare
		if err := tx.Where("recipe_id = ?", recipe.ID).Find(&shares).Error; err != nil {
			return err
		}

		outbox, err := buildOutbox(shares)
		if err != nil {
			return err
		}

		return tx.Create(&outbox).Error
	}); err != nil {
		return recipe, err
	}
	return recipe, nil
}

// Delete removes recipe and writes buildOutbox's event in the same
// transaction - see Update for why shares are read inside the
// transaction rather than passed in.
func (r DatabaseRepository) Delete(recipe m.Recipe, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) error {

	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&recipe).Error; err != nil {
			return err
		}

		var shares []m.RecipeShare
		if err := tx.Where("recipe_id = ?", recipe.ID).Find(&shares).Error; err != nil {
			return err
		}

		outbox, err := buildOutbox(shares)
		if err != nil {
			return err
		}

		return tx.Create(&outbox).Error
	})
}

// UpsertShare creates share, or - if a row already exists for the same
// (RecipeID, TargetType, TargetID) - updates its Permission, and writes
// buildOutbox's events in the same transaction. buildOutbox gets the recipe's
// shares from before and after the change. Returns "not found" if the recipe
// was deleted in the meantime.
func (r DatabaseRepository) UpsertShare(share m.RecipeShare, buildOutbox func(before, after []m.RecipeShare) ([]rmq.OutboxEvent, error)) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		// Without the lock, two requests for the same share could both see it
		// as new.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			First(&m.Recipe{}, byID, share.RecipeID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("not found")
		}
		if err != nil {
			return err
		}

		var before []m.RecipeShare
		if err := tx.Where("recipe_id = ?", share.RecipeID).Find(&before).Error; err != nil {
			return err
		}

		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "recipe_id"}, {Name: "target_type"}, {Name: "target_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"permission"}),
		}).Create(&share).Error; err != nil {
			return err
		}

		var after []m.RecipeShare
		if err := tx.Where("recipe_id = ?", share.RecipeID).Find(&after).Error; err != nil {
			return err
		}

		outbox, err := buildOutbox(before, after)
		if err != nil {
			return err
		}

		return tx.Create(&outbox).Error
	})
}

// DeleteShare removes the recipe_shares row for (recipeID, targetType,
// targetID), if one exists, and writes buildOutbox's event in the same
// transaction. Returns an error reading "not found" if no such row
// existed.
func (r DatabaseRepository) DeleteShare(recipeID uuid.UUID, targetType m.ShareTargetType, targetID string, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Where("recipe_id = ? AND target_type = ? AND target_id = ?", recipeID, targetType, targetID).Delete(&m.RecipeShare{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("not found")
		}

		var shares []m.RecipeShare
		if err := tx.Where("recipe_id = ?", recipeID).Find(&shares).Error; err != nil {
			return err
		}

		outbox, err := buildOutbox(shares)
		if err != nil {
			return err
		}

		return tx.Create(&outbox).Error
	})
}

// UpdateVisibility changes only recipe's Visibility column and writes
// buildOutbox's event in the same transaction.
func (r DatabaseRepository) UpdateVisibility(recipe m.Recipe, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) (m.Recipe, error) {
	if err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&m.Recipe{}).Where(byID, recipe.ID).Update("visibility", recipe.Visibility).Error; err != nil {
			return err
		}

		var shares []m.RecipeShare
		if err := tx.Where("recipe_id = ?", recipe.ID).Find(&shares).Error; err != nil {
			return err
		}

		outbox, err := buildOutbox(shares)
		if err != nil {
			return err
		}

		return tx.Create(&outbox).Error
	}); err != nil {
		return recipe, err
	}
	return recipe, nil
}

// FindAllTrashed returns ownerID's soft-deleted recipes that were deleted
// at or after cutoff, i.e. are still restorable, most recently deleted
// first unless sortColumn says otherwise. sortColumn/sortDirection are
// pre-validated by the caller, as for FindAll.
func (r DatabaseRepository) FindAllTrashed(pagination m.PaginationRequest, ownerID uuid.UUID, cutoff time.Time, filter m.RecipeFilter, sortColumn, sortDirection string) ([]m.Recipe, int64, error) {
	var recipes []m.Recipe
	var total int64

	trashed := func() *gorm.DB {
		return r.db.Unscoped().Model(&m.Recipe{}).
			Where("owner_id = ? AND deleted_at IS NOT NULL AND deleted_at >= ?", ownerID, cutoff).
			Scopes(matching(filter))
	}

	if err := trashed().Count(&total).Error; err != nil {
		return nil, 0, err
	}

	order := "deleted_at DESC"
	if sortColumn != "" {
		order = sortColumn + " " + sortDirection
	}
	if err := trashed().Order(order).Limit(pagination.Limit).Offset(pagination.Offset()).Find(&recipes).Error; err != nil {
		return nil, 0, err
	}

	return recipes, total, nil
}

// FindTrashed returns recipeID only if it is soft-deleted, or "not found".
func (r DatabaseRepository) FindTrashed(recipeID uuid.UUID) (m.Recipe, error) {
	var recipe m.Recipe

	err := r.db.Unscoped().Where("id = ? AND deleted_at IS NOT NULL", recipeID).First(&recipe).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return m.Recipe{}, errors.New("not found")
		}
		return m.Recipe{}, err
	}

	return recipe, nil
}

// Restore clears recipe's deleted_at and writes buildOutbox's event in the
// same transaction. The update only matches while the recipe is still
// trashed and was deleted at or after cutoff, so a restore that loses the
// race with the purger (which holds the row lock) gets "not found" rather
// than resurrecting a recipe whose children are already being purged.
func (r DatabaseRepository) Restore(recipe m.Recipe, cutoff time.Time, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) (m.Recipe, error) {
	err := r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Unscoped().Model(&m.Recipe{}).
			Where("id = ? AND deleted_at IS NOT NULL AND deleted_at >= ?", recipe.ID, cutoff).
			Update("deleted_at", nil)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("not found")
		}

		if err := tx.First(&recipe, byID, recipe.ID).Error; err != nil {
			return err
		}

		var shares []m.RecipeShare
		if err := tx.Where("recipe_id = ?", recipe.ID).Find(&shares).Error; err != nil {
			return err
		}

		outbox, err := buildOutbox(shares)
		if err != nil {
			return err
		}

		return tx.Create(&outbox).Error
	})
	if err != nil {
		return m.Recipe{}, err
	}

	return recipe, nil
}

// PurgeExpired hard-deletes up to limit recipes soft-deleted before
// cutoff, with their shares, and writes one buildOutbox event per recipe
// in the same transaction. SKIP LOCKED lets several replicas purge at once
// without picking the same rows. Returns how many recipes were purged.
func (r DatabaseRepository) PurgeExpired(cutoff time.Time, limit int, buildOutbox func(m.Recipe) (rmq.OutboxEvent, error)) (int, error) {
	var purged int

	err := r.db.Transaction(func(tx *gorm.DB) error {
		var recipes []m.Recipe
		if err := tx.Unscoped().
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("deleted_at IS NOT NULL AND deleted_at < ?", cutoff).
			Order("deleted_at").Limit(limit).
			Find(&recipes).Error; err != nil || len(recipes) == 0 {
			return err
		}

		ids := make([]uuid.UUID, len(recipes))
		for i, recipe := range recipes {
			ids[i] = recipe.ID
		}

		if err := tx.Where("recipe_id IN ?", ids).Delete(&m.RecipeShare{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Delete(&m.Recipe{}, ids).Error; err != nil {
			return err
		}

		for _, recipe := range recipes {
			outbox, err := buildOutbox(recipe)
			if err != nil {
				return err
			}
			if err := tx.Create(&outbox).Error; err != nil {
				return err
			}
		}

		purged = len(recipes)
		return nil
	})

	return purged, err
}
