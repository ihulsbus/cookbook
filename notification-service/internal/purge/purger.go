// Package purge deletes old notifications.
package purge

import (
	"context"
	"time"

	sm "github.com/ihulsbus/cookbook/shared/models"
)

const (
	interval  = time.Hour
	batchSize = 1000
)

// Store deletes up to limit notifications from before cutoff and returns how
// many it deleted.
type Store interface {
	DeleteBefore(ctx context.Context, cutoff time.Time, limit int) (int, error)
}

// Purger deletes notifications that are older than the retention.
type Purger struct {
	store     Store
	logger    sm.LoggerInterface
	retention time.Duration
}

// NewPurger builds a Purger.
func NewPurger(store Store, logger sm.LoggerInterface, retention time.Duration) *Purger {
	return &Purger{store: store, logger: logger, retention: retention}
}

// Start purges now and then every hour, until ctx is done.
func (p *Purger) Start(ctx context.Context) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		p.purge(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// purge deletes everything that is too old, in batches.
func (p *Purger) purge(ctx context.Context) {
	cutoff := time.Now().Add(-p.retention)
	for ctx.Err() == nil {
		deleted, err := p.store.DeleteBefore(ctx, cutoff, batchSize)
		if err != nil {
			p.logger.Errorf("purge: %v", err)
			return
		}
		if deleted > 0 {
			p.logger.Infof("purge: deleted %d notifications", deleted)
		}
		if deleted < batchSize {
			return
		}
	}
}
