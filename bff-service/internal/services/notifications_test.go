package services

import (
	"context"
	"testing"

	"bff-service/internal/clients"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeNotifications struct {
	data []string // the data of each notification
	err  error
}

func (f fakeNotifications) Notifications(_ context.Context, pagination m.PaginationRequest) (clients.NotificationPage, error) {
	page := clients.NotificationPage{UnreadCount: 9}
	page.Pagination = m.NewPaginationMetadata(pagination.Page, pagination.Limit, 40)
	for _, data := range f.data {
		page.Data = append(page.Data, clients.Notification{ID: uuid.New(), Type: "any", Data: []byte(data)})
	}
	return page, f.err
}

func TestNotificationsGetNames(t *testing.T) {
	t.Parallel()
	alice, gone, unreachable, open, closed := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	recipes := &backend{page: m.SinglePage([]m.RecipeDTO{{ID: open, Name: "Rendang"}})}
	s := &NotificationService{
		Notifications: fakeNotifications{data: []string{
			`{"recipe_id":"` + open.String() + `","actor_id":"` + alice.String() + `"}`,
			`{"recipe_id":"` + closed.String() + `","actor_id":"` + gone.String() + `"}`,
			`{"household_name":"Home","actor_id":"` + unreachable.String() + `"}`,
			`{"recipe_id":"` + open.String() + `"}`,
			`{}`,
		}},
		Recipes: recipes,
		Users:   fakeUsers{alice: "Alice", unreachable: ""},
		Logger:  nopLogger{},
	}

	page, err := s.List(t.Context(), m.PaginationRequest{Page: 2, Limit: 5})

	require.NoError(t, err)
	rendang := "Rendang"
	wantRecipes, wantActors := []*string{&rendang, nil, nil, &rendang, nil}, []string{"Alice", "Unknown user", "", "", ""}
	for i, item := range page.Data {
		assert.Equal(t, wantRecipes[i], item.RecipeName, i)
		assert.Equal(t, wantActors[i], item.ActorName, i)
	}
	assert.EqualValues(t, 9, page.UnreadCount)
	assert.Equal(t, 2, page.Pagination.Page)
	assert.Equal(t, []Warning{{PartUsers, "some user names could not be loaded"}}, page.Warnings)
	assert.Equal(t, clients.RecipeQuery{PaginationRequest: m.PaginationRequest{Page: 1, Limit: 2}, Scope: m.ScopeAll, IDs: []uuid.UUID{open, closed}}, recipes.listed)
}

func TestNotificationsWithoutRecipesAskForNone(t *testing.T) {
	t.Parallel()
	recipes := &backend{}
	s := &NotificationService{Notifications: fakeNotifications{}, Recipes: recipes, Users: fakeUsers{}, Logger: nopLogger{}}

	page, err := s.List(t.Context(), m.PaginationRequest{Page: 1, Limit: 25})

	require.NoError(t, err)
	assert.Equal(t, []NotificationItem{}, page.Data)
	assert.Empty(t, recipes.calls)
}

func TestNotificationsFail(t *testing.T) {
	t.Parallel()
	about := `{"recipe_id":"` + uuid.NewString() + `"}`
	for name, s := range map[string]*NotificationService{
		"no notifications": {Notifications: fakeNotifications{err: errDown}},
		"no recipes":       {Notifications: fakeNotifications{data: []string{about}}, Recipes: &backend{fail: map[string]error{"list": errDown}}, Users: fakeUsers{}},
		"broken data":      {Notifications: fakeNotifications{data: []string{`[`}}},
	} {
		_, err := s.List(t.Context(), m.PaginationRequest{Page: 1, Limit: 25})
		assert.Error(t, err, name)
	}
}
