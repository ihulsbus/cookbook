//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const metadataPath = "/api/v2/metadata/"

// listNamed returns every tag, category or cuisinetype by its ID.
func listNamed(t *testing.T, caller user, kind string) map[uuid.UUID]m.NamedDTO {
	t.Helper()
	found := map[uuid.UUID]m.NamedDTO{}
	page := decode[m.PaginatedResponse[m.NamedDTO]](t, send(t, caller, http.MethodGet, env.metadata, metadataPath+kind+"?limit=100", nil), http.StatusOK)
	for _, entry := range page.Data {
		found[entry.ID] = entry
	}
	return found
}

func createNamed(t *testing.T, caller user, kind, name string) m.NamedDTO {
	t.Helper()
	return decode[m.NamedDTO](t, send(t, caller, http.MethodPost, env.metadata, metadataPath+kind, m.NamedDTO{Name: name}), http.StatusCreated)
}

func listChanges(t *testing.T, caller user, s *service, path string) []changelog.Entry {
	t.Helper()
	return decode[[]changelog.Entry](t, send(t, caller, http.MethodGet, s, path, nil), http.StatusOK)
}

// saveMetadata stores metadata for a new recipe of owner, after change.
func saveMetadata(t *testing.T, owner user, change func(*m.RecipeMetadataDTO)) uuid.UUID {
	t.Helper()
	recipe := createRecipe(t, owner)
	metadata := newMetadata(t, owner, recipe.ID)
	change(&metadata)
	saved := send(t, owner, http.MethodPost, env.metadata, metadataPath+"recipe/"+recipe.ID.String(), metadata)
	require.Equal(t, http.StatusCreated, saved.status, string(saved.body))
	return recipe.ID
}

func getMetadata(t *testing.T, caller user, recipeID uuid.UUID) m.RecipeMetadataDTO {
	t.Helper()
	return decode[m.RecipeMetadataDTO](t, send(t, caller, http.MethodGet, env.metadata, metadataPath+"recipe/"+recipeID.String(), nil), http.StatusOK)
}

func TestCategoriesAndCuisinesHaveUniqueNames(t *testing.T) {
	t.Parallel()
	caller, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	for kind, key := range map[string]string{"category": "category", "cuisinetype": "cuisine"} {
		name := "Purée " + uuid.NewString()
		assert.Equal(t, http.StatusForbidden, send(t, caller, http.MethodPost, env.metadata, metadataPath+kind, m.NamedDTO{Name: name}).status, kind)
		entry := createNamed(t, admin, kind, name)

		conflict := decode[map[string]any](t, send(t, admin, http.MethodPost, env.metadata, metadataPath+kind, m.NamedDTO{Name: strings.ToUpper(strings.Replace(name, "é", "e", 1))}), http.StatusConflict)
		assert.Equal(t, map[string]any{"error": key + " already exists", key: map[string]any{"id": entry.ID.String(), "name": name}}, conflict)

		path := metadataPath + kind + "/" + entry.ID.String()
		assert.Equal(t, http.StatusForbidden, send(t, caller, http.MethodPost, env.metadata, path+"/merge", map[string]any{"into": uuid.New()}).status)
		assert.Equal(t, http.StatusNotFound, send(t, admin, http.MethodPost, env.metadata, path+"/merge", map[string]any{"into": uuid.New()}).status)
		assert.Equal(t, http.StatusBadRequest, send(t, admin, http.MethodPost, env.metadata, path+"/merge", map[string]any{"into": entry.ID}).status)
		require.Equal(t, http.StatusNoContent, send(t, admin, http.MethodDelete, env.metadata, path, nil).status)
		assert.Equal(t, http.StatusNotFound, send(t, caller, http.MethodGet, env.metadata, path, nil).status)
		createNamed(t, admin, kind, name)
	}
}

