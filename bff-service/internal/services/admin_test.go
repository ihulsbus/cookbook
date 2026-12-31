package services

import (
	"context"
	"testing"

	"bff-service/internal/clients"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeLog is the change log of one service.
type fakeLog struct {
	entries []changelog.Entry
	users   []uuid.UUID
	err     error
	filter  *changelog.Filter
}

func (l *fakeLog) Changes(_ context.Context, filter changelog.Filter) ([]changelog.Entry, error) {
	l.filter = &filter
	return l.entries[:min(len(l.entries), filter.Limit)], l.err
}

func (l *fakeLog) ChangeUsers(context.Context) ([]uuid.UUID, error) { return l.users, l.err }

type fakeGaps struct {
	count int64
	err   error
}

func (g fakeGaps) CountGaps(context.Context) (int64, error) { return g.count, g.err }

func (g fakeGaps) CountUnknownAllergens(context.Context) (int64, error) { return 7, nil }

// fakeUsers knows some names; "" is a user whose name cannot be loaded.
type fakeUsers map[uuid.UUID]string

func (u fakeUsers) DisplayName(_ context.Context, id uuid.UUID) (string, error) {
	name, ok := u[id]
	if !ok {
		return "", &clients.Error{Service: "user-service", StatusCode: 404}
	}
	if name == "" {
		return "", errDown
	}
	return name, nil
}

func TestChangesCombinesTheLogs(t *testing.T) {
	t.Parallel()
	alice, gone, unreachable := uuid.New(), uuid.New(), uuid.New()
	// Oldest first, and alternating between the services.
	ids := []uuid.UUID{m.NewID(), m.NewID(), m.NewID(), m.NewID()}
	ingredients := &fakeLog{entries: []changelog.Entry{{ID: ids[2], UserID: &gone}, {ID: ids[0], UserID: &alice}}}
	metadata := &fakeLog{entries: []changelog.Entry{{ID: ids[3], UserID: &unreachable}, {ID: ids[1]}}}
	s := &AdminService{IngredientLog: ingredients, MetadataLog: metadata, Users: fakeUsers{alice: "Alice", unreachable: ""}, Logger: nopLogger{}}

	page, err := s.Changes(t.Context(), changelog.Filter{Limit: 4})
	require.NoError(t, err)
	names := make([]string, len(page.Data))
	for i, entry := range page.Data {
		assert.Equal(t, ids[3-i], entry.ID, "newest first")
		names[i] = entry.UserName
	}
	assert.Equal(t, []string{"", "Unknown user", "System", "Alice"}, names)
	assert.Nil(t, page.Next)
	assert.Equal(t, []Warning{{PartUsers, "some user names could not be loaded"}}, page.Warnings)

	page, err = s.Changes(t.Context(), changelog.Filter{Limit: 3})
	require.NoError(t, err)
	assert.Len(t, page.Data, 3)
	assert.Equal(t, ids[1], *page.Next)

	_, err = s.Changes(t.Context(), changelog.Filter{Limit: 100})
	require.NoError(t, err)
	assert.Equal(t, MaxChanges+1, ingredients.filter.Limit)
}

func TestChangesAsksOnlyTheServiceOfTheKind(t *testing.T) {
	t.Parallel()
	for kind, inMetadata := range map[changelog.Kind]bool{
		changelog.KindIngredient: false, changelog.KindUnit: false,
		changelog.KindTag: true, changelog.KindCategory: true, changelog.KindCuisine: true,
	} {
		ingredients, metadata := &fakeLog{}, &fakeLog{}
		asked, other := ingredients, metadata
		if inMetadata {
			asked, other = metadata, ingredients
		}
		other.err = errDown
		s := &AdminService{IngredientLog: ingredients, MetadataLog: metadata, Users: fakeUsers{}, Logger: nopLogger{}}

		page, err := s.Changes(t.Context(), changelog.Filter{Kind: kind, Limit: 5})

		require.NoError(t, err, kind)
		assert.Equal(t, []ChangeEntry{}, page.Data)
		assert.Equal(t, kind, asked.filter.Kind)
		assert.Nil(t, other.filter)
	}
}

func TestChangesFailsWithAnIncompleteLog(t *testing.T) {
	t.Parallel()
	s := &AdminService{IngredientLog: &fakeLog{}, MetadataLog: &fakeLog{err: errDown}, Users: fakeUsers{}, Logger: nopLogger{}}

	_, err := s.Changes(t.Context(), changelog.Filter{Limit: 5})
	assert.ErrorIs(t, err, errDown)
	_, err = s.ChangeUsers(t.Context())
	assert.ErrorIs(t, err, errDown)
}

func TestChangeUsers(t *testing.T) {
	t.Parallel()
	alice, bob, gone, unreachable := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	s := &AdminService{
		IngredientLog: &fakeLog{users: []uuid.UUID{bob, gone, alice}},
		MetadataLog:   &fakeLog{users: []uuid.UUID{unreachable, alice}},
		Users:         fakeUsers{alice: "Alice", bob: "Bob", unreachable: ""},
		Logger:        nopLogger{},
	}

	users, err := s.ChangeUsers(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []ChangeUser{{unreachable, ""}, {alice, "Alice"}, {bob, "Bob"}, {gone, "Unknown user"}}, users)
}

func TestProblems(t *testing.T) {
	t.Parallel()
	count, unknown := int64(3), int64(7)

	s := &AdminService{Gaps: fakeGaps{count: count}, Logger: nopLogger{}}
	assert.Equal(t, []Problem{{ProblemMissingValues, &count}, {ProblemUnknownAllergens, &unknown}}, s.Problems(t.Context()))

	s.Gaps = fakeGaps{err: errDown}
	assert.Equal(t, []Problem{{ProblemMissingValues, nil}, {ProblemUnknownAllergens, &unknown}}, s.Problems(t.Context()), "one failure does not affect the others")
}
