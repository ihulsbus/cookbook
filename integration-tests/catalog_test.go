//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ingredientPath = "/api/v2/ingredient"

func createIngredient(t *testing.T, caller user, name string) m.IngredientDTO {
	t.Helper()
	return decode[m.IngredientDTO](t, send(t, caller, http.MethodPost, env.ingredient, ingredientPath+"?force=true", m.IngredientDTO{Name: name}), http.StatusCreated)
}

func names(ingredients []m.IngredientDTO) []string {
	found := make([]string, 0, len(ingredients))
	for _, ingredient := range ingredients {
		found = append(found, ingredient.Name)
	}
	return found
}

// TestIngredientSearch needs the real pg_trgm and unaccent extensions.
func TestIngredientSearch(t *testing.T) {
	caller := env.issuer.newUser(t)
	for _, name := range []string{"Zucchini", "Crème Zucchetti", "Zucchini flower"} {
		createIngredient(t, caller, name)
	}

	search := func(q string) m.PaginatedResponse[m.IngredientDTO] {
		return decode[m.PaginatedResponse[m.IngredientDTO]](t, send(t, caller, http.MethodGet, env.ingredient, ingredientPath+"?limit=2&q="+url.QueryEscape(q), nil), http.StatusOK)
	}
	page := search("ZUCCH")
	assert.Equal(t, []string{"Crème Zucchetti", "Zucchini"}, names(page.Data))
	assert.Equal(t, int64(3), page.Pagination.Total)
	assert.Equal(t, []string{"Crème Zucchetti"}, names(search("creme z").Data))
	assert.Empty(t, search("%").Data, "a wildcard is searched for literally")

	suggest := func(q string) []string {
		return names(decode[[]m.IngredientDTO](t, send(t, caller, http.MethodGet, env.ingredient, ingredientPath+"/suggest?q="+url.QueryEscape(q), nil), http.StatusOK))
	}
	assert.Equal(t, []string{"Zucchini", "Zucchini flower", "Crème Zucchetti"}, suggest("zucch"))
	assert.Contains(t, suggest("zuchini"), "Zucchini", "a typo still finds it")
	assert.Equal(t, "[]", string(send(t, caller, http.MethodGet, env.ingredient, ingredientPath+"/suggest?q=qqqq", nil).body))
}

func TestCatalogAdministration(t *testing.T) {
	admin := env.issuer.newUser(t, "cookbook-admin")
	name := "Honey " + uuid.NewString()
	density, weight := decimal.RequireFromString("1.42"), decimal.NewFromInt(20)
	created := createIngredient(t, admin, name)
	path := ingredientPath + "/" + created.ID.String()

	assert.Equal(t, http.StatusForbidden, send(t, env.issuer.newUser(t), http.MethodPut, env.ingredient, path, created).status)

	decode[m.IngredientDTO](t, send(t, admin, http.MethodPut, env.ingredient, path, m.IngredientDTO{Name: name, DensityGPerMl: &density, GramsPerPiece: &weight}), http.StatusOK)
	decode[m.IngredientDTO](t, send(t, admin, http.MethodPut, env.ingredient, path, m.IngredientDTO{Name: name, GramsPerPiece: &weight}), http.StatusOK)
	stored := decode[m.IngredientDTO](t, send(t, admin, http.MethodGet, env.ingredient, path, nil), http.StatusOK)
	assert.Nil(t, stored.DensityGPerMl, "cleared")
	require.NotNil(t, stored.GramsPerPiece)
	assert.True(t, weight.Equal(*stored.GramsPerPiece))

	other := createIngredient(t, admin, "Syrup "+uuid.NewString())
	otherPath := ingredientPath + "/" + other.ID.String()
	assert.Equal(t, http.StatusConflict, send(t, admin, http.MethodPut, env.ingredient, otherPath, m.IngredientDTO{Name: name}).status)

	// A deleted ingredient does not keep its name occupied.
	assert.Equal(t, http.StatusNoContent, send(t, admin, http.MethodDelete, env.ingredient, path, nil).status)
	assert.Equal(t, http.StatusOK, send(t, admin, http.MethodPut, env.ingredient, otherPath, m.IngredientDTO{Name: name}).status)
	assert.Equal(t, http.StatusNoContent, send(t, admin, http.MethodDelete, env.ingredient, otherPath, nil).status)
	createIngredient(t, admin, name)
}

// TestIngredientCreateFactors checks the limits against the real columns.
func TestIngredientCreateFactors(t *testing.T) {
	caller := env.issuer.newUser(t)
	create := func(value string) response {
		factor := decimal.RequireFromString(value)
		body := m.IngredientDTO{Name: "Cream " + uuid.NewString(), DensityGPerMl: &factor, GramsPerPiece: &factor}
		return send(t, caller, http.MethodPost, env.ingredient, ingredientPath+"?force=true", body)
	}

	for _, value := range []string{"0", "-1", "1000000", "0.00001", "999999.99999"} {
		assert.Equal(t, http.StatusBadRequest, create(value).status, value)
	}
	for _, value := range []string{"0.0001", "1.01", "999999.9999"} {
		stored := decode[m.IngredientDTO](t, create(value), http.StatusCreated)
		require.NotNil(t, stored.DensityGPerMl)
		assert.Equal(t, value, stored.DensityGPerMl.String())
	}
}

func TestUnitAdministration(t *testing.T) {
	admin := env.issuer.newUser(t, "cookbook-admin")
	units := decode[m.PaginatedResponse[m.UnitDTO]](t, send(t, admin, http.MethodGet, env.ingredient, "/api/v2/unit", nil), http.StatusOK).Data
	require.Greater(t, len(units), 1)
	unit := units[0]
	path := "/api/v2/unit/" + unit.ID.String()

	changed := unit
	changed.ToBase = decimal.RequireFromString("237.5")
	stored := decode[m.UnitDTO](t, send(t, admin, http.MethodPut, env.ingredient, path, changed), http.StatusOK)
	assert.True(t, changed.ToBase.Equal(stored.ToBase))
	assert.Equal(t, unit.FullName, stored.FullName)

	changed.ShortName = units[1].ShortName
	assert.Equal(t, http.StatusConflict, send(t, admin, http.MethodPut, env.ingredient, path, changed).status)

	assert.Equal(t, http.StatusOK, send(t, admin, http.MethodPut, env.ingredient, path, unit).status)
}
