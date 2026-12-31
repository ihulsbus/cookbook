//go:build integration

package integration

import (
	"bytes"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func allergensPath(ingredient m.IngredientDTO) string {
	return ingredientPath + "/" + ingredient.ID.String() + "/allergens"
}

func getAllergens(t *testing.T, caller user, ingredient m.IngredientDTO) m.AllergenStates {
	t.Helper()
	return toStates(decode[m.IngredientAllergensDTO](t, send(t, caller, http.MethodGet, env.ingredient, allergensPath(ingredient), nil), http.StatusOK))
}

func toStates(dto m.IngredientAllergensDTO) m.AllergenStates {
	states := m.AllergenStates{}
	for _, item := range dto.Allergens {
		states[item.Allergen] = item.State
	}
	return states
}

// setAllergens records states, and free for every allergen not in it if rest.
func setAllergens(t *testing.T, admin user, ingredient m.IngredientDTO, states m.AllergenStates, rest bool) {
	t.Helper()
	var body m.IngredientAllergensDTO
	for _, allergen := range m.Allergens {
		state, ok := states[allergen]
		if !ok && rest {
			state, ok = m.AllergenFree, true
		}
		if ok {
			body.Allergens = append(body.Allergens, m.AllergenStateDTO{Allergen: allergen, State: state})
		}
	}
	saved := send(t, admin, http.MethodPut, env.ingredient, allergensPath(ingredient), body)
	require.Equal(t, http.StatusOK, saved.status, string(saved.body))
}

func recipeWith(t *testing.T, owner user, ingredients ...m.IngredientDTO) uuid.UUID {
	t.Helper()
	recipe := createRecipe(t, owner)
	amounts := newAmounts(t, owner)[:0]
	template := newAmounts(t, owner)[0]
	for _, ingredient := range ingredients {
		template.IngredientID = ingredient.ID
		amounts = append(amounts, template)
	}
	if len(amounts) > 0 {
		saved := send(t, owner, http.MethodPost, env.ingredient, "/api/v2/amount/"+recipe.ID.String(), amounts)
		require.Equal(t, http.StatusCreated, saved.status, string(saved.body))
	}
	return recipe.ID
}

func TestIngredientAllergens(t *testing.T) {
	t.Parallel()
	owner, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	flour := createIngredient(t, owner, "Allergen flour "+uuid.NewString())

	states := getAllergens(t, owner, flour)
	require.Len(t, states, 14)
	for allergen, state := range states {
		assert.Equal(t, m.AllergenUnknown, state, allergen)
	}

	setAllergens(t, admin, flour, m.AllergenStates{"gluten": m.AllergenContains}, false)
	setAllergens(t, admin, flour, m.AllergenStates{"gluten": m.AllergenContains}, false)
	states = getAllergens(t, owner, flour)
	assert.Equal(t, m.AllergenContains, states["gluten"])
	assert.Equal(t, m.AllergenUnknown, states["milk"])

	body := m.IngredientAllergensDTO{Allergens: []m.AllergenStateDTO{{Allergen: "gluten", State: m.AllergenFree}}}
	assert.Equal(t, http.StatusForbidden, send(t, owner, http.MethodPut, env.ingredient, allergensPath(flour), body).status)
	assert.Equal(t, http.StatusNotFound, send(t, admin, http.MethodPut, env.ingredient, ingredientPath+"/"+uuid.NewString()+"/allergens", body).status)

	setAllergens(t, admin, flour, m.AllergenStates{"gluten": m.AllergenUnknown}, false)
	assert.Equal(t, m.AllergenUnknown, getAllergens(t, owner, flour)["gluten"])

	entries := listChanges(t, admin, env.ingredient, ingredientPath+"/changes?subject="+flour.ID.String())
	require.Len(t, entries, 3, "saving without a change is not logged")
	assert.Equal(t, []changelog.Change{{Field: "allergen_gluten", Old: "contains"}}, entries[0].Changes)
	assert.Equal(t, []changelog.Change{{Field: "allergen_gluten", New: "contains"}}, entries[1].Changes)
	assert.Equal(t, admin.id, *entries[1].UserID)

	// A deleted ingredient makes room for a new one, which starts unknown.
	setAllergens(t, admin, flour, nil, true)
	require.Equal(t, http.StatusNoContent, send(t, admin, http.MethodDelete, env.ingredient, ingredientPath+"/"+flour.ID.String(), nil).status)
	assert.Equal(t, m.AllergenUnknown, getAllergens(t, owner, createIngredient(t, owner, flour.Name))["milk"])
}

func TestUnknownAllergensList(t *testing.T) {
	t.Parallel()
	owner, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	marker := uuid.NewString()
	unused, used, done := createIngredient(t, owner, "a unused "+marker), createIngredient(t, owner, "b used "+marker), createIngredient(t, owner, "c done "+marker)
	recipeWith(t, owner, used, done)
	recipeWith(t, owner, used)
	setAllergens(t, admin, done, m.AllergenStates{"milk": m.AllergenContains}, true)
	setAllergens(t, admin, used, m.AllergenStates{"milk": m.AllergenUnknown}, true)

	path := ingredientPath + "?missing=allergens&q=" + url.QueryEscape(marker)
	page := decode[m.PaginatedResponse[m.IngredientDTO]](t, send(t, admin, http.MethodGet, env.ingredient, path, nil), http.StatusOK)

	require.Equal(t, []string{used.Name, unused.Name}, names(page.Data), "most recipes first")
	assert.Equal(t, int64(2), *page.Data[0].MissingInRecipes)
	assert.Equal(t, int64(0), *page.Data[1].MissingInRecipes)
	assert.Equal(t, http.StatusForbidden, send(t, owner, http.MethodGet, env.ingredient, path, nil).status)
}

func TestRecipeAllergens(t *testing.T) {
	t.Parallel()
	owner, stranger, admin := env.issuer.newUser(t), env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	marker := uuid.NewString()
	water, butter, stock := createIngredient(t, owner, "water "+marker), createIngredient(t, owner, "butter "+marker), createIngredient(t, owner, "stock "+marker)
	setAllergens(t, admin, water, nil, true)
	setAllergens(t, admin, butter, m.AllergenStates{"milk": m.AllergenContains}, true)
	setAllergens(t, admin, stock, m.AllergenStates{"milk": m.AllergenUnknown}, true)

	safe, buttery := recipeWith(t, owner, water), recipeWith(t, owner, water, butter, stock)
	unproven, empty := recipeWith(t, owner, water, stock), recipeWith(t, owner)

	ids := strings.Join([]string{safe.String(), buttery.String(), unproven.String(), empty.String()}, ",")
	get := func(caller user) []m.RecipeAllergensDTO {
		return decode[m.PaginatedResponse[m.RecipeAllergensDTO]](t, send(t, caller, http.MethodGet, env.ingredient, "/api/v2/amount/allergens?ids="+ids, nil), http.StatusOK).Data
	}
	found := map[uuid.UUID]m.RecipeAllergensDTO{}
	for _, recipe := range get(owner) {
		found[recipe.RecipeID] = recipe
	}
	require.Len(t, found, 4)
	assert.Empty(t, found[safe].Contains)
	assert.Empty(t, found[safe].Unknown)
	assert.Equal(t, []m.ContainedAllergenDTO{{Allergen: "milk", IngredientIDs: []uuid.UUID{butter.ID}}}, found[buttery].Contains)
	assert.Equal(t, []m.Allergen{"milk"}, found[unproven].Unknown)
	assert.Equal(t, []uuid.UUID{stock.ID}, found[unproven].UnknownIngredientIDs)
	assert.Len(t, found[empty].Unknown, 14)
	assert.Empty(t, get(stranger), "the recipes are private")

	search := func(caller user, query string) []uuid.UUID {
		return decode[m.AllergenSearchResultDTO](t, send(t, caller, http.MethodGet, env.ingredient, "/api/v2/amount/allergens/search?without="+query, nil), http.StatusOK).RecipeIDs
	}
	assert.Equal(t, []uuid.UUID{safe}, search(owner, "milk"))
	assert.Equal(t, []uuid.UUID{empty, unproven, safe}, search(owner, "milk&include_unknown=true"), "newest first")
	assert.Equal(t, []uuid.UUID{unproven, buttery, safe}, search(owner, "gluten,nuts"))
	assert.Equal(t, []uuid.UUID{safe}, search(owner, "gluten,milk"), "free from both")
	assert.Empty(t, search(stranger, "milk&include_unknown=true"))
}

func TestImportAllergens(t *testing.T) {
	t.Parallel()
	owner, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	name := "Crème " + uuid.NewString()
	cream := createIngredient(t, owner, name)
	setAllergens(t, admin, cream, m.AllergenStates{"nuts": m.AllergenContains}, false)

	run := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), filepath.Join(env.dir, "ingredient-service"), append([]string{"-import-allergens"}, args...)...)
		cmd.Dir = filepath.Join(env.dir, "ingredient")
		cmd.Env = []string{}
		cmd.Stdin = strings.NewReader("names,contains,free\n" + strings.ToUpper(strings.Replace(name, "è", "e", 1)) + ",milk,rest\n")
		var report, log bytes.Buffer
		cmd.Stdout, cmd.Stderr = &report, &log
		require.NoError(t, cmd.Run(), log.String())
		return report.String()
	}

	assert.Contains(t, run(), "+ "+name+": contains milk, nuts\n")
	assert.Equal(t, m.AllergenUnknown, getAllergens(t, owner, cream)["milk"], "a dry run stores nothing")

	assert.Contains(t, run("-apply"), "1 of ")
	states := getAllergens(t, owner, cream)
	assert.Equal(t, []m.AllergenState{m.AllergenContains, m.AllergenContains, m.AllergenFree}, []m.AllergenState{states["milk"], states["nuts"], states["gluten"]})
	entry := listChanges(t, admin, env.ingredient, ingredientPath+"/changes?limit=1&subject="+cream.ID.String())[0]
	assert.Nil(t, entry.UserID, "changed by the system")
	assert.Contains(t, run("-apply"), "0 of ", "it can run again")
}
