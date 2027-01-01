//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const notificationPath = "/api/v2/notification"

type notification struct {
	ID        uuid.UUID         `json:"id"`
	Type      string            `json:"type"`
	Data      map[string]string `json:"data"`
	CreatedAt time.Time         `json:"created_at"`
	ReadAt    *time.Time        `json:"read_at"`
}

type notificationPage struct {
	Data        []notification       `json:"data"`
	Pagination  m.PaginationMetadata `json:"pagination"`
	UnreadCount int                  `json:"unread_count"`
}

// notificationsOf returns caller's notifications, newest first.
func notificationsOf(t *testing.T, caller user) notificationPage {
	t.Helper()
	return decode[notificationPage](t, send(t, caller, http.MethodGet, env.notification, notificationPath, nil), http.StatusOK)
}

// publishEvent is publishJSON with the ID that a service's outbox gives it.
func publishEvent(t *testing.T, channel *amqp.Channel, routingKey string, id uuid.UUID, payload any) {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	require.NoError(t, channel.PublishWithContext(t.Context(), exchange, routingKey, true, false, amqp.Publishing{
		ContentType: "application/json", DeliveryMode: amqp.Persistent, Headers: amqp.Table{"event_id": id.String()}, Body: body,
	}))
}

// waitUntilNotified returns once notification-service has handled everything
// that was published on channel so far.
func waitUntilNotified(t *testing.T, channel *amqp.Channel) {
	t.Helper()
	marker := rmq.HouseholdMemberPayload{HouseholdID: uuid.New(), UserID: uuid.New(), Version: 1, Replay: true}
	publishEvent(t, channel, rmq.HouseholdMemberAddedRoutingKey, uuid.New(), marker)
	waitForMember(t, marker.HouseholdID, marker.UserID, true)
}

// waitForMember waits until notification-service knows whether userID is in
// the household.
func waitForMember(t *testing.T, householdID, userID uuid.UUID, want bool) {
	t.Helper()
	eventually(t, func() (bool, error) {
		var member bool
		err := env.notification.db.QueryRow(t.Context(),
			`SELECT count(*) > 0 FROM household_members WHERE household_id = $1 AND user_id = $2 AND NOT removed`, householdID, userID).Scan(&member)
		return member == want, err
	}, "user %s in household %s: %t", userID, householdID, want)
}