func TestMerge(t *testing.T) {
	t.Parallel()
	owner, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	from, into := createTag(t, owner, "From "+uuid.NewString()), createTag(t, owner, "Into "+uuid.NewString())
	oldCategory, newCategory := createNamed(t, admin, "category", "Old "+uuid.NewString()), createNamed(t, admin, "category", "New "+uuid.NewString())
	tag := func(tag m.NamedDTO) m.TagDTO { return m.TagDTO{ID: tag.ID, Name: tag.Name} }

	one := saveMetadata(t, owner, func(metadata *m.RecipeMetadataDTO) {
		metadata.Tags = []m.TagDTO{tag(from)}
		metadata.Categories = []m.CategoryDTO{{ID: oldCategory.ID, Name: oldCategory.Name}}
	})
	both := saveMetadata(t, owner, func(metadata *m.RecipeMetadataDTO) { metadata.Tags = []m.TagDTO{tag(from), tag(into)} })

	merge := func(kind string, from, into m.NamedDTO) m.NamedDTO {
		return decode[m.NamedDTO](t, send(t, admin, http.MethodPost, env.metadata, metadataPath+kind+"/"+from.ID.String()+"/merge", map[string]any{"into": into.ID}), http.StatusOK)
	}
	assert.Equal(t, into.ID, merge("tag", from, into).ID)
	merge("category", oldCategory, newCategory)

	search := func(caller user, tag m.NamedDTO) []uuid.UUID {
		found := []uuid.UUID{}
		for _, result := range decode[[]m.MetadataSearchResult](t, send(t, caller, http.MethodPost, env.metadata, metadataPath+"search", m.MetadataSearchRequest{TagID: &tag.ID}), http.StatusOK) {
			found = append(found, result.RecipeID)
		}
		return found
	}
	assert.ElementsMatch(t, []uuid.UUID{one, both}, search(owner, into))
	assert.Empty(t, search(owner, from))
	assert.Empty(t, search(env.issuer.newUser(t), into), "the recipes are private")

	assert.Equal(t, []string{into.Name}, tagNames(t, owner, one))
	assert.Equal(t, []string{into.Name}, tagNames(t, owner, both), "both become one")
	categories := getMetadata(t, owner, one).Categories
	require.Len(t, categories, 1)
	assert.Equal(t, newCategory.ID, categories[0].ID)
	tags := listTags(t, admin)
	assert.NotContains(t, tags, from.ID)
	assert.Equal(t, int64(2), *tags[into.ID].RecipeCount)
}

func TestCuisineInUseCanOnlyBeReplaced(t *testing.T) {
	t.Parallel()
	owner, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	used, other := createNamed(t, admin, "cuisinetype", "Used "+uuid.NewString()), createNamed(t, admin, "cuisinetype", "Other "+uuid.NewString())
	recipe := saveMetadata(t, owner, func(metadata *m.RecipeMetadataDTO) {
		metadata.CuisineType = m.CuisineTypeDTO{ID: used.ID, Name: used.Name}
	})
	path := metadataPath + "cuisinetype/" + used.ID.String()

	refused := decode[map[string]any](t, send(t, admin, http.MethodDelete, env.metadata, path, nil), http.StatusConflict)
	assert.EqualValues(t, 1, refused["recipe_count"])
	assert.Equal(t, used.ID, getMetadata(t, owner, recipe).CuisineType.ID)

	decode[m.NamedDTO](t, send(t, admin, http.MethodPost, env.metadata, path+"/merge", map[string]any{"into": other.ID}), http.StatusOK)
	assert.Equal(t, other.ID, getMetadata(t, owner, recipe).CuisineType.ID)
	assert.NotContains(t, listNamed(t, owner, "cuisinetype"), used.ID)
}

// A second metadata-service on the same database is a restart that does not
// disturb the other tests.
func TestDeletedDefaultStaysGoneAfterRestart(t *testing.T) {
	t.Parallel()
	admin := env.issuer.newUser(t, "cookbook-admin")
	defaults := listChanges(t, admin, env.metadata, metadataPath+"changes?kind=category&user=system&limit=1")
	require.Len(t, defaults, 1)
	require.Equal(t, http.StatusNoContent, send(t, admin, http.MethodDelete, env.metadata, metadataPath+"category/"+defaults[0].SubjectID.String(), nil).status)

	dir := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(env.dir, "metadata-service"), filepath.Join(dir, "metadata-service")))
	restarted, err := startService(t.Context(), dir, "metadata", env.stack)
	require.NoError(t, err)
	defer restarted.stop()
	require.NoError(t, restarted.waitReady(t.Context(), time.Minute), restarted.logs())

	for _, category := range listNamed(t, admin, "category") {
		assert.NotEqual(t, defaults[0].SubjectName, category.Name)
	}
}

