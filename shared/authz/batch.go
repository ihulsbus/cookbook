package authz

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"gorm.io/gorm"

	"github.com/ihulsbus/cookbook/shared/oidc"
)

// maxBatchFallbacks bounds how many projection misses one FilterReadable call
// resolves through the MissFallback, each of which costs a recipe-service
// call. Enough for recipes created moments ago; a list of made-up IDs cannot
// turn into a flood of calls.
const maxBatchFallbacks = 5

// FilterReadable returns the subset of recipeIDs that principal may read, in
// the given order. Recipes that are deleted, unreadable or unknown are left
// out without an error, so a batch endpoint never reveals which IDs exist.
func (a *Authorizer) FilterReadable(ctx context.Context, principal *oidc.Principal, recipeIDs []uuid.UUID) ([]uuid.UUID, error) {
	if len(recipeIDs) == 0 {
		return nil, nil
	}

	var rows []RecipeAccess
	if err := a.db.WithContext(ctx).Where("recipe_id IN ?", recipeIDs).Find(&rows).Error; err != nil {
		return nil, err
	}

	byID := make(map[uuid.UUID]*RecipeAccess, len(rows))
	for i := range rows {
		byID[rows[i].RecipeID] = &rows[i]
	}

	var readable []uuid.UUID
	fallbacks := 0
	for _, id := range recipeIDs {
		row, known := byID[id]
		if !known {
			if a.onMiss == nil || fallbacks == maxBatchFallbacks {
				continue
			}
			fallbacks++

			var err error
			if row, err = a.lookup(ctx, id); err != nil {
				continue
			}
		}
		if row.Deleted {
			continue
		}

		allowed, err := evaluate(row, principal, PermissionRead)
		if err != nil {
			return nil, err
		}
		if allowed {
			readable = append(readable, id)
		}
	}

	return readable, nil
}

// ReadableRecipes builds a subquery selecting the ID of every recipe
// principal may read, for use as "recipe_id IN (?)". It is the SQL
// counterpart of the read rule in evaluate; keep the two in step.
func ReadableRecipes(db *gorm.DB, principal *oidc.Principal) (*gorm.DB, error) {
	readable := db.Where("owner_id = ?", principal.UserID).Or("visibility = ?", visibilityPublic)

	targets := []rmq.ShareEntry{{TargetType: "user", TargetID: principal.UserID}}
	for _, group := range principal.Groups {
		targets = append(targets, rmq.ShareEntry{TargetType: "group", TargetID: group})
	}
	for _, target := range targets {
		// Containment on the target alone: any permission grants read.
		filter, err := json.Marshal([]map[string]string{{
			"target_type": target.TargetType,
			"target_id":   target.TargetID,
		}})
		if err != nil {
			return nil, fmt.Errorf("authz: encode share filter: %w", err)
		}
		readable = readable.Or("shares @> ?::jsonb", string(filter))
	}

	return db.Model(&RecipeAccess{}).Select("recipe_id").Where("NOT deleted").Where(readable), nil
}
