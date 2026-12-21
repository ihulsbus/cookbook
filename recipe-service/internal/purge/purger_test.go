package purge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type quietLogger struct{}

func (quietLogger) Debugf(string, ...interface{}) {}
func (quietLogger) Infof(string, ...interface{})  {}
func (quietLogger) Warnf(string, ...interface{})  {}
func (quietLogger) Errorf(string, ...interface{}) {}

// fakeStore hands out batches from remaining, recording each cutoff.
type fakeStore struct {
	remaining int
	failOn    int
	calls     int
	cutoffs   []time.Time
}

func (f *fakeStore) PurgeExpired(cutoff time.Time, limit int) (int, error) {
	f.calls++
	f.cutoffs = append(f.cutoffs, cutoff)
	if f.failOn == f.calls {
		return 0, errors.New("db down")
	}
	n := min(limit, f.remaining)
	f.remaining -= n
	return n, nil
}

func TestPurgerDrain(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	retention := 30 * 24 * time.Hour

	tests := []struct {
		name          string
		backlog       int
		failOn        int
		wantCalls     int
		wantRemaining int
	}{
		{name: "nothing to purge", backlog: 0, wantCalls: 1},
		{name: "less than a batch", backlog: 3, wantCalls: 1},
		{name: "exactly one batch checks again", backlog: 10, wantCalls: 2},
		{name: "several batches", backlog: 25, wantCalls: 3},
		{name: "error stops the drain", backlog: 25, failOn: 2, wantCalls: 2, wantRemaining: 15},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStore{remaining: tt.backlog, failOn: tt.failOn}
			p := NewPurger(store, quietLogger{}, func() time.Duration { return retention }, time.Hour, 10,
				WithClock(func() time.Time { return now }))

			p.drain(context.Background())

			assert.Equal(t, tt.wantCalls, store.calls)
			assert.Equal(t, tt.wantRemaining, store.remaining)
			for _, cutoff := range store.cutoffs {
				assert.Equal(t, now.Add(-retention), cutoff)
			}
		})
	}
}

func TestPurgerDrain_StopsWhenCancelled(t *testing.T) {
	store := &fakeStore{remaining: 100}
	p := NewPurger(store, quietLogger{}, func() time.Duration { return time.Hour }, time.Hour, 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	p.drain(ctx)

	assert.Equal(t, 0, store.calls)
}

func TestNewPurger_Defaults(t *testing.T) {
	p := NewPurger(&fakeStore{}, quietLogger{}, func() time.Duration { return time.Hour }, 0, 0)

	assert.Equal(t, time.Hour, p.interval)
	assert.Equal(t, 100, p.batchSize)
}
