package services

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fullBackend() *backend {
	recipe, flour, salt, gram := uuid.New(), uuid.New(), uuid.New(), someID()
	return &backend{
		recipe: m.RecipeDTO{ID: recipe, Name: "bread", OwnerID: uuid.New(), ServingCount: 2, Permissions: &m.RecipePermissions{CanEdit: true}},
		// Deliberately out of order.
		amounts:      []m.AmountDTO{{IngredientID: salt, UnitID: gram, Position: 2, Section: "To finish"}, {IngredientID: flour, UnitID: gram, Position: 1}},
		ingredients:  []m.IngredientDTO{{ID: flour, Name: "flour"}, {ID: salt, Name: "salt"}},
		units:        []m.UnitDTO{{ID: gram.UUID, FullName: "gram", ShortName: "g"}},
		instructions: []m.InstructionDTO{{Sequence: 2, Description: "bake"}, {Sequence: 1, Description: "knead"}},
		metadata:     []m.RecipeMetadataDTO{{RecipeID: recipe, PreparationTime: 30}},
		images:       []m.ImageDataDTO{{EntityID: recipe, URL: "https://img"}},
		fail:         map[string]error{},
	}
}

func parts(warnings []Warning) []Part {
	found := []Part{}
	for _, warning := range warnings {
		found = append(found, warning.Part)
	}
	return found
}

func TestRecipe_Complete(t *testing.T) {
	t.Parallel()
	b := fullBackend()

	got, err := b.reader().Recipe(context.Background(), b.recipe.ID)

	require.NoError(t, err)
	assert.Equal(t, "bread", got.Name)
	require.Len(t, got.Ingredients, 2)
	assert.Equal(t, "flour", got.Ingredients[0].Name)
	assert.Equal(t, "g", got.Ingredients[0].UnitShortName)
	assert.Empty(t, got.Ingredients[0].Section)
	assert.Equal(t, "gram", got.Ingredients[1].UnitName)
	assert.Equal(t, "To finish", got.Ingredients[1].Section)
	assert.Equal(t, "knead", got.Instructions[0].Description)
	assert.Equal(t, 30, got.Metadata.PreparationTime)
	assert.Equal(t, "https://img", got.Images[0].URL)
	assert.Equal(t, m.RecipePermissions{CanEdit: true}, got.Permissions)
	assert.Empty(t, got.Warnings)
}

// recipe-service decides access, so a refusal must stop everything else.
func TestRecipe_RefusalStopsAtTheGate(t *testing.T) {
	t.Parallel()
	b := fullBackend()
	b.fail["get"] = errNotFound

	_, err := b.reader().Recipe(context.Background(), b.recipe.ID)

	assert.ErrorIs(t, err, errNotFound)
	assert.Equal(t, []string{"get"}, b.calls)
}

func TestRecipe_PartialFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		failing      string
		wantWarnings []Part
		wantErr      bool
	}{
		{failing: "images", wantWarnings: []Part{PartImages}},
		{failing: "metadata", wantWarnings: []Part{PartMetadata}},
		{failing: "ingredients", wantWarnings: []Part{PartNames}},
		{failing: "units", wantWarnings: []Part{PartNames}},
		{failing: "amounts", wantErr: true},
		{failing: "instructions", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.failing, func(t *testing.T) {
			t.Parallel()
			b := fullBackend()
			b.fail[tt.failing] = errDown

			got, err := b.reader().Recipe(context.Background(), b.recipe.ID)

			if tt.wantErr {
				assert.ErrorIs(t, err, ErrUpstream)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantWarnings, parts(got.Warnings))
			assert.Len(t, got.Ingredients, 2)
		})
	}
}

func TestRecipe_IngredientWithoutAmount(t *testing.T) {
	t.Parallel()
	b := fullBackend()
	b.amounts = []m.AmountDTO{{IngredientID: b.ingredients[0].ID}}
	b.units = []m.UnitDTO{}

	got, err := b.reader().Recipe(context.Background(), b.recipe.ID)
	require.NoError(t, err)
	body, err := json.Marshal(got.Ingredients)

	require.NoError(t, err)
	assert.JSONEq(t, `[{"ingredient_id":"`+b.ingredients[0].ID.String()+`","name":"flour","quantity":"0","position":0,"optional":false}]`, string(body))
	assert.Empty(t, got.Warnings)
}

func TestRecipe_EmptyListsAreNotNull(t *testing.T) {
	t.Parallel()
	b := &backend{recipe: m.RecipeDTO{ID: uuid.New()}}

	got, err := b.reader().Recipe(context.Background(), b.recipe.ID)
	require.NoError(t, err)

	body, err := json.Marshal(got)
	require.NoError(t, err)
	for _, field := range []string{"ingredients", "instructions", "images", "warnings"} {
		assert.Contains(t, string(body), `"`+field+`":[]`)
	}
	assert.Contains(t, string(body), `"metadata":null`)
}

func browseBackend() (*backend, uuid.UUID) {
	me, other := uuid.New(), uuid.New()
	first, second := uuid.New(), uuid.New()
	return &backend{
		page: m.PaginatedResponse[m.RecipeDTO]{
			Data: []m.RecipeDTO{
				{ID: first, Name: "bread", OwnerID: me, Visibility: m.VisibilityPrivate},
				{ID: second, Name: "soup", OwnerID: other, Visibility: m.VisibilityPublic},
			},
			Pagination: m.NewPaginationMetadata(1, 25, 2),
		},
		metadata: []m.RecipeMetadataDTO{{RecipeID: first, PreparationTime: 30, Tags: []m.TagDTO{{Name: "easy"}}}},
		images:   []m.ImageDataDTO{{EntityID: first, URL: "https://old"}, {EntityID: first, URL: "https://new"}},
		names:    map[uuid.UUID]string{me: "Me", other: "Someone"},
		fail:     map[string]error{},
	}, me
}

