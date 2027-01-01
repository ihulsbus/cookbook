package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	m "notification-service/internal/models"

	"github.com/google/uuid"
	sm "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
)

// sharedAgainWithin is how long a recipe that is shared again with the same
// user gives no new notification.
const sharedAgainWithin = 24 * time.Hour

// ErrMalformed means that an event can never be handled.
var ErrMalformed = errors.New("malformed event")

// EventRepository stores what events lead to.
type EventRepository interface {
	Create(ctx context.Context, notifications []m.Notification) error
	ToldAboutRecipe(ctx context.Context, kind m.Type, recipeID uuid.UUID, userIDs []uuid.UUID, since time.Time) ([]uuid.UUID, error)
	SaveMember(ctx context.Context, member m.HouseholdMember) error
	Members(ctx context.Context, householdIDs []uuid.UUID) ([]m.HouseholdMember, error)
}

// Event is one message from another service.
type Event struct {
	ID   uuid.UUID
	Body []byte
}

// Handler handles one kind of event. The same event can come more than once,
// so every step has to be safe to repeat. A malformed event gives ErrMalformed;
// after any other error it is tried again.
type Handler func(ctx context.Context, event Event) error

// EventService turns events of other services into notifications.
type EventService struct {
	repo EventRepository
}

// NewEventService builds an EventService.
func NewEventService(repo EventRepository) *EventService {
	return &EventService{repo: repo}
}

// Handlers returns the handler for each routing key. For a new kind of
// notification, add its type to the models and its handler here, and its text
// to the frontend.
func (s *EventService) Handlers() map[string]Handler {
	return map[string]Handler{
		rmq.RecipeSharedRoutingKey:           s.recipeShared,
		rmq.HouseholdMemberAddedRoutingKey:   s.memberAdded,
		rmq.HouseholdMemberRemovedRoutingKey: s.memberRemoved,
	}
}

// recipeShared tells everyone who can open the recipe because of this share,
// and could not before. Who shared it always could.
func (s *EventService) recipeShared(ctx context.Context, event Event) error {
	var shared rmq.RecipeSharedPayload
	if err := json.Unmarshal(event.Body, &shared); err != nil || shared.RecipeID == uuid.Nil || shared.SharedAt.IsZero() {
		return ErrMalformed
	}

	targets, household, err := s.reached(ctx, []rmq.ShareEntry{{TargetType: shared.TargetType, TargetID: shared.TargetID}})
	if err != nil {
		return err
	}
	before, _, err := s.reached(ctx, shared.SharesBefore)
	if err != nil {
		return err
	}
	told, err := s.repo.ToldAboutRecipe(ctx, m.TypeRecipeShared, shared.RecipeID, targets, shared.SharedAt.Add(-sharedAgainWithin))
	if err != nil {
		return fmt.Errorf("find earlier notifications: %w", err)
	}

	data := m.RecipeShared{RecipeID: shared.RecipeID, ActorID: shared.SharedBy}
	if household != nil {
		data.HouseholdID, data.HouseholdName = &household.HouseholdID, household.HouseholdName
	}
	return s.notify(ctx, event.ID, shared.SharedAt, m.TypeRecipeShared, data,
		without(targets, append(append(before, told...), shared.SharedBy)))
}

// memberAdded tells the new member of a household, unless they made it
// themselves or the event only repeats an existing membership.
func (s *EventService) memberAdded(ctx context.Context, event Event) error {
	added, err := s.saveMember(ctx, event, false)
	if err != nil || added.Replay || added.ChangedBy == added.UserID {
		return err
	}
	return s.notify(ctx, event.ID, time.Unix(0, added.Version), m.TypeHouseholdJoined,
		m.HouseholdJoined{HouseholdID: added.HouseholdID, HouseholdName: added.HouseholdName, ActorID: added.ChangedBy},
		[]uuid.UUID{added.UserID})
}

func (s *EventService) memberRemoved(ctx context.Context, event Event) error {
	_, err := s.saveMember(ctx, event, true)
	return err
}

// saveMember updates the local table of household members.
func (s *EventService) saveMember(ctx context.Context, event Event, removed bool) (rmq.HouseholdMemberPayload, error) {
	var member rmq.HouseholdMemberPayload
	if err := json.Unmarshal(event.Body, &member); err != nil ||
		member.HouseholdID == uuid.Nil || member.UserID == uuid.Nil || member.Version == 0 {
		return member, ErrMalformed
	}

	if err := s.repo.SaveMember(ctx, m.HouseholdMember{
		HouseholdID:   member.HouseholdID,
		UserID:        member.UserID,
		HouseholdName: member.HouseholdName,
		Version:       member.Version,
		Removed:       removed,
	}); err != nil {
		return member, fmt.Errorf("save household member: %w", err)
	}
	return member, nil
}

// reached returns the users that shares give access to, directly or through a
// household, and one of the members if there is a household. Every target that
// is no UUID is skipped, because no user or household has it.
func (s *EventService) reached(ctx context.Context, shares []rmq.ShareEntry) ([]uuid.UUID, *m.HouseholdMember, error) {
	var users, households []uuid.UUID
	for _, share := range shares {
		id, err := uuid.Parse(share.TargetID)
		if err != nil {
			continue
		}
		switch sm.ShareTargetType(share.TargetType) {
		case sm.ShareTargetUser:
			users = append(users, id)
		case sm.ShareTargetGroup:
			households = append(households, id)
		}
	}

	members, err := s.repo.Members(ctx, households)
	if err != nil {
		return nil, nil, fmt.Errorf("find household members: %w", err)
	}
	for _, member := range members {
		users = append(users, member.UserID)
	}
	if len(members) == 0 {
		return users, nil, nil
	}
	return users, &members[0], nil
}

// notify stores a notification for each of users. Storing is all it does:
// another way to deliver notifications belongs behind the stored ones.
func (s *EventService) notify(ctx context.Context, eventID uuid.UUID, at time.Time, kind m.Type, data any, users []uuid.UUID) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode %s: %w", kind, err)
	}

	notifications := make([]m.Notification, len(users))
	for i, user := range users {
		notifications[i] = m.Notification{ID: sm.NewID(), EventID: eventID, UserID: user, Type: kind, Data: encoded, CreatedAt: at}
	}
	if err := s.repo.Create(ctx, notifications); err != nil {
		return fmt.Errorf("store %s: %w", kind, err)
	}
	return nil
}

// without returns users except those in excluded.
func without(users, excluded []uuid.UUID) []uuid.UUID {
	skip := make(map[uuid.UUID]struct{}, len(excluded))
	for _, user := range excluded {
		skip[user] = struct{}{}
	}

	var kept []uuid.UUID
	for _, user := range users {
		if _, excluded := skip[user]; !excluded {
			kept = append(kept, user)
		}
	}
	return kept
}
