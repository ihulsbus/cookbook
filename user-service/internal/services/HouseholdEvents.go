package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"

	"user-service/internal/authentik"
)

// changeMembers runs change, which adds members to or removes them from
// household g in Authentik, and publishes event for each of them. members are
// UUIDs of users.
func (s *UserService) changeMembers(ctx context.Context, g authentik.Group, event rmq.Event, changedBy uuid.UUID, members []string, change func() error) error {
	events, err := memberEvents(g, event, members, rmq.HouseholdMemberPayload{
		ChangedBy: changedBy,
		Version:   time.Now().UnixNano(),
	})
	if err != nil {
		return err
	}
	return s.repo.SaveEvents(ctx, events, change)
}

// announceCreated publishes that ownerID is a member of the new household g.
// Its ID is only known once it exists, so unlike other changes this one is
// undone when the event cannot be stored.
func (s *UserService) announceCreated(ctx context.Context, g authentik.Group, ownerID uuid.UUID) error {
	err := s.changeMembers(ctx, g, rmq.HouseholdMemberAddedEvent, ownerID, []string{ownerID.String()}, func() error { return nil })
	if err == nil {
		return nil
	}
	// The caller may be gone by now, and the household has to go anyway.
	return errors.Join(err, s.authentik.DeleteGroup(context.WithoutCancel(ctx), g.PK))
}

// memberUUIDs returns the UUIDs of g's members, without users who no longer
// exist.
func (s *UserService) memberUUIDs(ctx context.Context, g authentik.Group) ([]string, error) {
	members := make([]string, 0, len(g.Users))
	for _, pk := range g.Users {
		user, err := s.authentik.GetUserByPK(ctx, pk)
		if errors.Is(err, authentik.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		members = append(members, user.UUID)
	}
	return members, nil
}

// RepublishMemberships publishes every current membership once more, marked as
// a replay, to fill the table of a consumer that missed them. It returns how
// many households and members there are.
func (s *UserService) RepublishMemberships(ctx context.Context) (households, members int, err error) {
	// From before reading them, so that a change made meanwhile is newer.
	version := time.Now().UnixNano()

	groups, err := s.authentik.ListGroups(ctx)
	if err != nil {
		return 0, 0, err
	}

	for _, g := range groups {
		if !isHousehold(g) {
			continue
		}
		uuids, err := s.memberUUIDs(ctx, g)
		if err != nil {
			return households, members, fmt.Errorf("members of household %s: %w", g.PK, err)
		}
		events, err := memberEvents(g, rmq.HouseholdMemberAddedEvent, uuids, rmq.HouseholdMemberPayload{Version: version, Replay: true})
		if err != nil {
			return households, members, err
		}
		if err := s.repo.SaveEvents(ctx, events, func() error { return nil }); err != nil {
			return households, members, err
		}
		households++
		members += len(events)
	}
	return households, members, nil
}

// memberEvents returns event for each of members, with the rest of its content
// from payload.
func memberEvents(g authentik.Group, event rmq.Event, members []string, payload rmq.HouseholdMemberPayload) ([]rmq.OutboxEvent, error) {
	var err error
	if payload.HouseholdID, err = uuid.Parse(g.PK); err != nil {
		return nil, fmt.Errorf("household %q has a non-UUID id: %w", g.PK, err)
	}
	payload.HouseholdName = g.Name

	events := make([]rmq.OutboxEvent, len(members))
	for i, member := range members {
		if payload.UserID, err = uuid.Parse(member); err != nil {
			return nil, fmt.Errorf("user %q has a non-UUID id: %w", member, err)
		}
		event.Payload = payload
		if events[i], err = rmq.NewOutboxEntry(event); err != nil {
			return nil, err
		}
	}
	return events, nil
}
