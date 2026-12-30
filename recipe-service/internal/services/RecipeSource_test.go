package services

import (
	"testing"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sourceRepoFake holds one recipe and returns what is written to it.
type sourceRepoFake struct {
	RecipeRepositoryMock
	stored m.Recipe
	shares []m.RecipeShare
	writes int
}

func (f *sourceRepoFake) FindSingle(m.Recipe) (m.Recipe, error) { return f.stored, nil }

func (f *sourceRepoFake) FindShares(uuid.UUID) ([]m.RecipeShare, error) { return f.shares, nil }

func (f *sourceRepoFake) Create(recipe m.Recipe, _ rmq.OutboxEvent) (m.Recipe, error) {
	f.writes++
	f.stored = recipe
	return recipe, nil
}

func (f *sourceRepoFake) Update(recipe m.Recipe, _ func([]m.RecipeShare) (rmq.OutboxEvent, error)) (m.Recipe, error) {
	f.writes++
	f.stored = recipe
	return recipe, nil
}

func sourceOf(source m.RecipeSourceDTO) m.OptionalSource {
	return m.OptionalSource{Set: true, Value: &source}
}

func withSource(source m.RecipeSource) m.Recipe {
	return m.Recipe{
		ID: uuid.New(), Name: "pie", Description: "with apples", ServingCount: 4,
		OwnerID: ownerID, Visibility: m.VisibilityPrivate, Source: source,
	}
}

func TestRecipeCreate_Source(t *testing.T) {
	t.Parallel()
	repo := &sourceRepoFake{}
	s := NewRecipeService(repo, LoggerMock{}, WithBookURLTemplate("https://shop.example/{isbn}/buy"))

	created, err := s.Create(m.RecipeDTO{
		Name: "pie", Description: "with apples", ServingCount: 4,
		Source: sourceOf(m.RecipeSourceDTO{Type: m.SourceBook, Title: "Pies", ISBN: "0-306-40615-2"}),
	}, ownerID)

	require.NoError(t, err)
	assert.Equal(t, "9780306406157", repo.stored.Source.ISBN)
	assert.Equal(t, "https://shop.example/9780306406157/buy", created.Source.Value.BookURL)
}

func TestRecipeCreate_WithoutSource(t *testing.T) {
	t.Parallel()
	repo := &sourceRepoFake{}

	created, err := NewRecipeService(repo, LoggerMock{}).Create(m.RecipeDTO{Name: "pie", Description: "with apples", ServingCount: 4}, ownerID)

	require.NoError(t, err)
	assert.Equal(t, m.RecipeSource{}, repo.stored.Source)
	assert.Equal(t, m.OptionalSource{Set: true}, created.Source, "null in the response")
}

func TestRecipeSource_InvalidIsNotSaved(t *testing.T) {
	t.Parallel()
	repo := &sourceRepoFake{stored: withSource(m.RecipeSource{})}
	s := NewRecipeService(repo, LoggerMock{})
	bad := m.RecipeDTO{
		Name: "pie", Description: "with apples", ServingCount: 4,
		Source: sourceOf(m.RecipeSourceDTO{Type: m.SourceWebsite, URL: "javascript:alert(1)"}),
	}

	var invalid *InvalidSourceError
	_, err := s.Create(bad, ownerID)
	require.ErrorAs(t, err, &invalid)
	assert.EqualError(t, err, "source: url must be an absolute http or https URL")

	_, err = s.Update(bad, ownerID, nil)
	require.ErrorAs(t, err, &invalid)
	assert.Zero(t, repo.writes)
}

func TestRecipeUpdate_Source(t *testing.T) {
	t.Parallel()
	old := m.RecipeSource{Type: m.SourceMagazine, Title: "Bake", Issue: "2026-04", Page: "8"}

	tests := []struct {
		name   string
		source m.OptionalSource
		want   m.RecipeSource
	}{
		{"absent leaves it alone", m.OptionalSource{}, old},
		{"null removes it", m.OptionalSource{Set: true}, m.RecipeSource{}},
		{"another type replaces all of it", sourceOf(m.RecipeSourceDTO{Type: m.SourceOwn}), m.RecipeSource{Type: m.SourceOwn}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := &sourceRepoFake{stored: withSource(old)}

			_, err := NewRecipeService(repo, LoggerMock{}).Update(m.RecipeDTO{ID: repo.stored.ID, Source: tt.source}, ownerID, nil)

			require.NoError(t, err)
			assert.Equal(t, tt.want, repo.stored.Source)
		})
	}
}

func TestRecipeFindSingle_SourceIsSharedWithReaders(t *testing.T) {
	t.Parallel()
	reader := uuid.New()
	repo := &sourceRepoFake{
		stored: withSource(m.RecipeSource{Type: m.SourceBook, Title: "Pies", ISBN: "9780306406157"}),
		shares: []m.RecipeShare{{TargetType: m.ShareTargetUser, TargetID: reader.String(), Permission: m.SharePermissionRead}},
	}

	found, err := NewRecipeService(repo, LoggerMock{}).FindSingle(m.RecipeDTO{ID: repo.stored.ID}, reader, nil)

	require.NoError(t, err)
	assert.Equal(t, "https://libris.nl/zoek?q=9780306406157", found.Source.Value.BookURL)
}

func TestCheckBookURLTemplate(t *testing.T) {
	t.Parallel()

	for template, valid := range map[string]bool{
		DefaultBookURLTemplate:        true,
		"https://shop.example/{isbn}": true,
		"https://shop.example/":       false,
		"javascript:alert({isbn})":    false,
		"shop.example/{isbn}":         false,
		"":                            false,
	} {
		t.Run(template, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, valid, CheckBookURLTemplate(template) == nil)
		})
	}
}
