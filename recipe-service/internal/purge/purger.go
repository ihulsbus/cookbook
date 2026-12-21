package purge

import (
	"context"
	"time"

	m "github.com/ihulsbus/cookbook/shared/models"
)

type ExpiredPurger interface {
	PurgeExpired(cutoff time.Time, limit int) (int, error)
}

type Purger struct {
	svc       ExpiredPurger
	logger    m.LoggerInterface
	retention func() time.Duration
	interval  time.Duration
	batchSize int
	now       func() time.Time
}

type Option func(*Purger)

func WithClock(now func() time.Time) Option {
	return func(p *Purger) {
		p.now = now
	}
}

func NewPurger(svc ExpiredPurger, logger m.LoggerInterface, retention func() time.Duration, interval time.Duration, batchSize int, opts ...Option) *Purger {
	if interval <= 0 {
		interval = time.Hour
	}
	if batchSize <= 0 {
		batchSize = 100
	}

	p := &Purger{
		svc:       svc,
		logger:    logger,
		retention: retention,
		interval:  interval,
		batchSize: batchSize,
		now:       time.Now,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

func (p *Purger) Start(ctx context.Context) {
	p.drain(ctx) // purge on startup to catch multiple restarts within p.interval
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.drain(ctx)
		}
	}
}

func (p *Purger) drain(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := p.runOnce()
		if err != nil {
			p.logger.Errorf("purge: %v", err)
			return
		}
		if n > 0 {
			p.logger.Infof("purge: hard-deleted %d recipes", n)
		}
		if n < p.batchSize {
			return
		}
	}
}

func (p *Purger) runOnce() (int, error) {
	cutoff := p.now().Add(-p.retention())
	return p.svc.PurgeExpired(cutoff, p.batchSize)
}
