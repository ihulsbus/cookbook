package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ingredient-service/internal/services/invalid"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"github.com/stretchr/testify/assert"
)

type nopLogger struct{}

func (nopLogger) Debugf(string, ...any) {}
func (nopLogger) Infof(string, ...any)  {}
func (nopLogger) Warnf(string, ...any)  {}
func (nopLogger) Errorf(string, ...any) {}

// stub answers every call with err. It can read no recipe but readable.
type stub struct {
	err      error
	readable uuid.UUID
	without  []m.Allergen
	unknown  bool
}

func (s *stub) Find(uuid.UUID) (m.IngredientAllergensDTO, error) {
	return m.AllergenStates{}.ConvertToDTO(), s.err
}

func (s *stub) Update(_ uuid.UUID, dto m.IngredientAllergensDTO, _ uuid.UUID) (m.IngredientAllergensDTO, error) {
	return dto, s.err
}

func (s *stub) ForRecipes(ids []uuid.UUID) ([]m.RecipeAllergensDTO, error) {
	result := []m.RecipeAllergensDTO{}
	for _, id := range ids {
		result = append(result, m.UnknownRecipeAllergens(id))
	}
	return result, s.err
}

func (s *stub) FindRecipesWithout(_ *oidc.Principal, without []m.Allergen, unknown bool) (m.AllergenSearchResultDTO, error) {
	s.without, s.unknown = without, unknown
	return m.AllergenSearchResultDTO{RecipeIDs: []uuid.UUID{}}, s.err
}

func (s *stub) FilterReadable(context.Context, *oidc.Principal, []uuid.UUID) ([]uuid.UUID, error) {
	return []uuid.UUID{s.readable}, nil
}

func serve(s *stub, loggedIn bool, method, target, body string) *httptest.ResponseRecorder {
	h := NewAllergenHandlers(s, s, nopLogger{})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if loggedIn {
			oidc.SetPrincipal(c, &oidc.Principal{UserID: uuid.NewString()})
		}
	})
	router.GET("/ingredient/:id/allergens", h.Get)
	router.PUT("/ingredient/:id/allergens", h.Update)
	router.GET("/allergens", h.ForRecipes)
	router.GET("/allergens/search", h.Search)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(body)))
	return w
}

func TestStatuses(t *testing.T) {
	t.Parallel()
	ingredient, recipes := "/ingredient/"+uuid.NewString()+"/allergens", "/allergens?ids="+uuid.NewString()
	const search = "/allergens/search?without=milk"
	down := errors.New("connection refused")

	for _, tt := range []struct {
		method, target, body string
		err                  error
		want                 int
	}{
		{http.MethodGet, ingredient, "", nil, http.StatusOK},
		{http.MethodGet, "/ingredient/x/allergens", "", nil, http.StatusBadRequest},
		{http.MethodGet, ingredient, "", errors.New("not found"), http.StatusNotFound},
		{http.MethodGet, ingredient, "", down, http.StatusInternalServerError},
		{http.MethodPut, ingredient, `{"allergens":[]}`, nil, http.StatusOK},
		{http.MethodPut, "/ingredient/x/allergens", "{}", nil, http.StatusBadRequest},
		{http.MethodPut, ingredient, "[]", nil, http.StatusBadRequest},
		{http.MethodPut, ingredient, "{}", invalid.Error("no"), http.StatusBadRequest},
		{http.MethodGet, recipes, "", nil, http.StatusOK},
		{http.MethodGet, recipes, "", down, http.StatusInternalServerError},
		{http.MethodGet, "/allergens", "", nil, http.StatusBadRequest},
		{http.MethodGet, "/allergens?ids=x", "", nil, http.StatusBadRequest},
		{http.MethodGet, search, "", nil, http.StatusOK},
		{http.MethodGet, search, "", down, http.StatusInternalServerError},
		{http.MethodGet, "/allergens/search", "", nil, http.StatusBadRequest},
		{http.MethodGet, "/allergens/search?without=mlik", "", nil, http.StatusBadRequest},
		{http.MethodGet, search + "&include_unknown=yes", "", nil, http.StatusBadRequest},
	} {
		w := serve(&stub{err: tt.err}, true, tt.method, tt.target, tt.body)
		assert.Equal(t, tt.want, w.Code, "%s %s %v", tt.method, tt.target, tt.err)
		assert.NotContains(t, w.Body.String(), down.Error(), "internals stay in the log")
	}
	for _, target := range []string{recipes, search} {
		assert.Equal(t, http.StatusUnauthorized, serve(&stub{}, false, http.MethodGet, target, "").Code)
	}
	assert.Equal(t, http.StatusUnauthorized, serve(&stub{}, false, http.MethodPut, ingredient, "{}").Code)
}

func TestForRecipesLeavesOutUnreadableOnes(t *testing.T) {
	t.Parallel()
	hidden, readable := uuid.NewString(), uuid.New()

	w := serve(&stub{readable: readable}, true, http.MethodGet, "/allergens?ids="+hidden+","+readable.String(), "")

	assert.Contains(t, w.Body.String(), readable.String())
	assert.NotContains(t, w.Body.String(), hidden)
}
