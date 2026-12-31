package services

import (
	"errors"
	"testing"

	"ingredient-service/internal/services/invalid"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeStore is the repository and the catalog in memory.
type fakeStore struct {
	states  map[uuid.UUID]m.AllergenStates
	amounts []m.Amount
	err     error
}

func (f *fakeStore) FindByIngredients([]uuid.UUID) (map[uuid.UUID]m.AllergenStates, error) {
	return f.states, f.err
}

func (f *fakeStore) Update(id, _ uuid.UUID, change func(m.AllergenStates) m.AllergenStates) (m.AllergenStates, error) {
	if f.err == nil {
		f.states[id] = change(f.states[id])
	}
	return f.states[id], f.err
}

func (f *fakeStore) FindAmounts([]uuid.UUID) ([]m.Amount, error) { return f.amounts, f.err }

func (f *fakeStore) FindRecipesWithout(*oidc.Principal, []m.Allergen, bool) ([]uuid.UUID, error) {
	return []uuid.UUID{uuid.Nil}, f.err
}

func (f *fakeStore) FindSingle(ingredient m.Ingredient) (m.Ingredient, error) {
	if _, ok := f.states[ingredient.ID]; !ok {
		return m.Ingredient{}, errors.New("not found")
	}
	return ingredient, nil
}

func free(except ...m.Allergen) m.AllergenStates {
	states := m.AllergenStates{}
	for _, allergen := range m.Allergens {
		states[allergen] = m.AllergenFree
	}
	for _, allergen := range except {
		delete(states, allergen)
	}
	return states
}

func TestUpdateChangesOnlyWhatIsGiven(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	store := &fakeStore{states: map[uuid.UUID]m.AllergenStates{id: {"milk": m.AllergenFree, "nuts": m.AllergenFree}}}
	s := NewAllergenService(store, store)

	got, err := s.Update(id, m.IngredientAllergensDTO{Allergens: []m.AllergenStateDTO{{Allergen: "gluten", State: m.AllergenContains}, {Allergen: "nuts", State: m.AllergenUnknown}}}, uuid.New())

	require.NoError(t, err)
	require.Len(t, got.Allergens, 14)
	for _, item := range got.Allergens {
		want := map[m.Allergen]m.AllergenState{"gluten": m.AllergenContains, "milk": m.AllergenFree}[item.Allergen]
		if want == "" {
			want = m.AllergenUnknown
		}
		assert.Equal(t, want, item.State, item.Allergen)
	}
	assert.Equal(t, m.AllergenStates{"gluten": m.AllergenContains, "milk": m.AllergenFree}, store.states[id], "unknown is not stored")

	found, err := s.Find(id)
	require.NoError(t, err)
	assert.Equal(t, got, found)
	_, err = s.Find(uuid.New())
	assert.EqualError(t, err, "not found")
}

func TestUpdateRefusesMistakes(t *testing.T) {
	t.Parallel()
	for name, items := range map[string][]m.AllergenStateDTO{
		"allergen": {{Allergen: "water", State: m.AllergenFree}},
		"state":    {{Allergen: "milk", State: "no"}},
		"empty":    {{Allergen: "milk"}},
		"twice":    {{Allergen: "milk", State: m.AllergenFree}, {Allergen: "milk", State: m.AllergenContains}},
	} {
		_, err := NewAllergenService(&fakeStore{}, nil).Update(uuid.New(), m.IngredientAllergensDTO{Allergens: items}, uuid.New())
		var invalidErr invalid.Error
		assert.ErrorAs(t, err, &invalidErr, name)
	}
}

func TestForRecipes(t *testing.T) {
	t.Parallel()
	flour, butter, stock, water := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	floured := free()
	floured["gluten"] = m.AllergenContains
	buttered := free("nuts")
	buttered["milk"] = m.AllergenContains
	states := map[uuid.UUID]m.AllergenStates{flour: floured, butter: buttered, water: free()}
	line := func(ingredient uuid.UUID, optional bool) m.Amount {
		return m.Amount{IngredientID: ingredient, Optional: optional}
	}
	contains := func(allergen m.Allergen, optionalOnly bool, ids ...uuid.UUID) m.ContainedAllergenDTO {
		return m.ContainedAllergenDTO{Allergen: allergen, OptionalOnly: optionalOnly, IngredientIDs: ids}
	}
	allBut := func(known ...m.Allergen) []m.Allergen {
		var rest []m.Allergen
		for _, allergen := range m.Allergens {
			if !assert.ObjectsAreEqual(known, []m.Allergen{allergen}) {
				rest = append(rest, allergen)
			}
		}
		return rest
	}

	tests := []struct {
		name         string
		amounts      []m.Amount
		wantContains []m.ContainedAllergenDTO
		wantUnknown  []m.Allergen
		wantBecause  []uuid.UUID
	}{
		{"nothing at all", []m.Amount{line(water, false)}, []m.ContainedAllergenDTO{}, []m.Allergen{}, []uuid.UUID{}},
		{"no ingredients", nil, []m.ContainedAllergenDTO{}, m.Allergens, []uuid.UUID{}},
		{"contains wins from unknown", []m.Amount{line(flour, false), line(stock, false)}, []m.ContainedAllergenDTO{contains("gluten", false, flour)}, allBut("gluten"), []uuid.UUID{stock}},
		{"optional only", []m.Amount{line(water, false), line(flour, true)}, []m.ContainedAllergenDTO{contains("gluten", true, flour)}, []m.Allergen{}, []uuid.UUID{}},
		{"optional in one section, not in another", []m.Amount{line(flour, true), line(flour, false)}, []m.ContainedAllergenDTO{contains("gluten", false, flour)}, []m.Allergen{}, []uuid.UUID{}},
		{"an optional ingredient can be unknown", []m.Amount{line(flour, false), line(butter, true)}, []m.ContainedAllergenDTO{contains("gluten", false, flour), contains("milk", true, butter)}, []m.Allergen{"nuts"}, []uuid.UUID{butter}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			recipe := uuid.New()
			for i := range tt.amounts {
				tt.amounts[i].RecipeID = recipe
			}
			store := &fakeStore{states: states, amounts: tt.amounts}

			got, err := NewAllergenService(store, store).ForRecipes([]uuid.UUID{recipe})

			require.NoError(t, err)
			assert.Equal(t, []m.RecipeAllergensDTO{{RecipeID: recipe, Contains: tt.wantContains, Unknown: tt.wantUnknown, UnknownIngredientIDs: tt.wantBecause}}, got)
		})
	}

	_, err := NewAllergenService(&fakeStore{err: errors.New("down")}, nil).ForRecipes([]uuid.UUID{uuid.New()})
	assert.EqualError(t, err, "down")
}
