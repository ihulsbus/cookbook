package services

import (
	"context"
	"encoding/json"
	"fmt"

	"bff-service/internal/clients"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"golang.org/x/sync/errgroup"
)

// NotificationReader reads the caller's notifications.
type NotificationReader interface {
	Notifications(ctx context.Context, pagination m.PaginationRequest) (clients.NotificationPage, error)
}

// NotificationItem is a notification with the names of what it is about, as
// far as the caller may see them now.
type NotificationItem struct {
	clients.Notification
	// RecipeName is nil when the notification is about no recipe, or about one
	// that the caller can no longer open.
	RecipeName *string `json:"recipe_name"`
	// ActorName is who caused it. Empty when the name could not be loaded.
	ActorName string `json:"actor_name"`
}

// NotificationPage is one page of notifications, newest first.
type NotificationPage struct {
	m.PaginatedResponse[NotificationItem]
	UnreadCount int64     `json:"unread_count"`
	Warnings    []Warning `json:"warnings"`
}

// subject is the part of a notification's data that has a name to look up.
// Every type uses the same keys, so a new one needs no change here.
type subject struct {
	RecipeID uuid.UUID `json:"recipe_id"`
	ActorID  uuid.UUID `json:"actor_id"`
}

// NotificationService adds names to the caller's notifications.
type NotificationService struct {
	Notifications NotificationReader
	Recipes       RecipeReader
	Users         UserReader
	Logger        m.LoggerInterface
}

// List returns one page of the caller's notifications. It fails when the
// recipes cannot be loaded: without them, a recipe that the caller can open
// would look like one that is gone.
func (s *NotificationService) List(ctx context.Context, pagination m.PaginationRequest) (NotificationPage, error) {
	found, err := s.Notifications.Notifications(ctx, pagination)
	if err != nil {
		return NotificationPage{}, err
	}

	subjects := make([]subject, len(found.Data))
	for i, notification := range found.Data {
		if err := json.Unmarshal(notification.Data, &subjects[i]); err != nil {
			return NotificationPage{}, fmt.Errorf("data of notification %s: %w", notification.ID, err)
		}
	}

	var recipes, actors map[uuid.UUID]string
	var actorsErr error
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() (err error) {
		recipes, err = s.recipeNames(groupCtx, unique(subjects, func(s subject) uuid.UUID { return s.RecipeID }))
		return err
	})
	group.Go(func() error {
		actors, actorsErr = userNames(groupCtx, s.Users, unique(subjects, func(s subject) uuid.UUID { return s.ActorID }), unknownUserName)
		return nil // the rest is still useful
	})
	if err := group.Wait(); err != nil {
		return NotificationPage{}, err
	}

	page := NotificationPage{UnreadCount: found.UnreadCount, Warnings: []Warning{}}
	if actorsErr != nil {
		hh.LogWithRequestID(ctx, s.Logger).Warnf("degraded response, %s: %v", PartUsers, actorsErr)
		page.Warnings = append(page.Warnings, Warning{Part: PartUsers, Message: "some user names could not be loaded"})
	}
	page.Pagination = found.Pagination
	page.Data = make([]NotificationItem, len(found.Data))
	for i, notification := range found.Data {
		page.Data[i] = NotificationItem{Notification: notification, ActorName: actors[subjects[i].ActorID]}
		if name, ok := recipes[subjects[i].RecipeID]; ok {
			page.Data[i].RecipeName = &name
		}
	}
	return page, nil
}

// recipeNames returns the names of the recipes that the caller may open now,
// so not of those in the trash or no longer shared with them.
func (s *NotificationService) recipeNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// One page of notifications never has more recipes than fit in one page.
	found, err := s.Recipes.List(ctx, clients.RecipeQuery{
		PaginationRequest: m.PaginationRequest{Page: 1, Limit: len(ids)},
		Scope:             m.ScopeAll,
		IDs:               ids,
	})
	if err != nil {
		return nil, upstream(PartRecipe, err)
	}

	names := make(map[uuid.UUID]string, len(found.Data))
	for _, recipe := range found.Data {
		names[recipe.ID] = recipe.Name
	}
	return names, nil
}
