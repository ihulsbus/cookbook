package services

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"user-service/internal/authentik"
)

// sentEvent is what matters of a stored event, without its version.
type sentEvent struct {
	key     string
	payload rmq.HouseholdMemberPayload
}

// takeEvents returns the events stored since the last call.
func takeEvents(t *testing.T, repo *fakeRepo) []sentEvent {
	t.Helper()
	events := make([]sentEvent, len(repo.events))
	for i, row := range repo.events {
		events[i].key = row.RoutingKey
		require.NoError(t, json.Unmarshal(row.Payload, &events[i].payload))
		assert.WithinDuration(t, time.Now(), time.Unix(0, events[i].payload.Version), time.Minute)
		events[i].payload.Version = 0
	}
	repo.events = nil
	return events
}

func TestHouseholdChangesPublishEvents(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, ak, repo := newTestService()
	owner, alice, bob := uuid.New(), uuid.New(), uuid.New()
	ak.addUser(authentik.User{PK: 1, UUID: owner.String(), Username: "owner"})
	ak.addUser(authentik.User{PK: 2, UUID: alice.String(), Username: "alice"})
	ak.addUser(authentik.User{PK: 3, UUID: bob.String(), Username: "bob"})

	household, err := s.CreateHousehold(ctx, owner, "Home")
	require.NoError(t, err)
	event := func(key string, user, changedBy uuid.UUID) sentEvent {
		return sentEvent{key, rmq.HouseholdMemberPayload{HouseholdID: uuid.MustParse(household.ID), HouseholdName: "Home", UserID: user, ChangedBy: changedBy}}
	}
	const added, removed = rmq.HouseholdMemberAddedRoutingKey, rmq.HouseholdMemberRemovedRoutingKey
	assert.Equal(t, []sentEvent{event(added, owner, owner)}, takeEvents(t, repo), "created")

	for range 2 { // the second time changes nothing
		_, err = s.AddMember(ctx, household.ID, owner, "alice")
		require.NoError(t, err)
	}
	_, err = s.AddMember(ctx, household.ID, owner, "bob")
	require.NoError(t, err)
	assert.Equal(t, []sentEvent{event(added, alice, owner), event(added, bob, owner)}, takeEvents(t, repo), "added")

	require.NoError(t, s.RemoveMember(ctx, household.ID, owner, alice))
	require.NoError(t, s.LeaveHousehold(ctx, household.ID, bob))
	assert.Equal(t, []sentEvent{event(removed, alice, owner), event(removed, bob, bob)}, takeEvents(t, repo), "removed and left")

	_, err = s.AddMember(ctx, household.ID, owner, "alice")
	require.NoError(t, err)
	_, err = s.AddMember(ctx, household.ID, owner, "bob")
	require.NoError(t, err)
	takeEvents(t, repo)
	delete(ak.usersByPK, 3) // bob's account is gone
	require.NoError(t, s.DeleteHousehold(ctx, household.ID, owner))
	assert.Equal(t, []sentEvent{event(removed, owner, owner), event(removed, alice, owner)}, takeEvents(t, repo), "deleted")
}

func TestHouseholdDoesNotChangeWithoutItsEvent(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, ak, repo := newTestService()
	owner := uuid.New()
	ak.addUser(authentik.User{PK: 1, UUID: owner.String(), Username: "owner"})
	ak.addUser(authentik.User{PK: 2, UUID: uuid.NewString(), Username: "alice"})
	household, err := s.CreateHousehold(ctx, owner, "Home")
	require.NoError(t, err)
	repo.eventsErr = errors.New("database is down")

	_, err = s.AddMember(ctx, household.ID, owner, "alice")
	assert.EqualError(t, err, "internal server error")
	assert.Equal(t, []int{1}, ak.groups[household.ID].Users)

	assert.EqualError(t, s.DeleteHousehold(ctx, household.ID, owner), "internal server error")
	assert.Contains(t, ak.groups, household.ID)

	_, err = s.CreateHousehold(ctx, owner, "Second home")
	assert.EqualError(t, err, "internal server error")
	_, err = ak.FindGroupByName(ctx, "Second home", ak.groups[household.ID].Parent)
	assert.ErrorIs(t, err, authentik.ErrNotFound)
}

func TestRepublishMemberships(t *testing.T) {
	t.Parallel()
	s, ak, repo := newTestService()
	alice := uuid.New()
	ak.addUser(authentik.User{PK: 1, UUID: alice.String(), Username: "alice"})
	id := uuid.New()
	ak.groups[id.String()] = authentik.Group{PK: id.String(), Name: "Home", Users: []int{1, 99}, Attributes: map[string]any{"cookbook_household": true}}
	ak.groups["admins"] = authentik.Group{PK: uuid.NewString(), Name: "cookbook-admin", Users: []int{1}}

	households, members, err := s.RepublishMemberships(t.Context())

	require.NoError(t, err)
	assert.Equal(t, 1, households)
	assert.Equal(t, 1, members)
	assert.Equal(t, []sentEvent{{rmq.HouseholdMemberAddedRoutingKey,
		rmq.HouseholdMemberPayload{HouseholdID: id, HouseholdName: "Home", UserID: alice, Replay: true}}}, takeEvents(t, repo))
}
