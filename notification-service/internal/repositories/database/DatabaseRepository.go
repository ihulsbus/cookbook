// Package repositories stores notifications and household members.
package repositories

import (
	"context"
	"time"

	m "notification-service/internal/models"

	"github.com/google/uuid"
	sm "github.com/ihulsbus/cookbook/shared/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DatabaseRepository stores everything in the service's own database.
type DatabaseRepository struct {
	db *gorm.DB
}

// NewDatabaseRepository creates a DatabaseRepository backed by db.
func NewDatabaseRepository(db *gorm.DB) *DatabaseRepository {
	return &DatabaseRepository{db: db}
}

// List returns one page of userID's notifications, newest first, with how many
// there are in total and how many are unread.
func (r DatabaseRepository) List(ctx context.Context, userID uuid.UUID, pagination sm.PaginationRequest) (notifications []m.Notification, total, unread int64, err error) {
	var counts struct{ Total, Unread int64 }
	if err := r.db.WithContext(ctx).Model(&m.Notification{}).
		Select("count(*) AS total, count(*) FILTER (WHERE read_at IS NULL) AS unread").
		Where("user_id = ?", userID).
		Scan(&counts).Error; err != nil {
		return nil, 0, 0, err
	}

	err = r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("created_at DESC, id DESC").
		Limit(pagination.Limit).Offset(pagination.Offset()).
		Find(&notifications).Error
	return notifications, counts.Total, counts.Unread, err
}

// MarkRead marks one of userID's notifications as read, and reports whether it
// exists. One that was already read keeps its time.
func (r DatabaseRepository) MarkRead(ctx context.Context, userID, id uuid.UUID, now time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&m.Notification{}).
		Where("id = ? AND user_id = ?", id, userID).
		Update("read_at", gorm.Expr("COALESCE(read_at, ?)", now))
	return result.RowsAffected > 0, result.Error
}

// MarkAllRead marks all of userID's notifications as read.
func (r DatabaseRepository) MarkAllRead(ctx context.Context, userID uuid.UUID, now time.Time) error {
	return r.db.WithContext(ctx).Model(&m.Notification{}).
		Where("user_id = ? AND read_at IS NULL", userID).
		Update("read_at", now).Error
}

// Create stores notifications, leaving out those whose event was already
// handled for that user.
func (r DatabaseRepository) Create(ctx context.Context, notifications []m.Notification) error {
	if len(notifications) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "event_id"}, {Name: "user_id"}},
		DoNothing: true,
	}).Create(&notifications).Error
}

// ToldAboutRecipe returns which of userIDs got a notification of type kind
// about recipeID after since.
func (r DatabaseRepository) ToldAboutRecipe(ctx context.Context, kind m.Type, recipeID uuid.UUID, userIDs []uuid.UUID, since time.Time) ([]uuid.UUID, error) {
	var told []uuid.UUID
	if len(userIDs) == 0 {
		return told, nil
	}
	err := r.db.WithContext(ctx).Model(&m.Notification{}).
		Distinct("user_id").
		Where("user_id IN ? AND created_at > ? AND type = ? AND data->>'recipe_id' = ?", userIDs, since, kind, recipeID.String()).
		Pluck("user_id", &told).Error
	return told, err
}

// DeleteBefore deletes up to limit notifications from before cutoff and
// returns how many it deleted.
func (r DatabaseRepository) DeleteBefore(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	old := r.db.Model(&m.Notification{}).Select("id").Where("created_at < ?", cutoff).Limit(limit)
	result := r.db.WithContext(ctx).Where("id IN (?)", old).Delete(&m.Notification{})
	return int(result.RowsAffected), result.Error
}

// SaveMember stores member, unless what is stored about the same household and
// user is as new or newer.
func (r DatabaseRepository) SaveMember(ctx context.Context, member m.HouseholdMember) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "household_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"household_name", "version", "removed"}),
		Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("household_members.version < excluded.version")}},
	}).Create(&member).Error
}

// Members returns who is in any of householdIDs now.
func (r DatabaseRepository) Members(ctx context.Context, householdIDs []uuid.UUID) ([]m.HouseholdMember, error) {
	var members []m.HouseholdMember
	if len(householdIDs) == 0 {
		return members, nil
	}
	err := r.db.WithContext(ctx).
		Where("household_id IN ? AND NOT removed", householdIDs).
		Order("user_id").
		Find(&members).Error
	return members, err
}