// waitUntilPublished returns once s has published everything it has done.
func waitUntilPublished(t *testing.T, s *service) {
	t.Helper()
	eventually(t, func() (bool, error) {
		var waiting int
		err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM outbox_events WHERE published_at IS NULL`).Scan(&waiting)
		return waiting == 0, err
	}, "%s-service has published its events", s.name)
}

// createHousehold creates a household of owner and members through
// user-service, and waits until notification-service knows them.
func createHousehold(t *testing.T, owner user, members ...user) uuid.UUID {
	t.Helper()
	household := decode[struct {
		ID uuid.UUID `json:"id"`
	}](t, send(t, owner, http.MethodPost, env.user, "/api/v2/user/households", map[string]string{"name": "Home " + uuid.NewString()}), http.StatusCreated)
	for _, member := range members {
		added := send(t, owner, http.MethodPost, env.user, "/api/v2/user/households/"+household.ID.String()+"/members", map[string]string{"query": member.id.String()})
		require.Equal(t, http.StatusOK, added.status, string(added.body))
	}
	for _, member := range append(members, owner) {
		waitForMember(t, household.ID, member.id, true)
	}
	return household.ID
}

func shareRecipe(t *testing.T, owner user, recipeID uuid.UUID, kind m.ShareTargetType, target uuid.UUID, permission m.SharePermission) {
	t.Helper()
	shared := send(t, owner, http.MethodPut, env.recipe, "/api/v2/recipe/"+recipeID.String()+"/shares",
		m.RecipeShareDTO{TargetType: kind, TargetID: target.String(), Permission: permission})
	require.Equal(t, http.StatusOK, shared.status, string(shared.body))
}

func TestHouseholdIsNotifiedOfASharedRecipe(t *testing.T) {
	owner, alice, bob, carol, later := env.issuer.newUser(t), env.issuer.newUser(t), env.issuer.newUser(t), env.issuer.newUser(t), env.issuer.newUser(t)
	channel := openChannel(t)
	household := createHousehold(t, owner, alice, bob, carol)
	recipe := createRecipe(t, owner)

	shareRecipe(t, owner, recipe.ID, m.ShareTargetGroup, household, m.SharePermissionRead)
	// None of these gives anyone access who did not have it.
	shareRecipe(t, owner, recipe.ID, m.ShareTargetGroup, household, m.SharePermissionWrite)
	shareRecipe(t, owner, recipe.ID, m.ShareTargetUser, alice.id, m.SharePermissionWrite)
	waitUntilPublished(t, env.recipe)
	waitUntilNotified(t, channel)
	added := send(t, owner, http.MethodPost, env.user, "/api/v2/user/households/"+household.String()+"/members", map[string]string{"query": later.id.String()})
	require.Equal(t, http.StatusOK, added.status, string(added.body))
	waitForMember(t, household, later.id, true)
	waitUntilNotified(t, channel)

	assert.Empty(t, notificationsOf(t, owner).Data, "did it all")
	for _, member := range []user{alice, bob, carol} {
		page := notificationsOf(t, member)
		require.Len(t, page.Data, 2)
		assert.Equal(t, 2, page.UnreadCount)
		assert.Equal(t, "recipe_shared", page.Data[0].Type)
		assert.Equal(t, recipe.ID.String(), page.Data[0].Data["recipe_id"])
		assert.Equal(t, household.String(), page.Data[0].Data["household_id"])
		assert.Equal(t, owner.id.String(), page.Data[0].Data["actor_id"])
		assert.Equal(t, "household_joined", page.Data[1].Type)
	}
	page := notificationsOf(t, later)
	require.Len(t, page.Data, 1)
	assert.Equal(t, "household_joined", page.Data[0].Type)
}

func TestSharingAgainWithinADayNotifiesOnce(t *testing.T) {
	owner, alice := env.issuer.newUser(t), env.issuer.newUser(t)
	channel := openChannel(t)
	recipe := createRecipe(t, owner)
	again := func() {
		shareRecipe(t, owner, recipe.ID, m.ShareTargetUser, alice.id, m.SharePermissionRead)
		removed := send(t, owner, http.MethodDelete, env.recipe, "/api/v2/recipe/"+recipe.ID.String()+"/shares/user/"+alice.id.String(), nil)
		require.Less(t, removed.status, 300, string(removed.body))
		shareRecipe(t, owner, recipe.ID, m.ShareTargetUser, alice.id, m.SharePermissionRead)
		waitUntilPublished(t, env.recipe)
		waitUntilNotified(t, channel)
	}

	again()
	assert.Len(t, notificationsOf(t, alice).Data, 1)

	removed := send(t, owner, http.MethodDelete, env.recipe, "/api/v2/recipe/"+recipe.ID.String()+"/shares/user/"+alice.id.String(), nil)
	require.Less(t, removed.status, 300, string(removed.body))
	_, err := env.notification.db.Exec(t.Context(), `UPDATE notifications SET created_at = created_at - interval '25 hours' WHERE user_id = $1`, alice.id)
	require.NoError(t, err)
	again()
	assert.Len(t, notificationsOf(t, alice).Data, 2, "a day later")
}

func TestSameEventTwiceNotifiesOnce(t *testing.T) {
	alice, event := env.issuer.newUser(t), uuid.New()
	channel := openChannel(t)
	for range 2 {
		publishEvent(t, channel, rmq.HouseholdMemberAddedRoutingKey, event,
			rmq.HouseholdMemberPayload{HouseholdID: uuid.New(), UserID: alice.id, ChangedBy: uuid.New(), Version: time.Now().UnixNano()})
	}
	waitUntilNotified(t, channel)

	assert.Len(t, notificationsOf(t, alice).Data, 1)
}

func TestReadingNotifications(t *testing.T) {
	alice, bob := env.issuer.newUser(t), env.issuer.newUser(t)
	channel := openChannel(t)
	start := time.Now()
	for i := range 3 {
		publishEvent(t, channel, rmq.HouseholdMemberAddedRoutingKey, uuid.New(),
			rmq.HouseholdMemberPayload{HouseholdID: uuid.New(), UserID: alice.id, ChangedBy: uuid.New(), Version: start.Add(time.Duration(i) * time.Minute).UnixNano()})
	}
	waitUntilNotified(t, channel)

	page := notificationsOf(t, alice)
	require.Len(t, page.Data, 3)
	assert.True(t, page.Data[0].CreatedAt.After(page.Data[1].CreatedAt) && page.Data[1].CreatedAt.After(page.Data[2].CreatedAt), "newest first")
	first := page.Data[0].ID
	read := func(caller user, id uuid.UUID) int {
		return send(t, caller, http.MethodPost, env.notification, notificationPath+"/"+id.String()+"/read", nil).status
	}

	assert.Equal(t, http.StatusNotFound, read(bob, first))
	assert.Empty(t, notificationsOf(t, bob).Data)
	assert.Equal(t, 3, notificationsOf(t, alice).UnreadCount)

	assert.Equal(t, http.StatusNoContent, read(alice, first))
	page = notificationsOf(t, alice)
	assert.Equal(t, 2, page.UnreadCount)
	require.NotNil(t, page.Data[0].ReadAt)
	readAt := *page.Data[0].ReadAt

	assert.Equal(t, http.StatusNoContent, send(t, bob, http.MethodPost, env.notification, notificationPath+"/read-all", nil).status)
	assert.Equal(t, 2, notificationsOf(t, alice).UnreadCount, "someone else's")
	assert.Equal(t, http.StatusNoContent, send(t, alice, http.MethodPost, env.notification, notificationPath+"/read-all", nil).status)
	assert.Equal(t, http.StatusNoContent, read(alice, first))
	page = decode[notificationPage](t, send(t, alice, http.MethodGet, env.notification, notificationPath+"?limit=1", nil), http.StatusOK)
	assert.Zero(t, page.UnreadCount)
	require.Len(t, page.Data, 1)
	assert.True(t, page.Pagination.HasNext)
	assert.Equal(t, readAt, *page.Data[0].ReadAt, "keeps when it was read first")
}

func TestMembershipsCanBeLoadedWithoutNotifying(t *testing.T) {
	owner, alice, bob := env.issuer.newUser(t), env.issuer.newUser(t), env.issuer.newUser(t)
	household := createHousehold(t, owner, alice, bob)
	left := send(t, bob, http.MethodPost, env.user, "/api/v2/user/households/"+household.String()+"/leave", nil)
	require.Less(t, left.status, 300, string(left.body))
	waitForMember(t, household, bob.id, false)
	before := notificationsOf(t, alice).Pagination.Total
	// As on an installation from before notification-service.
	_, err := env.notification.db.Exec(t.Context(), `DELETE FROM household_members WHERE household_id = $1`, household)
	require.NoError(t, err)

	output, err := env.user.command("--republish-memberships").CombinedOutput()
	require.NoError(t, err, string(output))
	assert.Contains(t, string(output), "members queued")

	waitForMember(t, household, alice.id, true)
	waitForMember(t, household, owner.id, true)
	waitUntilPublished(t, env.user)
	waitUntilNotified(t, openChannel(t))
	waitForMember(t, household, bob.id, false)
	assert.Equal(t, before, notificationsOf(t, alice).Pagination.Total)
}

func TestSharingWorksWhileNotificationServiceIsDown(t *testing.T) {
	owner, alice := env.issuer.newUser(t), env.issuer.newUser(t)
	recipe := createRecipe(t, owner)

	env.notification.terminate()
	shareRecipe(t, owner, recipe.ID, m.ShareTargetUser, alice.id, m.SharePermissionRead)
	sharedAt := time.Now()
	waitUntilPublished(t, env.recipe)
	require.NoError(t, env.notification.start())
	require.NoError(t, env.notification.waitReady(t.Context(), time.Minute))

	var page notificationPage
	eventually(t, func() (bool, error) {
		page = notificationsOf(t, alice)
		return len(page.Data) == 1, nil
	}, "the event is handled once the service is back")
	assert.WithinDuration(t, sharedAt, page.Data[0].CreatedAt, 5*time.Second, "has the time of sharing")
}

func TestOldNotificationsAreDeleted(t *testing.T) {
	alice := env.issuer.newUser(t)
	_, err := env.notification.db.Exec(t.Context(), `INSERT INTO notifications (id, event_id, user_id, type, data, created_at) VALUES
		(uuidv7(), uuidv7(), $1, 'recipe_shared', '{}', now() - interval '91 days'),
		(uuidv7(), uuidv7(), $1, 'recipe_shared', '{}', now() - interval '89 days')`, alice.id)
	require.NoError(t, err)

	// It deletes them when it starts, and then every hour.
	env.notification.terminate()
	require.NoError(t, env.notification.start())
	require.NoError(t, env.notification.waitReady(t.Context(), time.Minute))

	eventually(t, func() (bool, error) { return len(notificationsOf(t, alice).Data) == 1, nil }, "only the recent one is left")
}
