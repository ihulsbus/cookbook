package services

import (
	"context"
	"testing"
	"time"

	m "notification-service/internal/models"

	"github.com/google/uuid"
	sm "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stored answers with one notification, which is the only one that exists.
type stored struct {
	notification m.Notification
	err          error
}

func (s stored) List(context.Context, uuid.UUID, sm.PaginationRequest) ([]m.Notification, int64, int64, error) {
	return []m.Notification{s.notification}, 30, 4, s.err
}

func (s stored) MarkRead(_ context.Context, userID, id uuid.UUID, _ time.Time) (bool, error) {
	return userID == s.notification.UserID && id == s.notification.ID, s.err
}

func (s stored) MarkAllRead(context.Context, uuid.UUID, time.Time) error { return s.err }

func TestNotifications(t *testing.T) {
	t.Parallel()
	n := m.Notification{ID: uuid.New(), UserID: uuid.New(), Type: m.TypeRecipeShared, Data: []byte(`{}`), CreatedAt: now}
	s := NewNotificationService(stored{notification: n})

	page, err := s.List(t.Context(), n.UserID, sm.PaginationRequest{Page: 2, Limit: 25})
	require.NoError(t, err)
	assert.Equal(t, []m.NotificationDTO{n.ToDTO()}, page.Data)
	assert.Equal(t, sm.NewPaginationMetadata(2, 25, 30), page.Pagination)
	assert.EqualValues(t, 4, page.UnreadCount)

	assert.NoError(t, s.MarkRead(t.Context(), n.UserID, n.ID))
	assert.ErrorIs(t, s.MarkRead(t.Context(), uuid.New(), n.ID), ErrNotFound, "someone else's")
	assert.NoError(t, s.MarkAllRead(t.Context(), n.UserID))
}

func TestNotificationsWithoutDatabase(t *testing.T) {
	t.Parallel()
	s := NewNotificationService(stored{err: errDown})

	_, err := s.List(t.Context(), uuid.New(), sm.PaginationRequest{})
	assert.ErrorIs(t, err, errDown)
	assert.ErrorIs(t, s.MarkRead(t.Context(), uuid.New(), uuid.New()), errDown)
	assert.ErrorIs(t, s.MarkAllRead(t.Context(), uuid.New()), errDown)
}
