package purge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
)

// store returns results one by one, and fails when there are none left.
type store struct {
	t       *testing.T
	results []int
}

func (s *store) DeleteBefore(_ context.Context, cutoff time.Time, limit int) (int, error) {
	assert.WithinDuration(s.t, time.Now().Add(-48*time.Hour), cutoff, time.Minute)
	assert.Equal(s.t, batchSize, limit)
	if len(s.results) == 0 {
		return 0, errors.New("database is down")
	}
	deleted := s.results[0]
	s.results = s.results[1:]
	return deleted, nil
}

func TestPurgeUntilNothingIsLeft(t *testing.T) {
	t.Parallel()
	logger, logged := test.NewNullLogger()
	s := &store{t: t, results: []int{batchSize, batchSize, 3, 1}}
	p := NewPurger(s, logger, 48*time.Hour)

	p.purge(t.Context())
	assert.Equal(t, []int{1}, s.results)
	assert.Len(t, logged.Entries, 3)

	s.results = nil
	p.purge(t.Context())
	assert.Equal(t, "purge: database is down", logged.LastEntry().Message)
}

func TestStartPurgesAtOnceAndStops(t *testing.T) {
	t.Parallel()
	logger, _ := test.NewNullLogger()
	s := &store{t: t, results: []int{0}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		NewPurger(s, logger, 48*time.Hour).Start(ctx)
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	assert.Empty(t, s.results)
}
