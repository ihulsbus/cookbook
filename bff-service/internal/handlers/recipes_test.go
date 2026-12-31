package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bff-service/internal/clients"
	"bff-service/internal/middleware"
	"bff-service/internal/services"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	hc "github.com/ihulsbus/cookbook/shared/httpclient"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nopLogger struct{}

func (nopLogger) Debugf(string, ...any) {}
func (nopLogger) Infof(string, ...any)  {}
func (nopLogger) Warnf(string, ...any)  {}
func (nopLogger) Errorf(string, ...any) {}

// stub answers every service call with err and records the browse query.
type stub struct {
	err   error
	query services.BrowseQuery
}

func (s *stub) Recipe(_ context.Context, id uuid.UUID) (services.FullRecipe, error) {
	return services.FullRecipe{ID: id}, s.err
}

func (s *stub) Browse(_ context.Context, _ uuid.UUID, query services.BrowseQuery) (services.CardPage, error) {
	s.query = query
	return services.CardPage{}, s.err
}

func (s *stub) Create(context.Context, services.RecipeInput) (services.SaveResult, error) {
	return services.SaveResult{}, s.err
}

func (s *stub) Update(context.Context, uuid.UUID, services.RecipeInput) (services.SaveResult, error) {
	return services.SaveResult{}, s.err
}

// serve routes one request to h, authenticated as userID unless it is empty.
func serve(h *RecipeHandlers, userID, method, target, body string) *httptest.ResponseRecorder {
	router := gin.New()
	router.Use(hh.RequestID(), func(c *gin.Context) {
		if userID != "" {
			oidc.SetPrincipal(c, &oidc.Principal{UserID: userID})
		}
	}, middleware.ForwardCaller())
	router.GET("/recipes", h.Browse)
	router.GET("/recipe/:id", h.Get)
	router.POST("/recipe", h.Create)
	router.PUT("/recipe/:id", h.Update)

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestStatusMapping(t *testing.T) {
	t.Parallel()
	user, id := uuid.NewString(), uuid.NewString()

	requests := []struct {
		method, target, body string
		wantOK               int
	}{
		{http.MethodGet, "/recipes", "", http.StatusOK},
		{http.MethodGet, "/recipe/" + id, "", http.StatusOK},
		{http.MethodPost, "/recipe", "{}", http.StatusCreated},
		{http.MethodPut, "/recipe/" + id, "{}", http.StatusOK},
	}
	failures := []struct {
		err        error
		wantStatus int
		wantBody   string
	}{
		{&clients.Error{Service: "recipe-service", StatusCode: 404, Message: "recipe not found"}, http.StatusNotFound, `{"error":"recipe not found"}`},
		{&clients.Error{Service: "recipe-service", StatusCode: 403, Message: "forbidden"}, http.StatusForbidden, `{"error":"forbidden"}`},
		{&clients.Error{Service: "recipe-service", StatusCode: 500, Err: errors.New("secret")}, http.StatusBadGateway, `{"error":"a required service is unavailable"}`},
		{errors.New("secret"), http.StatusBadGateway, `{"error":"a required service is unavailable"}`},
		{&services.ValidationError{Message: "name is required"}, http.StatusBadRequest, `{"error":"name is required"}`},
		{&services.SaveError{Result: services.SaveResult{Error: "x", FailedStep: services.PartMetadata}}, http.StatusBadGateway, `{"parts":null,"error":"x","failed_step":"metadata"}`},
	}

	for _, r := range requests {
		t.Run(r.method+" "+r.target, func(t *testing.T) {
			t.Parallel()
			ok := &stub{}
			assert.Equal(t, r.wantOK, serve(NewRecipeHandlers(ok, ok, nopLogger{}), user, r.method, r.target, r.body).Code)

			for _, failure := range failures {
				broken := &stub{err: failure.err}
				w := serve(NewRecipeHandlers(broken, broken, nopLogger{}), user, r.method, r.target, r.body)
				assert.Equal(t, failure.wantStatus, w.Code)
				assert.JSONEq(t, failure.wantBody, w.Body.String())
			}
		})
	}
}

func TestBadRequests(t *testing.T) {
	t.Parallel()
	user, id := uuid.NewString(), uuid.NewString()

	tests := []struct {
		name, user, method, target, body string
		wantStatus                       int
	}{
		{"invalid recipe ID", user, http.MethodGet, "/recipe/nope", "", http.StatusBadRequest},
		{"invalid recipe ID on update", user, http.MethodPut, "/recipe/nope", "{}", http.StatusBadRequest},
		{"malformed body", user, http.MethodPost, "/recipe", "{", http.StatusBadRequest},
		{"malformed body on update", user, http.MethodPut, "/recipe/" + id, "{", http.StatusBadRequest},
		{"incomplete metadata", user, http.MethodPost, "/recipe", `{"metadata":{}}`, http.StatusBadRequest},
		{"oversized body", user, http.MethodPost, "/recipe", `{"name":"` + strings.Repeat("a", maxBodyBytes) + `"}`, http.StatusRequestEntityTooLarge},
		{"invalid page", user, http.MethodGet, "/recipes?page=x", "", http.StatusBadRequest},
		{"trash has no cards", user, http.MethodGet, "/recipes?scope=trash", "", http.StatusBadRequest},
		{"long search", user, http.MethodGet, "/recipes?q=" + strings.Repeat("a", maxSearchLength+1), "", http.StatusBadRequest},
		{"invalid category", user, http.MethodGet, "/recipes?category=x", "", http.StatusBadRequest},
		{"invalid tag", user, http.MethodGet, "/recipes?tag=x", "", http.StatusBadRequest},
		{"no principal", "", http.MethodGet, "/recipes", "", http.StatusUnauthorized},
		{"principal is not a UUID", "bob", http.MethodGet, "/recipes", "", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := &stub{}
			w := serve(NewRecipeHandlers(s, s, nopLogger{}), tt.user, tt.method, tt.target, tt.body)
			assert.Equal(t, tt.wantStatus, w.Code)
			assert.Contains(t, w.Body.String(), `"error"`)
		})
	}
}

