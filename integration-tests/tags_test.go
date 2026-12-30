//go:build integration

package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tagPath = "/api/v2/metadata/tag"

type tagConflict struct {
	Error string     `json:"error"`
	Tag   m.NamedDTO `json:"tag"`
}

func createTag(t *testing.T, caller user, name string) m.NamedDTO {
	t.Helper()
	return decode[m.NamedDTO](t, send(t, caller, http.MethodPost, env.metadata, tagPath, m.NamedDTO{Name: name}), http.StatusCreated)
}

// listTags returns every tag by its ID.
func listTags(t *testing.T, caller user) map[uuid.UUID]m.NamedDTO {
	t.Helper()
	return listNamed(t, caller, "tag")
}

func tagNames(t *testing.T, caller user, recipeID uuid.UUID) []string {
	t.Helper()
	metadata := decode[m.RecipeMetadataDTO](t, send(t, caller, http.MethodGet, env.metadata, "/api/v2/metadata/recipe/"+recipeID.String(), nil), http.StatusOK)
	found := []string{}
	for _, tag := range metadata.Tags {
		found = append(found, tag.Name)
	}
	return found
}

// The service must merge the duplicates in its own table when it starts. See
// createOldTags.
func TestOldTagsAreMergedOnStartup(t *testing.T) {
	t.Parallel()
	old := oldTags

	tagsOf := func(recipeID uuid.UUID) []uuid.UUID {
		rows, err := env.metadata.db.Query(t.Context(), `
			SELECT tag_id FROM recipe_tags JOIN tags ON tags.id = tag_id AND tags.deleted_at IS NULL
			WHERE recipe_metadata_recipe_id = $1`, recipeID.String())
		require.NoError(t, err)
		defer rows.Close()
		var ids []uuid.UUID
		for rows.Next() {
			var id uuid.UUID
			require.NoError(t, rows.Scan(&id))
			ids = append(ids, id)
		}
		require.NoError(t, rows.Err())
		return ids
	}
	assert.Equal(t, []uuid.UUID{old.oldest}, tagsOf(old.recipeOldest))
	assert.Equal(t, []uuid.UUID{old.oldest}, tagsOf(old.recipeDuplicate))
	assert.Equal(t, []uuid.UUID{old.oldest}, tagsOf(old.recipeBoth))
	assert.Equal(t, []uuid.UUID{old.unrelated}, tagsOf(old.recipeDeleted), "a deleted tag does not come back")

	tags := listTags(t, env.issuer.newUser(t))
	assert.Equal(t, "Vegan", tags[old.oldest].Name)
	assert.NotContains(t, tags, old.duplicate)
	assert.NotContains(t, tags, old.deleted)

	var cuisine uuid.UUID
	require.NoError(t, env.metadata.db.QueryRow(t.Context(), `SELECT cuisine_type_id FROM recipe_metadata WHERE recipe_id = $1`, old.recipeDuplicate.String()).Scan(&cuisine))
	assert.Equal(t, old.cuisine, cuisine)
	cuisines := listNamed(t, env.issuer.newUser(t), "cuisinetype")
	assert.Equal(t, "Italian", cuisines[old.cuisine].Name)
	assert.NotContains(t, cuisines, old.duplicateCuisine)
	for _, cuisine := range cuisines {
		assert.NotEqual(t, "Greek", cuisine.Name, "a default that was deleted before does not come back")
	}

	admin := env.issuer.newUser(t, "cookbook-admin")
	merged := listChanges(t, admin, env.metadata, "/api/v2/metadata/changes?user=system&subject="+old.duplicate.String())
	require.Len(t, merged, 1)
	assert.Equal(t, changelog.ActionMerged, merged[0].Action)
	assert.Equal(t, []changelog.Change{{Field: "merged_into", New: "Vegan"}}, merged[0].Changes)
	assert.Nil(t, merged[0].UserID)
}

func TestTagDuplicatesAreRefused(t *testing.T) {
	t.Parallel()
	caller, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	name := "Glacé " + uuid.NewString()
	tag := createTag(t, caller, name)
	other := createTag(t, caller, "Other "+uuid.NewString())

	for _, variant := range []string{" " + strings.ToLower(name), strings.ToUpper(name), strings.Replace(name, "é", "e", 1), strings.Replace(name, " ", "   ", 1)} {
		conflict := decode[tagConflict](t, send(t, caller, http.MethodPost, env.metadata, tagPath, m.NamedDTO{Name: variant}), http.StatusConflict)
		assert.Equal(t, tag, conflict.Tag, variant)
	}
	conflict := decode[tagConflict](t, send(t, admin, http.MethodPut, env.metadata, tagPath+"/"+other.ID.String(), m.NamedDTO{Name: strings.ToUpper(name)}), http.StatusConflict)
	assert.Equal(t, tag, conflict.Tag)

	renamed := decode[m.NamedDTO](t, send(t, admin, http.MethodPut, env.metadata, tagPath+"/"+tag.ID.String(), m.NamedDTO{Name: strings.ToUpper(name)}), http.StatusOK)
	assert.Equal(t, strings.ToUpper(name), renamed.Name, "changing only case is allowed")

	for _, bad := range []string{"", "   ", strings.Repeat("a", 101)} {
		assert.Equal(t, http.StatusBadRequest, send(t, caller, http.MethodPost, env.metadata, tagPath, m.NamedDTO{Name: bad}).status, "%q", bad)
	}
	assert.Equal(t, http.StatusForbidden, send(t, caller, http.MethodPut, env.metadata, tagPath+"/"+tag.ID.String(), m.NamedDTO{Name: "x"}).status)
	assert.Equal(t, http.StatusForbidden, send(t, caller, http.MethodDelete, env.metadata, tagPath+"/"+tag.ID.String(), nil).status)
}

func TestTagIsRenamedAndDeletedOnRecipes(t *testing.T) {
	t.Parallel()
	owner, admin := env.issuer.newUser(t), env.issuer.newUser(t, "cookbook-admin")
	recipe := createRecipe(t, owner)
	name := "Festive " + uuid.NewString()
	tag := createTag(t, owner, name)
	path := tagPath + "/" + tag.ID.String()

	metadata := newMetadata(t, owner, recipe.ID)
	metadata.Tags = []m.TagDTO{{ID: tag.ID, Name: tag.Name}}
	saved := send(t, owner, http.MethodPost, env.metadata, "/api/v2/metadata/recipe/"+recipe.ID.String(), metadata)
	require.Equal(t, http.StatusCreated, saved.status, string(saved.body))

	count := listTags(t, admin)[tag.ID].RecipeCount
	require.NotNil(t, count)
	assert.Equal(t, int64(1), *count)
	assert.Nil(t, listTags(t, owner)[tag.ID].RecipeCount, "counts reveal other people's private recipes")

	renamed := "Holiday " + uuid.NewString()
	decode[m.NamedDTO](t, send(t, admin, http.MethodPut, env.metadata, path, m.NamedDTO{Name: renamed}), http.StatusOK)
	assert.Equal(t, []string{renamed}, tagNames(t, owner, recipe.ID))

	require.Equal(t, http.StatusNoContent, send(t, admin, http.MethodDelete, env.metadata, path, nil).status)
	assert.Empty(t, tagNames(t, owner, recipe.ID))

	again := createTag(t, owner, strings.ToLower(renamed))
	assert.NotEqual(t, tag.ID, again.ID)
	assert.Empty(t, tagNames(t, owner, recipe.ID), "a new tag is not attached to old recipes")
	assert.Zero(t, *listTags(t, admin)[again.ID].RecipeCount)
}
