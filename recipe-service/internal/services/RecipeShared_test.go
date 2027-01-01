package services

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shareRepository records the events that a share would store.
type shareRepository struct {
	RecipeRepositoryMock
	before []m.RecipeShare
	events []rmq.OutboxEvent
}

func (r *shareRepository) UpsertShare(share m.RecipeShare, buildOutbox func(before, after []m.RecipeShare) ([]rmq.OutboxEvent, error)) error {
	var err error
	r.events, err = buildOutbox(r.before, append(r.before, share))
	return err
}

func TestUpsertShareTellsOnlyAboutANewShare(t *testing.T) {
	t.Parallel()
	friend, household := uuid.NewString(), uuid.NewString()
	sharedAt := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	before := []m.RecipeShare{{RecipeID: shareTargetRecipe.ID, TargetType: m.ShareTargetGroup, TargetID: household, Permission: m.SharePermissionRead}}

	for name, test := range map[string]struct {
		share m.RecipeShareDTO
		want  []string
	}{
		"new":                {m.RecipeShareDTO{TargetType: m.ShareTargetUser, TargetID: friend, Permission: m.SharePermissionRead}, []string{rmq.RecipeAccessChangedRoutingKey, rmq.RecipeSharedRoutingKey}},
		"changed permission": {m.RecipeShareDTO{TargetType: m.ShareTargetGroup, TargetID: household, Permission: m.SharePermissionWrite}, []string{rmq.RecipeAccessChangedRoutingKey}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := &shareRepository{before: before}
			s := NewRecipeService(repo, &LoggerMock{}, WithClock(func() time.Time { return sharedAt }))

			_, err := s.UpsertShare(shareTargetRecipe.ID, shareOwnerID, test.share)

			require.NoError(t, err)
			keys := make([]string, len(repo.events))
			for i, event := range repo.events {
				keys[i] = event.RoutingKey
			}
			assert.Equal(t, test.want, keys)
			if len(repo.events) < 2 {
				return
			}
			var payload rmq.RecipeSharedPayload
			require.NoError(t, json.Unmarshal(repo.events[1].Payload, &payload))
			assert.Equal(t, rmq.RecipeSharedPayload{
				RecipeID: shareTargetRecipe.ID, TargetType: "user", TargetID: friend, SharedBy: shareOwnerID, SharedAt: sharedAt,
				SharesBefore: []rmq.ShareEntry{{TargetType: "group", TargetID: household, Permission: "read"}},
			}, payload)
		})
	}
}

func TestUpsertShareOfARecipeDeletedMeanwhile(t *testing.T) {
	t.Parallel()
	s := NewRecipeService(&RecipeRepositoryMock{}, &LoggerMock{})

	_, err := s.UpsertShare(shareTargetRecipe.ID, shareOwnerID,
		m.RecipeShareDTO{TargetType: m.ShareTargetGroup, TargetID: "notfound", Permission: m.SharePermissionRead})

	assert.EqualError(t, err, "not found")
}