func TestMissingValues(t *testing.T) {
	t.Parallel()
	owner, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	units := map[m.Dimension]uuid.NullUUID{}
	for _, unit := range decode[m.PaginatedResponse[m.UnitDTO]](t, send(t, admin, http.MethodGet, env.ingredient, "/api/v2/unit?limit=100", nil), http.StatusOK).Data {
		units[unit.Dimension] = uuid.NullUUID{UUID: unit.ID, Valid: true}
	}
	marker := uuid.NewString()
	spooned, counted := createIngredient(t, owner, "b spooned "+marker), createIngredient(t, owner, "a counted "+marker)
	weighed := createIngredient(t, owner, "weighed "+marker)
	createIngredient(t, owner, "unused "+marker)

	use := func(ingredient m.IngredientDTO, dimension m.Dimension) m.AmountDTO {
		return m.AmountDTO{IngredientID: ingredient.ID, UnitID: units[dimension], Quantity: decimal.NewFromInt(1)}
	}
	for _, amounts := range [][]m.AmountDTO{
		{use(spooned, m.DimensionVolume), use(weighed, m.DimensionMass)},
		{use(spooned, m.DimensionVolume), use(counted, m.DimensionCount)},
	} {
		recipe := createRecipe(t, owner)
		saved := send(t, owner, http.MethodPost, env.ingredient, "/api/v2/amount/"+recipe.ID.String(), amounts)
		require.Equal(t, http.StatusCreated, saved.status, string(saved.body))
	}

	path := ingredientPath + "?missing=true&q=" + url.QueryEscape(marker)
	list := func() ([]string, m.PaginatedResponse[m.IngredientDTO]) {
		page := decode[m.PaginatedResponse[m.IngredientDTO]](t, send(t, admin, http.MethodGet, env.ingredient, path, nil), http.StatusOK)
		return names(page.Data), page
	}
	found, page := list()
	require.Equal(t, []string{spooned.Name, counted.Name}, found, "most recipes first")
	assert.Equal(t, int64(2), *page.Data[0].MissingInRecipes)
	assert.Equal(t, int64(2), page.Pagination.Total)

	density := decimal.RequireFromString("0.5")
	decode[m.IngredientDTO](t, send(t, admin, http.MethodPut, env.ingredient, ingredientPath+"/"+spooned.ID.String(), m.IngredientDTO{Name: spooned.Name, DensityGPerMl: &density}), http.StatusOK)
	found, _ = list()
	assert.Equal(t, []string{counted.Name}, found)

	assert.Equal(t, http.StatusForbidden, send(t, owner, http.MethodGet, env.ingredient, path, nil).status)
	assert.Equal(t, http.StatusBadRequest, send(t, admin, http.MethodGet, env.ingredient, ingredientPath+"?missing=1", nil).status)
}

func TestChangeLog(t *testing.T) {
	t.Parallel()
	owner, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	ingredient := createIngredient(t, owner, "Flour "+uuid.NewString())
	path := ingredientPath + "/" + ingredient.ID.String()
	density := decimal.RequireFromString("0.53")
	decode[m.IngredientDTO](t, send(t, admin, http.MethodPut, env.ingredient, path, m.IngredientDTO{Name: ingredient.Name, DensityGPerMl: &density}), http.StatusOK)
	decode[m.IngredientDTO](t, send(t, admin, http.MethodPut, env.ingredient, path, m.IngredientDTO{Name: ingredient.Name, DensityGPerMl: &density}), http.StatusOK)
	require.Equal(t, http.StatusNoContent, send(t, admin, http.MethodDelete, env.ingredient, path, nil).status)

	log := ingredientPath + "/changes?subject=" + ingredient.ID.String()
	entries := listChanges(t, admin, env.ingredient, log)
	require.Len(t, entries, 3, "saving without a change is not logged")
	assert.Equal(t, changelog.ActionDeleted, entries[0].Action)
	assert.Equal(t, changelog.ActionChanged, entries[1].Action)
	assert.Equal(t, []changelog.Change{{Field: "density_g_per_ml", New: "0.53"}}, entries[1].Changes)
	assert.Equal(t, admin.id, *entries[1].UserID)
	assert.Equal(t, changelog.ActionCreated, entries[2].Action)
	assert.Equal(t, owner.id, *entries[2].UserID)

	assert.Equal(t, entries[:1], listChanges(t, admin, env.ingredient, log+"&limit=1"))
	assert.Equal(t, entries[1:], listChanges(t, admin, env.ingredient, log+"&before="+entries[0].ID.String()))
	assert.Len(t, listChanges(t, admin, env.ingredient, log+"&user="+owner.id.String()), 1)
	assert.Empty(t, listChanges(t, admin, env.ingredient, log+"&kind=unit"))
	assert.Empty(t, listChanges(t, admin, env.ingredient, log+"&until=2020-01-01T00:00:00Z"))

	users := decode[[]uuid.UUID](t, send(t, admin, http.MethodGet, env.ingredient, ingredientPath+"/changes/users", nil), http.StatusOK)
	assert.Contains(t, users, owner.id)

	for s, path := range map[*service]string{env.ingredient: ingredientPath + "/changes", env.metadata: metadataPath + "changes"} {
		assert.Equal(t, http.StatusForbidden, send(t, owner, http.MethodGet, s, path, nil).status)
		assert.Equal(t, http.StatusForbidden, send(t, owner, http.MethodGet, s, path+"/users", nil).status)
		assert.Equal(t, http.StatusBadRequest, send(t, admin, http.MethodGet, s, path+"?kind=recipe", nil).status)
	}
}