func TestBrowse_Cards(t *testing.T) {
	t.Parallel()
	b, me := browseBackend()

	got, err := b.reader().Browse(context.Background(), me, BrowseQuery{Search: "x"})

	require.NoError(t, err)
	require.Len(t, got.Data, 2)
	assert.Equal(t, RecipeCard{
		ID: b.page.Data[0].ID, Name: "bread", CoverImageURL: "https://old", PrepTime: 30,
		Tags: []m.TagDTO{{Name: "easy"}}, OwnerDisplayName: "Me", Visibility: m.VisibilityPrivate,
	}, got.Data[0])
	assert.Equal(t, RecipeCard{
		ID: b.page.Data[1].ID, Name: "soup", Tags: []m.TagDTO{}, OwnerDisplayName: "Someone", Visibility: m.VisibilityPublic,
	}, got.Data[1])
	assert.Equal(t, int64(2), got.Pagination.Total)
	assert.Empty(t, got.Warnings)
	assert.Equal(t, "x", b.listed.Search)
	assert.Equal(t, "created_at:desc", b.listed.Sort)
	assert.Nil(t, b.listed.IDs)
	assert.NotContains(t, b.calls, "search")
}

// The point of the endpoint: the number of calls must not grow with the page.
func TestBrowse_CallsDoNotGrowWithThePage(t *testing.T) {
	t.Parallel()
	owner := uuid.New()
	b := &backend{}
	for range 100 {
		b.page.Data = append(b.page.Data, m.RecipeDTO{ID: uuid.New(), OwnerID: owner})
	}

	_, err := b.reader().Browse(context.Background(), owner, BrowseQuery{})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"list", "metadata", "images", "user"}, b.calls)
}

func TestBrowse_Shared(t *testing.T) {
	t.Parallel()
	me, other := uuid.New(), uuid.New()

	tests := []struct {
		name       string
		scope      m.RecipeListScope
		owner      uuid.UUID
		visibility m.Visibility
		want       bool
	}{
		{"own private", m.ScopeAll, me, m.VisibilityPrivate, false},
		{"public of someone else", m.ScopeAll, other, m.VisibilityPublic, false},
		{"private of someone else", m.ScopeAll, other, m.VisibilityPrivate, true},
		{"public in the public list", m.ScopePublic, other, m.VisibilityPublic, false},
		{"public but listed as shared", m.ScopeShared, other, m.VisibilityPublic, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := &backend{}
			b.page.Data = []m.RecipeDTO{{ID: uuid.New(), OwnerID: tt.owner, Visibility: tt.visibility}}

			got, err := b.reader().Browse(context.Background(), me, BrowseQuery{Scope: tt.scope})

			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Data[0].Shared)
			assert.Equal(t, tt.visibility, got.Data[0].Visibility)
		})
	}
}

func TestBrowse_Failures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		failing      string
		err          error
		wantErr      error
		wantWarnings []Part
	}{
		{failing: "list", err: errNotFound, wantErr: errNotFound},
		{failing: "search", err: errDown, wantErr: ErrUpstream},
		{failing: "metadata", err: errDown, wantWarnings: []Part{PartMetadata}},
		{failing: "images", err: errDown, wantWarnings: []Part{PartImages}},
		{failing: "user", err: errDown, wantWarnings: []Part{PartOwners}},
		{failing: "user", err: errNotFound, wantWarnings: []Part{}},
	}

	for _, tt := range tests {
		t.Run(tt.failing+" "+tt.err.Error(), func(t *testing.T) {
			t.Parallel()
			b, me := browseBackend()
			b.matches = []uuid.UUID{b.page.Data[0].ID}
			b.fail[tt.failing] = tt.err

			got, err := b.reader().Browse(context.Background(), me, BrowseQuery{Tag: uuid.New()})

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, got.Data, 2)
			assert.Equal(t, tt.wantWarnings, parts(got.Warnings))
		})
	}
}

func TestBrowse_Filter(t *testing.T) {
	t.Parallel()

	t.Run("no match is an empty page, not an unfiltered one", func(t *testing.T) {
		t.Parallel()
		b, me := browseBackend()

		got, err := b.reader().Browse(context.Background(), me, BrowseQuery{Category: uuid.New(), Pagination: m.NormalizePagination(1, 25)})

		require.NoError(t, err)
		assert.NotNil(t, got.Data)
		assert.Empty(t, got.Data)
		assert.Equal(t, []string{"search"}, b.calls)
	})

	t.Run("too many matches are cut with a warning", func(t *testing.T) {
		t.Parallel()
		b, me := browseBackend()
		b.matches = make([]uuid.UUID, hh.MaxFilterIDs+1)

		got, err := b.reader().Browse(context.Background(), me, BrowseQuery{Tag: uuid.New()})

		require.NoError(t, err)
		assert.Len(t, b.listed.IDs, hh.MaxFilterIDs)
		assert.Equal(t, []Part{PartFilter}, parts(got.Warnings))
	})
}
