package services

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	m "notification-service/internal/models"

	"github.com/google/uuid"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	errDown = errors.New("database is down")
	now     = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
)

// memory is an EventRepository that follows the rules of the real one.
type memory struct {
	notifications []m.Notification
	members       map[[2]uuid.UUID]m.HouseholdMember
	// fail names the method that returns an error.
	fail string
}

func (r *memory) err(method string) error {
	if r.fail == method {
		return errDown
	}
	return nil
}

func (r *memory) Create(_ context.Context, notifications []m.Notification) error {
	for _, n := range notifications {
		if !slices.ContainsFunc(r.notifications, func(o m.Notification) bool { return o.EventID == n.EventID && o.UserID == n.UserID }) {
			r.notifications = append(r.notifications, n)
		}
	}
	return r.err("Create")
}

func (r *memory) ToldAboutRecipe(_ context.Context, kind m.Type, recipeID uuid.UUID, userIDs []uuid.UUID, since time.Time) ([]uuid.UUID, error) {
	var told []uuid.UUID
	for _, n := range r.notifications {
		var data m.RecipeShared
		_ = json.Unmarshal(n.Data, &data)
		if n.Type == kind && data.RecipeID == recipeID && slices.Contains(userIDs, n.UserID) && n.CreatedAt.After(since) {
			told = append(told, n.UserID)
		}
	}
	return told, r.err("ToldAboutRecipe")
}

func (r *memory) SaveMember(_ context.Context, member m.HouseholdMember) error {
	key := [2]uuid.UUID{member.HouseholdID, member.UserID}
	if r.members == nil {
		r.members = map[[2]uuid.UUID]m.HouseholdMember{}
	}
	if r.members[key].Version < member.Version {
		r.members[key] = member
	}
	return r.err("SaveMember")
}

func (r *memory) Members(_ context.Context, householdIDs []uuid.UUID) ([]m.HouseholdMember, error) {
	var members []m.HouseholdMember
	for _, member := range r.members {
		if slices.Contains(householdIDs, member.HouseholdID) && !member.Removed {
			members = append(members, member)
		}
	}
	return members, r.err("Members")
}

// notified returns who was notified, in any order.
func (r *memory) notified() []uuid.UUID {
	users := make([]uuid.UUID, len(r.notifications))
	for i, n := range r.notifications {
		users[i] = n.UserID
	}
	return users
}

func handle(t *testing.T, r *memory, key string, payload any) error {
	t.Helper()
	return handleEvent(t, r, key, uuid.New(), payload)
}

func handleEvent(t *testing.T, r *memory, key string, id uuid.UUID, payload any) error {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	return NewEventService(r).Handlers()[key](t.Context(), Event{ID: id, Body: body})
}

// household returns a repository with these members in one household.
func household(id uuid.UUID, members ...uuid.UUID) *memory {
	r := &memory{members: map[[2]uuid.UUID]m.HouseholdMember{}}
	for _, member := range members {
		r.members[[2]uuid.UUID{id, member}] = m.HouseholdMember{HouseholdID: id, UserID: member, HouseholdName: "Home", Version: 1}
	}
	return r
}

func toUser(id uuid.UUID) rmq.ShareEntry {
	return rmq.ShareEntry{TargetType: "user", TargetID: id.String()}
}

func toHousehold(id uuid.UUID) rmq.ShareEntry {
	return rmq.ShareEntry{TargetType: "group", TargetID: id.String()}
}

func shared(by uuid.UUID, with rmq.ShareEntry, before ...rmq.ShareEntry) rmq.RecipeSharedPayload {
	return rmq.RecipeSharedPayload{RecipeID: uuid.New(), TargetType: with.TargetType, TargetID: with.TargetID, SharedBy: by, SharedAt: now, SharesBefore: before}
}

func TestRecipeSharedNotifiesWhoGotAccess(t *testing.T) {
	t.Parallel()
	home, other, owner, alice, bob, carol := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()

	for name, test := range map[string]struct {
		event rmq.RecipeSharedPayload
		want  []uuid.UUID
	}{
		"a user":                               {shared(owner, toUser(alice)), []uuid.UUID{alice}},
		"a household of four":                  {shared(owner, toHousehold(home)), []uuid.UUID{alice, bob, carol}},
		"a household after one of its members": {shared(owner, toHousehold(home), toUser(alice)), []uuid.UUID{bob, carol}},
		"a user after their household":         {shared(owner, toUser(alice), toHousehold(home)), nil},
		"oneself":                              {shared(owner, toUser(owner)), nil},
		"an unknown household":                 {shared(owner, toHousehold(other)), nil},
		"something without a UUID":             {shared(owner, rmq.ShareEntry{TargetType: "group", TargetID: "friends"}), nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := household(home, owner, alice, bob, carol)
			require.NoError(t, handle(t, r, rmq.RecipeSharedRoutingKey, test.event))
			assert.ElementsMatch(t, test.want, r.notified())
		})
	}
}

