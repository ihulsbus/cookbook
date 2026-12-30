package changelog

import (
	"context"
	"time"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"gorm.io/gorm"
)

const (
	// DefaultRetentionDays keeps the entries for two years.
	DefaultRetentionDays = 730

	purgeInterval = 24 * time.Hour
)

// Filter selects entries. Fields with their zero value do not filter.
type Filter struct {
	Kind      Kind
	SubjectID uuid.UUID
	UserID    uuid.UUID
	// SystemOnly selects the changes by System, whatever UserID is.
	SystemOnly bool
	// From is inclusive and Until exclusive.
	From, Until time.Time
	// Before continues after the entry with this ID, which was the last one of
	// the previous page.
	Before uuid.UUID
	Limit  int
}

// Log reads and cleans up the change log of one service.
type Log struct {
	db *gorm.DB
}

// NewLog builds a Log on a database that AutoMigrate prepared.
func NewLog(db *gorm.DB) *Log {
	return &Log{db: db}
}

// List returns the entries that match filter, newest first.
func (l *Log) List(ctx context.Context, filter Filter) ([]Entry, error) {
	query := l.db.WithContext(ctx).Order("id DESC").Limit(filter.Limit)
	if filter.Kind != "" {
		query = query.Where("kind = ?", filter.Kind)
	}
	if filter.SubjectID != uuid.Nil {
		query = query.Where("subject_id = ?", filter.SubjectID)
	}
	if filter.SystemOnly {
		query = query.Where("user_id IS NULL")
	} else if filter.UserID != uuid.Nil {
		query = query.Where("user_id = ?", filter.UserID)
	}
	if !filter.From.IsZero() {
		query = query.Where("created_at >= ?", filter.From)
	}
	if !filter.Until.IsZero() {
		query = query.Where("created_at < ?", filter.Until)
	}
	if filter.Before != uuid.Nil {
		query = query.Where("id < ?", filter.Before)
	}

	entries := []Entry{}
	err := query.Find(&entries).Error
	return entries, err
}

// Users returns everyone with an entry in the log, except System.
func (l *Log) Users(ctx context.Context) ([]uuid.UUID, error) {
	users := []uuid.UUID{}
	err := l.db.WithContext(ctx).Model(&Entry{}).
		Where("user_id IS NOT NULL").Distinct().Order("user_id").Pluck("user_id", &users).Error
	return users, err
}

// Purge deletes the entries from before cutoff and returns how many.
func (l *Log) Purge(ctx context.Context, cutoff time.Time) (int64, error) {
	result := l.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&Entry{})
	return result.RowsAffected, result.Error
}

// StartPurge deletes entries older than retentionDays now and once a day, until
// ctx is done. It is meant to run in its own goroutine. retentionDays is read
// every time; anything below 1 means DefaultRetentionDays, so that a missing
// setting cannot empty the log.
func (l *Log) StartPurge(ctx context.Context, logger m.LoggerInterface, retentionDays func() int) {
	ticker := time.NewTicker(purgeInterval)
	defer ticker.Stop()
	for {
		days := retentionDays()
		if days < 1 {
			days = DefaultRetentionDays
		}
		purged, err := l.Purge(ctx, time.Now().AddDate(0, 0, -days))
		if err != nil {
			logger.Errorf("change log: purge failed: %v", err)
		} else if purged > 0 {
			logger.Infof("change log: deleted %d entries older than %d days", purged, days)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
