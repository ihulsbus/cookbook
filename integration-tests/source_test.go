//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"testing"

	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecipeSource(t *testing.T) {
	t.Parallel()
	owner, reader := env.issuer.newUser(t), env.issuer.newUser(t)
	recipe := createRecipe(t, owner)
	path := "/api/v2/recipe/" + recipe.ID.String()

	// Bodies are written out, since absent and null mean different things.
	put := func(body string) response {
		return send(t, owner, http.MethodPut, env.recipe, path, json.RawMessage(body))
	}
	source := func(caller user) *m.RecipeSourceDTO {
		return decode[m.RecipeDTO](t, send(t, caller, http.MethodGet, env.recipe, path, nil), http.StatusOK).Source.Value
	}
	assert.Nil(t, source(owner))

	require.Equal(t, http.StatusOK, put(`{"source":{"type":"book","title":"Pies","author":"A. Baker","isbn":"0-306-40615-2","page":"112"}}`).status)
	want := &m.RecipeSourceDTO{
		Type: m.SourceBook, Title: "Pies", Author: "A. Baker", ISBN: "9780306406157", Page: "112",
		BookURL: "https://libris.nl/zoek?q=9780306406157",
	}
	assert.Equal(t, want, source(owner))

	shared := send(t, owner, http.MethodPut, env.recipe, path+"/shares",
		m.RecipeShareDTO{TargetType: m.ShareTargetUser, TargetID: reader.id.String(), Permission: m.SharePermissionRead})
	require.Equal(t, http.StatusOK, shared.status, string(shared.body))
	assert.Equal(t, want, source(reader))

	for _, bad := range []string{
		`{"source":{"type":"book","title":"Pies","isbn":"0-306-40615-3"}}`,
		`{"source":{"type":"website","url":"javascript:alert(1)"}}`,
		`{"source":{"type":"own","title":"Pies"}}`,
	} {
		refused := put(bad)
		assert.Equal(t, http.StatusBadRequest, refused.status, string(refused.body))
	}

	require.Equal(t, http.StatusOK, put(`{"description":"pie with pears"}`).status)
	assert.Equal(t, want, source(owner), "absent leaves it alone")

	require.Equal(t, http.StatusOK, put(`{"source":{"type":"website","url":"https://example.com/pie"}}`).status)
	assert.Equal(t, &m.RecipeSourceDTO{Type: m.SourceWebsite, URL: "https://example.com/pie"}, source(owner), "the book's fields are emptied")

	require.Equal(t, http.StatusOK, put(`{"source":null}`).status)
	assert.Nil(t, source(owner))
}

// The service must add the source to its own table when it starts, and leave
// what is in it readable. See createOldRecipe.
func TestOldRecipesHaveNoSource(t *testing.T) {
	t.Parallel()
	got := decode[m.RecipeDTO](t, send(t, env.issuer.newUser(t), http.MethodGet, env.recipe, "/api/v2/recipe/"+oldRecipe.id.String(), nil), http.StatusOK)
	assert.Equal(t, "old pie", got.Name)
	assert.Nil(t, got.Source.Value)
}