func TestRecipeSharedData(t *testing.T) {
	t.Parallel()
	home, owner, alice := uuid.New(), uuid.New(), uuid.New()

	r := household(home, owner, alice)
	event := shared(owner, toHousehold(home))
	require.NoError(t, handle(t, r, rmq.RecipeSharedRoutingKey, event))
	require.Len(t, r.notifications, 1)
	assert.Equal(t, m.TypeRecipeShared, r.notifications[0].Type)
	assert.Equal(t, now, r.notifications[0].CreatedAt)
	assert.JSONEq(t, `{"recipe_id":"`+event.RecipeID.String()+`","actor_id":"`+owner.String()+`","household_id":"`+home.String()+`","household_name":"Home"}`, string(r.notifications[0].Data))

	r = &memory{}
	event = shared(owner, toUser(alice))
	require.NoError(t, handle(t, r, rmq.RecipeSharedRoutingKey, event))
	assert.JSONEq(t, `{"recipe_id":"`+event.RecipeID.String()+`","actor_id":"`+owner.String()+`"}`, string(r.notifications[0].Data))
}

func TestRecipeSharedAgain(t *testing.T) {
	t.Parallel()
	owner, alice := uuid.New(), uuid.New()
	r := &memory{}
	event := shared(owner, toUser(alice))
	require.NoError(t, handle(t, r, rmq.RecipeSharedRoutingKey, event))

	event.SharedAt = now.Add(23 * time.Hour)
	require.NoError(t, handle(t, r, rmq.RecipeSharedRoutingKey, event))
	assert.Len(t, r.notifications, 1, "within a day")

	require.NoError(t, handle(t, r, rmq.RecipeSharedRoutingKey, shared(owner, toUser(alice))))
	assert.Len(t, r.notifications, 2, "another recipe")

	event.SharedAt = now.Add(25 * time.Hour)
	id := uuid.New()
	for range 2 {
		require.NoError(t, handleEvent(t, r, rmq.RecipeSharedRoutingKey, id, event))
	}
	assert.Len(t, r.notifications, 3, "after a day, with the event delivered twice")
}

func TestMembersOfAHousehold(t *testing.T) {
	t.Parallel()
	home, owner, alice := uuid.New(), uuid.New(), uuid.New()
	member := func(user, by uuid.UUID, version time.Time) rmq.HouseholdMemberPayload {
		return rmq.HouseholdMemberPayload{HouseholdID: home, HouseholdName: "Home", UserID: user, ChangedBy: by, Version: version.UnixNano()}
	}
	current := func(r *memory) []uuid.UUID {
		members, _ := r.Members(t.Context(), []uuid.UUID{home})
		ids := make([]uuid.UUID, len(members))
		for i, member := range members {
			ids[i] = member.UserID
		}
		return ids
	}

	r := &memory{}
	require.NoError(t, handle(t, r, rmq.HouseholdMemberAddedRoutingKey, member(owner, owner, now)))
	assert.Empty(t, r.notifications, "made the household")

	replay := member(alice, uuid.Nil, now)
	replay.Replay = true
	require.NoError(t, handle(t, r, rmq.HouseholdMemberAddedRoutingKey, replay))
	assert.Empty(t, r.notifications, "was a member already")
	assert.ElementsMatch(t, []uuid.UUID{owner, alice}, current(r))

	require.NoError(t, handle(t, r, rmq.HouseholdMemberRemovedRoutingKey, member(alice, owner, now.Add(time.Hour))))
	require.NoError(t, handle(t, r, rmq.HouseholdMemberAddedRoutingKey, replay))
	assert.Equal(t, []uuid.UUID{owner}, current(r), "an older event does not bring them back")

	id := uuid.New()
	for range 2 {
		require.NoError(t, handleEvent(t, r, rmq.HouseholdMemberAddedRoutingKey, id, member(alice, owner, now.Add(2*time.Hour))))
	}
	require.Len(t, r.notifications, 1)
	assert.Equal(t, alice, r.notifications[0].UserID)
	assert.Equal(t, m.TypeHouseholdJoined, r.notifications[0].Type)
	assert.JSONEq(t, `{"household_id":"`+home.String()+`","household_name":"Home","actor_id":"`+owner.String()+`"}`, string(r.notifications[0].Data))
}

func TestEventsThatCannotBeHandled(t *testing.T) {
	t.Parallel()
	for key, handler := range NewEventService(&memory{}).Handlers() {
		for _, body := range []string{"", "[]", "{}"} {
			assert.ErrorIs(t, handler(t.Context(), Event{ID: uuid.New(), Body: []byte(body)}), ErrMalformed, "%s %q", key, body)
		}
	}
}

func TestEventsAreTriedAgainAfterAFailure(t *testing.T) {
	t.Parallel()
	added := rmq.HouseholdMemberPayload{HouseholdID: uuid.New(), UserID: uuid.New(), ChangedBy: uuid.New(), Version: 1}
	for method, event := range map[string]struct {
		key     string
		payload any
	}{
		"Members":         {rmq.RecipeSharedRoutingKey, shared(uuid.New(), toUser(uuid.New()))},
		"ToldAboutRecipe": {rmq.RecipeSharedRoutingKey, shared(uuid.New(), toUser(uuid.New()))},
		"Create":          {rmq.RecipeSharedRoutingKey, shared(uuid.New(), toUser(uuid.New()))},
		"SaveMember":      {rmq.HouseholdMemberAddedRoutingKey, added},
	} {
		err := handle(t, &memory{fail: method}, event.key, event.payload)
		assert.ErrorIs(t, err, errDown, method)
		assert.NotErrorIs(t, err, ErrMalformed, method)
	}
}
