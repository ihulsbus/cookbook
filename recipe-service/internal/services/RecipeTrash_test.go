package services

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// trashRepoFake overrides the trash methods of RecipeRepositoryMock and
// records what the service passed in.
type trashRepoFake struct {
	RecipeRepositoryMock

	trashed    m.Recipe
	findErr    error
	restoreErr error
	purgeIDs   []uuid.UUID
	trashList  []m.Recipe

	gotCutoff time.Time
	gotOutbox []rmq.OutboxEvent
}

func (f *trashRepoFake) FindTrashed(recipeID uuid.UUID) (m.Recipe, error) {
	if f.findErr != nil {
		return m.Recipe{}, f.findErr
	}
	if recipeID != f.trashed.ID {
		return m.Recipe{}, errors.New("not found")
	}
	return f.trashed, nil
}

func (f *trashRepoFake) Restore(recipe m.Recipe, cutoff time.Time, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) (m.Recipe, error) {
	f.gotCutoff = cutoff
	if f.restoreErr != nil {
		return m.Recipe{}, f.restoreErr
	}
	outbox, err := buildOutbox(nil)
	if err != nil {
		return m.Recipe{}, err
	}
	f.gotOutbox = append(f.gotOutbox, outbox)
	recipe.DeletedAt = gorm.DeletedAt{}
	return recipe, nil
}

func (f *trashRepoFake) FindAllTrashed(pagination m.PaginationRequest, ownerID uuid.UUID, cutoff time.Time, filter m.RecipeFilter, sortColumn string, sortDirection string) ([]m.Recipe, int64, error) {
	f.gotCutoff = cutoff
	return f.trashList, int64(len(f.trashList)), nil
}

func (f *trashRepoFake) PurgeExpired(cutoff time.Time, limit int, buildOutbox func(m.Recipe) (rmq.OutboxEvent, error)) (int, error) {
	f.gotCutoff = cutoff
	for _, id := range f.purgeIDs {
		outbox, err := buildOutbox(m.Recipe{ID: id})
		if err != nil {
			return 0, err
		}
		f.gotOutbox = append(f.gotOutbox, outbox)
	}
	return len(f.purgeIDs), nil
}

var trashNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func newTrashService(repo *trashRepoFake) *RecipeService {
	return NewRecipeService(repo, &LoggerMock{},
		WithTrashRetention(30*24*time.Hour),
		WithClock(func() time.Time { return trashNow }),
	)
}

func trashedRecipe(owner uuid.UUID, deletedAgo time.Duration) m.Recipe {
	return m.Recipe{
		ID:         uuid.New(),
		Name:       "trashed",
		OwnerID:    owner,
		Visibility: m.VisibilityShared,
		DeletedAt:  gorm.DeletedAt{Time: trashNow.Add(-deletedAgo), Valid: true},
	}
}

func TestRecipeRestore(t *testing.T) {
	owner := uuid.New()

	tests := []struct {
		name       string
		recipe     m.Recipe
		requester  uuid.UUID
		restoreErr error
		wantErr    string
	}{
		{name: "owner within window", recipe: trashedRecipe(owner, 24*time.Hour), requester: owner},
		{name: "owner on the last day", recipe: trashedRecipe(owner, 30*24*time.Hour-time.Minute), requester: owner},
		{name: "window passed", recipe: trashedRecipe(owner, 31*24*time.Hour), requester: owner, wantErr: "not found"},
		{name: "not the owner", recipe: trashedRecipe(owner, time.Hour), requester: uuid.New(), wantErr: "not found"},
		{name: "lost race with purger", recipe: trashedRecipe(owner, time.Hour), requester: owner, restoreErr: errors.New("not found"), wantErr: "not found"},
		{name: "repository failure", recipe: trashedRecipe(owner, time.Hour), requester: owner, restoreErr: errors.New("db down"), wantErr: "internal server error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &trashRepoFake{trashed: tt.recipe, restoreErr: tt.restoreErr}
			s := newTrashService(repo)

			got, err := s.Restore(tt.recipe.ID, tt.requester)

			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.recipe.ID, got.ID)
			assert.Nil(t, got.DeletedAt)
			assert.Equal(t, trashNow.Add(-30*24*time.Hour), repo.gotCutoff)

			require.Len(t, repo.gotOutbox, 1)
			assert.Equal(t, rmq.RecipeAccessChangedRoutingKey, repo.gotOutbox[0].RoutingKey)
			var state rmq.RecipeAccessState
			require.NoError(t, json.Unmarshal(repo.gotOutbox[0].Payload, &state))
			assert.False(t, state.Deleted)
			assert.Equal(t, tt.recipe.ID, state.RecipeID)
			assert.Equal(t, trashNow.UnixNano(), state.Version)
		})
	}
}

func TestRecipeRestore_NotTrashed(t *testing.T) {
	s := newTrashService(&trashRepoFake{})

	_, err := s.Restore(uuid.New(), uuid.New())

	assert.EqualError(t, err, "not found")
}

func TestRecipeFindAll_TrashScope(t *testing.T) {
	owner := uuid.New()
	deleted := trashedRecipe(owner, 10*24*time.Hour)
	repo := &trashRepoFake{trashList: []m.Recipe{deleted}}
	s := newTrashService(repo)

	got, err := s.FindAll(m.NormalizePagination(1, 25), owner, nil, m.ScopeTrash, m.RecipeFilter{}, "")

	require.NoError(t, err)
	require.Len(t, got.Data, 1)
	assert.Equal(t, trashNow.Add(-30*24*time.Hour), repo.gotCutoff)
	require.NotNil(t, got.Data[0].DeletedAt)
	require.NotNil(t, got.Data[0].PurgeAt)
	assert.Equal(t, deleted.DeletedAt.Time.Add(30*24*time.Hour), *got.Data[0].PurgeAt)
}

func TestRecipePurgeExpired_PublishesPurgedEvents(t *testing.T) {
	ids := []uuid.UUID{uuid.New(), uuid.New()}
	repo := &trashRepoFake{purgeIDs: ids}
	s := newTrashService(repo)
	cutoff := trashNow.Add(-30 * 24 * time.Hour)

	n, err := s.PurgeExpired(cutoff, 10)

	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, cutoff, repo.gotCutoff)
	require.Len(t, repo.gotOutbox, 2)
	for i, outbox := range repo.gotOutbox {
		assert.Equal(t, rmq.RecipePurgedRoutingKey, outbox.RoutingKey)
		assert.Equal(t, rmq.CurrentSchemaVersion, outbox.SchemaVersion)
		var payload rmq.RecipePurgedPayload
		require.NoError(t, json.Unmarshal(outbox.Payload, &payload))
		assert.Equal(t, ids[i], payload.RecipeID)
		assert.True(t, payload.PurgedAt.Equal(trashNow))
	}
}

func TestWithTrashRetention_IgnoresNonPositive(t *testing.T) {
	s := NewRecipeService(&RecipeRepositoryMock{}, &LoggerMock{}, WithTrashRetention(0))

	assert.Equal(t, DefaultTrashRetention, s.TrashRetention())
}