func TestBrowse_ParsesQuery(t *testing.T) {
	t.Parallel()
	category, tag := uuid.New(), uuid.New()
	s := &stub{}

	w := serve(NewRecipeHandlers(s, s, nopLogger{}), uuid.NewString(), http.MethodGet,
		"/recipes?page=2&limit=500&scope=shared&q=%20pie%20&category="+category.String()+"&tag="+tag.String()+"&without=milk,%20nuts,milk&include_unknown=true", "")

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, services.BrowseQuery{
		Pagination: m.PaginationRequest{Page: 2, Limit: 100}, Scope: m.ScopeShared, Search: "pie", Category: category, Tag: tag,
		Allergens: hh.AllergenFilter{Without: []m.Allergen{"milk", "nuts"}, IncludeUnknown: true},
	}, s.query)
}

func TestBrowse_AcceptsEveryScopeWithCards(t *testing.T) {
	t.Parallel()

	for _, scope := range []m.RecipeListScope{"", m.ScopeAll, m.ScopeMine, m.ScopeShared, m.ScopePublic} {
		t.Run(string(scope), func(t *testing.T) {
			t.Parallel()
			s := &stub{}

			w := serve(NewRecipeHandlers(s, s, nopLogger{}), uuid.NewString(), http.MethodGet, "/recipes?scope="+string(scope), "")

			assert.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, scope, s.query.Scope)
		})
	}
}

// TestCreate_EndToEnd runs handlers, services, clients and the real shared
// HTTP client against a fake backend whose metadata service is down, and
// checks what actually goes over the wire.
func TestCreate_EndToEnd(t *testing.T) {
	t.Parallel()
	recipeID := uuid.New()

	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("X-Request-ID") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch {
		case strings.HasPrefix(r.URL.Path, "/metadata"):
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(m.RecipeDTO{ID: recipeID})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(server.Close)

	doer := hc.NewInternalHTTPClient(time.Second, nopLogger{}, &hc.RetryConfig{
		MaxRetries: 1, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond, BackoffFactor: 1,
	}, nil)
	saver := &services.SaveService{
		Recipes:      clients.NewRecipeClient(server.URL, doer),
		Ingredients:  clients.NewIngredientClient(server.URL, doer),
		Instructions: clients.NewInstructionClient(server.URL, doer),
		Metadata:     clients.NewMetadataClient(server.URL, doer),
		Logger:       nopLogger{},
	}

	body := `{"name":"bread","description":"simple","serving_count":2,
		"ingredients":[{"ingredient_id":"` + uuid.NewString() + `","unit_id":"` + uuid.NewString() + `","quantity":"500.25"}],
		"metadata":{"cuisine_type":{"id":"` + uuid.NewString() + `","name":"Dutch"},"difficulty_level":{"id":"` + uuid.NewString() + `","level":1}}}`
	w := serve(NewRecipeHandlers(nil, saver, nopLogger{}), uuid.NewString(), http.MethodPost, "/recipe", body)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var result services.SaveResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	assert.Equal(t, services.PartMetadata, result.FailedStep)
	require.NotNil(t, result.RolledBack)
	assert.True(t, *result.RolledBack)

	id := recipeID.String()
	assert.Equal(t, []string{
		"POST /recipe",
		"PUT /amount/" + id,
		"PUT /metadata/recipe/" + id, "PUT /metadata/recipe/" + id, // retried once
		"DELETE /recipe/" + id,
	}, calls)
}
