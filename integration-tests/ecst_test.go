//go:build integration

package integration

import (
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreatedRecipeIsProjected(t *testing.T) {
	t.Parallel()
	owner := env.issuer.newUser(t)
	recipe := createRecipe(t, owner)
	path := "/api/v2/amount/" + recipe.ID.String()

	amounts := newAmounts(t, owner)
	created := send(t, owner, http.MethodPost, env.ingredient, path, amounts)
	require.Equal(t, http.StatusCreated, created.status, string(created.body))

	stored := decode[[]m.AmountDTO](t, send(t, owner, http.MethodGet, env.ingredient, path, nil), http.StatusOK)
	require.Len(t, stored, 1)
	assert.Equal(t, amounts[0].IngredientID, stored[0].IngredientID)
	assert.True(t, amounts[0].Quantity.Equal(stored[0].Quantity))
}

func TestIngredientInSeveralSections(t *testing.T) {
	t.Parallel()
	owner := env.issuer.newUser(t)
	recipe := createRecipe(t, owner)
	path := "/api/v2/amount/" + recipe.ID.String()

	first := newAmounts(t, owner)[0]
	second := first
	second.Section, second.Position = "For the topping", 1
	noAmount := m.AmountDTO{IngredientID: newAmounts(t, owner)[0].IngredientID, Position: 2}
	saved := send(t, owner, http.MethodPut, env.ingredient, path, []m.AmountDTO{first, second, noAmount})
	require.Equal(t, http.StatusOK, saved.status, string(saved.body))

	stored := decode[[]m.AmountDTO](t, send(t, owner, http.MethodGet, env.ingredient, path, nil), http.StatusOK)
	require.Len(t, stored, 3)
	assert.Empty(t, stored[0].Section)
	assert.Equal(t, second.Section, stored[1].Section)
	assert.Equal(t, first.IngredientID, stored[1].IngredientID)
	assert.False(t, stored[2].UnitID.Valid)
	assert.True(t, stored[2].Quantity.IsZero())
}

// The service must upgrade its own table when it starts, and keep what is in
// it. See createOldAmounts.
func TestOldAmountsAreUpgradedOnStartup(t *testing.T) {
	t.Parallel()
	var section, quantity, note string
	require.NoError(t, env.ingredient.db.QueryRow(t.Context(),
		`SELECT section, quantity::text, note FROM amounts WHERE recipe_id = $1 AND ingredient_id = $2 AND position = 3 AND optional`,
		oldAmount.recipeID.String(), oldAmount.ingredientID.String()).Scan(&section, &quantity, &note))
	assert.Empty(t, section)
	assert.Equal(t, "1.5000", quantity)
	assert.Equal(t, "ripe", note)

	var key string
	require.NoError(t, env.ingredient.db.QueryRow(t.Context(),
		`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = 'amounts'::regclass AND contype = 'p'`).Scan(&key))
	assert.Equal(t, "PRIMARY KEY (recipe_id, ingredient_id, section)", key)
}

func TestReadShareGrantsReadButNotWrite(t *testing.T) {
	t.Parallel()
	owner, reader := env.issuer.newUser(t), env.issuer.newUser(t)
	recipe := createRecipe(t, owner)
	path := "/api/v2/amount/" + recipe.ID.String()
	amounts := newAmounts(t, owner)
	created := send(t, owner, http.MethodPost, env.ingredient, path, amounts)
	require.Equal(t, http.StatusCreated, created.status, string(created.body))

	before := send(t, reader, http.MethodGet, env.ingredient, path, nil)
	require.Equal(t, http.StatusForbidden, before.status, "the recipe is private until it is shared")

	shared := send(t, owner, http.MethodPut, env.recipe, "/api/v2/recipe/"+recipe.ID.String()+"/shares",
		m.RecipeShareDTO{TargetType: m.ShareTargetUser, TargetID: reader.id.String(), Permission: m.SharePermissionRead})
	require.Equal(t, http.StatusOK, shared.status, string(shared.body))
	waitForProjection(t, env.ingredient, recipe.ID, func(p *projection) bool { return p != nil && len(p.Shares) == 1 })

	read := send(t, reader, http.MethodGet, env.recipe, "/api/v2/recipe/"+recipe.ID.String(), nil)
	assert.Equal(t, http.StatusOK, read.status, string(read.body))
	read = send(t, reader, http.MethodGet, env.ingredient, path, nil)
	assert.Equal(t, http.StatusOK, read.status, string(read.body))
	write := send(t, reader, http.MethodPut, env.ingredient, path, amounts)
	assert.Equal(t, http.StatusForbidden, write.status, string(write.body))
}

// TestPublicRecipeIsReadableByEveryLoggedInUser also checks that "public" stops
// at the login: nobody gets anything without a token.
func TestPublicRecipeIsReadableByEveryLoggedInUser(t *testing.T) {
	t.Parallel()
	owner, stranger := env.issuer.newUser(t), env.issuer.newUser(t)
	recipe := createRecipe(t, owner)
	id := recipe.ID.String()

	parts := []struct {
		service *service
		path    string
		body    any
	}{
		{env.ingredient, "/api/v2/amount/" + id, newAmounts(t, owner)},
		{env.instruction, "/api/v2/instruction/" + id, []m.InstructionDTO{{Sequence: 1, Description: "bake"}}},
		{env.metadata, "/api/v2/metadata/recipe/" + id, newMetadata(t, owner, recipe.ID)},
	}
	for _, part := range parts {
		created := send(t, owner, http.MethodPost, part.service, part.path, part.body)
		require.Equal(t, http.StatusCreated, created.status, "%s: %s", part.service.name, created.body)
	}
	listed := func(scope string) bool {
		page := decode[m.PaginatedResponse[m.RecipeDTO]](t,
			send(t, stranger, http.MethodGet, env.recipe, "/api/v2/recipe?scope="+scope+"&ids="+id, nil), http.StatusOK)
		return len(page.Data) == 1
	}
	setVisibility := func(caller user, visibility m.Visibility) int {
		return send(t, caller, http.MethodPut, env.recipe, "/api/v2/recipe/"+id+"/visibility",
			map[string]m.Visibility{"visibility": visibility}).status
	}

	assert.False(t, listed("all"), "a private recipe must not be listed")
	assert.False(t, listed("public"), "a private recipe must not be listed")
	assert.Equal(t, http.StatusNotFound, setVisibility(stranger, m.VisibilityPublic), "only the owner decides")

	require.Equal(t, http.StatusOK, setVisibility(owner, m.VisibilityPublic))
	assert.True(t, listed("all"))
	assert.True(t, listed("public"))
	assert.False(t, listed("shared"), "public is not the same as shared with me")

	recipePath := "/api/v2/recipe/" + id
	assert.Equal(t, http.StatusOK, send(t, stranger, http.MethodGet, env.recipe, recipePath, nil).status)
	assert.Equal(t, http.StatusUnauthorized, send(t, user{}, http.MethodGet, env.recipe, recipePath, nil).status)
	assert.Equal(t, http.StatusUnauthorized, send(t, user{}, http.MethodGet, env.recipe, "/api/v2/recipe?scope=public", nil).status)
	for _, part := range parts {
		waitForProjection(t, part.service, recipe.ID, func(p *projection) bool { return p != nil && p.Visibility == "public" })
		read := send(t, stranger, http.MethodGet, part.service, part.path, nil)
		assert.Equal(t, http.StatusOK, read.status, "%s: %s", part.service.name, read.body)
		write := send(t, stranger, http.MethodPut, part.service, part.path, part.body)
		assert.Equal(t, http.StatusForbidden, write.status, "%s: %s", part.service.name, write.body)
		anonymous := send(t, user{}, http.MethodGet, part.service, part.path, nil)
		assert.Equal(t, http.StatusUnauthorized, anonymous.status, "%s: %s", part.service.name, anonymous.body)
	}

	require.Equal(t, http.StatusOK, setVisibility(owner, m.VisibilityPrivate))
	assert.False(t, listed("public"))
	for _, part := range parts {
		waitForProjection(t, part.service, recipe.ID, func(p *projection) bool { return p != nil && p.Visibility == "private" })
		read := send(t, stranger, http.MethodGet, part.service, part.path, nil)
		assert.Equal(t, http.StatusForbidden, read.status, "%s: %s", part.service.name, read.body)
	}
}

// TestDeletedRecipeIsPurgedEverywhere follows a recipe through both steps of a
// deletion (KIT-40): it first goes to the trash, which blocks access but keeps
// the data so that it can be restored, and is purged once retention has passed.
func TestDeletedRecipeIsPurgedEverywhere(t *testing.T) {
	t.Parallel()
	owner := env.issuer.newUser(t)
	recipe := createRecipe(t, owner)
	id := recipe.ID.String()

	parts := []struct {
		service *service
		path    string
		body    any
		count   string
	}{
		{env.ingredient, "/api/v2/amount/" + id, newAmounts(t, owner), `SELECT count(*) FROM amounts WHERE recipe_id = $1`},
		{env.instruction, "/api/v2/instruction/" + id, []m.InstructionDTO{{Sequence: 1, Description: "bake"}}, `SELECT count(*) FROM instructions WHERE entity_id = $1`},
		{env.metadata, "/api/v2/metadata/recipe/" + id, newMetadata(t, owner, recipe.ID), `SELECT count(*) FROM recipe_metadata WHERE recipe_id = $1`},
	}
	countRows := func(s *service, query string) (int, error) {
		var count int
		err := s.db.QueryRow(t.Context(), query, recipe.ID).Scan(&count)
		return count, err
	}
	for _, part := range parts {
		created := send(t, owner, http.MethodPost, part.service, part.path, part.body)
		require.Equal(t, http.StatusCreated, created.status, "%s: %s", part.service.name, created.body)
	}

	deleted := send(t, owner, http.MethodDelete, env.recipe, "/api/v2/recipe/"+id, nil)
	require.Equal(t, http.StatusNoContent, deleted.status, string(deleted.body))

	for _, part := range parts {
		waitForProjection(t, part.service, recipe.ID, func(p *projection) bool { return p != nil && p.Deleted })
		read := send(t, owner, http.MethodGet, part.service, part.path, nil)
		assert.Equal(t, http.StatusNotFound, read.status, "%s: %s", part.service.name, read.body)
		assert.Contains(t, string(read.body), hh.RecipeNotFoundMessage)
		count, err := countRows(part.service, part.count)
		require.NoError(t, err)
		assert.Equal(t, 1, count, "%s must keep the data while the recipe can be restored", part.service.name)
	}

	// Let the retention window pass.
	tag, err := env.recipe.db.Exec(t.Context(), `UPDATE recipes SET deleted_at = now() - interval '31 days' WHERE id = $1`, recipe.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, tag.RowsAffected())

	for _, part := range parts {
		waitForProjection(t, part.service, recipe.ID, func(p *projection) bool { return p == nil })
		// Same transaction as the projection row, so there is nothing to wait for.
		count, err := countRows(part.service, part.count)
		require.NoError(t, err)
		assert.Zero(t, count, "%s kept data of a purged recipe", part.service.name)
	}
}

func TestStaleAndDuplicateEventsAreIgnored(t *testing.T) {
	t.Parallel()
	channel := openChannel(t)

	id, owner := uuid.New(), uuid.NewString()
	event := func(version int64, visibility string) rmq.RecipePayload {
		return rmq.RecipePayload{ID: id, OwnerID: owner, Visibility: visibility, Version: version}
	}
	// Each stale event claims something else, so applying it would show.
	deletedV2 := event(2, "private")
	deletedV2.Deleted = true

	publishJSON(t, channel, rmq.RecipeUpdatedRoutingKey, event(3, "public"))
	publishJSON(t, channel, rmq.RecipeCreatedRoutingKey, event(1, "private")) // late
	publishJSON(t, channel, rmq.RecipeDeletedRoutingKey, deletedV2)           // late
	publishJSON(t, channel, rmq.RecipeUpdatedRoutingKey, event(3, "public"))  // duplicate
	publishJSON(t, channel, rmq.RecipeUpdatedRoutingKey, event(3, "shared"))  // same version
	waitUntilConsumed(t, channel)

	for _, s := range env.consumers() {
		row, err := getProjection(t.Context(), s, id)
		require.NoError(t, err)
		require.NotNil(t, row, s.name)
		assert.EqualValues(t, 3, row.Version, s.name)
		assert.Equal(t, "public", row.Visibility, s.name)
		assert.False(t, row.Deleted, s.name)
	}

	// A newer one is still applied.
	publishJSON(t, channel, rmq.RecipeUpdatedRoutingKey, event(4, "private"))
	for _, s := range env.consumers() {
		row := waitForProjection(t, s, id, func(p *projection) bool { return p != nil && p.Version == 4 })
		assert.Equal(t, "private", row.Visibility, s.name)
	}
}

// TestSharedRecipePermissions covers what someone gets who may read, and then
// also change, a recipe of another owner.
func TestSharedRecipePermissions(t *testing.T) {
	t.Parallel()
	household := uuid.NewString()
	owner, member := env.issuer.newUser(t), env.issuer.newUser(t, household)
	path := "/api/v2/recipe/" + createRecipe(t, owner).ID.String()
	read := func(caller user) m.RecipeDTO {
		return decode[m.RecipeDTO](t, send(t, caller, http.MethodGet, env.recipe, path, nil), http.StatusOK)
	}
	share := func(permission m.SharePermission) {
		shared := send(t, owner, http.MethodPut, env.recipe, path+"/shares",
			m.RecipeShareDTO{TargetType: m.ShareTargetGroup, TargetID: household, Permission: permission})
		require.Equal(t, http.StatusOK, shared.status, string(shared.body))
	}

	recipe := read(owner)
	assert.Equal(t, &m.RecipePermissions{CanEdit: true, CanDelete: true, CanShare: true}, recipe.Permissions)

	share(m.SharePermissionRead)
	assert.Equal(t, &m.RecipePermissions{}, read(member).Permissions)
	for _, scope := range []string{"all", "shared"} {
		page := decode[m.PaginatedResponse[m.RecipeDTO]](t,
			send(t, member, http.MethodGet, env.recipe, "/api/v2/recipe?scope="+scope+"&ids="+recipe.ID.String(), nil), http.StatusOK)
		assert.Len(t, page.Data, 1, scope)
	}

	share(m.SharePermissionWrite)
	assert.Equal(t, &m.RecipePermissions{CanEdit: true}, read(member).Permissions)
	updated := send(t, member, http.MethodPut, env.recipe, path, m.RecipeDTO{Name: "changed", Visibility: m.VisibilityPublic})
	require.Equal(t, http.StatusOK, updated.status, string(updated.body))
	recipe = read(owner)
	assert.Equal(t, "changed", recipe.Name)
	assert.Equal(t, m.VisibilityPrivate, recipe.Visibility, "only the owner decides who can see it")
}

// Requests for a new recipe can arrive together, before its event does. Each
// then looks up the access itself, and all of them have to succeed.
func TestSimultaneousRequestsBeforeTheEvent(t *testing.T) {
	t.Parallel()
	owner := env.issuer.newUser(t)
	for range 10 {
		recipe := createRecipe(t, owner)
		_, err := env.ingredient.db.Exec(t.Context(), `DELETE FROM recipe_accesses WHERE recipe_id = $1`, recipe.ID)
		require.NoError(t, err)

		statuses := make([]int, 8)
		var group sync.WaitGroup
		for i := range statuses {
			group.Go(func() {
				statuses[i] = send(t, owner, http.MethodGet, env.ingredient, "/api/v2/amount/"+recipe.ID.String(), nil).status
			})
		}
		group.Wait()
		for _, status := range statuses {
			assert.NotEqual(t, http.StatusForbidden, status)
		}
	}
}
