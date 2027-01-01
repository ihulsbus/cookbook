// Package services decides who is notified of what, and lets users read their
// own notifications.
package services

import (
	"context"
	"errors"
	"time"

	m "notification-service/internal/models"

	"github.com/google/uuid"
	sm "github.com/ihulsbus/cookbook/shared/models"
)

// DefaultRetention is how long notifications are kept when it is not
// configured.
const DefaultRetention = 90 * 24 * time.Hour

// ErrNotFound means that the user has no such notification.
var ErrNotFound = errors.New("notification not found")

// NotificationRepository reads and updates stored notifications.
type NotificationRepository interface {
	List(ctx context.Context, userID uuid.UUID, pagination sm.PaginationRequest) (notifications []m.Notification, total, unread int64, err error)
	MarkRead(ctx context.Context, userID, id uuid.UUID, now time.Time) (bool, error)
	MarkAllRead(ctx context.Context, userID uuid.UUID, now time.Time) error
}

// NotificationService gives users access to their own notifications.
type NotificationService struct {
	repo NotificationRepository
}

// NewNotificationService builds a NotificationService.
func NewNotificationService(repo NotificationRepository) *NotificationService {
	return &NotificationService{repo: repo}
}

// List returns one page of userID's notifications, newest first.
func (s *NotificationService) List(ctx context.Context, userID uuid.UUID, pagination sm.PaginationRequest) (m.NotificationPage, error) {
	notifications, total, unread, err := s.repo.List(ctx, userID, pagination)
	if err != nil {
		return m.NotificationPage{}, err
	}

	data := make([]m.NotificationDTO, len(notifications))
	for i, notification := range notifications {
		data[i] = notification.ToDTO()
	}
	return m.NotificationPage{
		PaginatedResponse: sm.PaginatedResponse[m.NotificationDTO]{
			Data:       data,
			Pagination: sm.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
		},
		UnreadCount: unread,
	}, nil
}

// MarkRead marks one notification as read. It returns ErrNotFound for
// someone else's, the same as for one that does not exist.
func (s *NotificationService) MarkRead(ctx context.Context, userID, id uuid.UUID) error {
	found, err := s.repo.MarkRead(ctx, userID, id, time.Now())
	if err == nil && !found {
		return ErrNotFound
	}
	return err
}

// MarkAllRead marks all of userID's notifications as read.
func (s *NotificationService) MarkAllRead(ctx context.Context, userID uuid.UUID) error {
	return s.repo.MarkAllRead(ctx, userID, time.Now())
}
