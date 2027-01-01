package clients

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	hh "github.com/ihulsbus/cookbook/shared/http"
	hc "github.com/ihulsbus/cookbook/shared/httpclient"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nopLogger struct{}

func (nopLogger) Debugf(string, ...any) {}
func (nopLogger) Warnf(string, ...any)  {}

// recorded is one request as a downstream service saw it.
type recorded struct {
	method, path string
	query        map[string][]string
	header       http.Header
	body         string
}

// downstream starts a server that answers every request with status and body,
// and records what it received.
func downstream(t *testing.T, status int, body string) (string, HTTPDoer, *[]recorded) {
	t.Helper()

	var requests []recorded
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		requests = append(requests, recorded{r.Method, r.URL.Path, r.URL.Query(), r.Header.Clone(), string(payload)})
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)

	retry := &hc.RetryConfig{MaxRetries: 1, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond, BackoffFactor: 1}
	return server.URL + "/api/v2", hc.NewInternalHTTPClient(time.Second, nopLogger{}, retry, nil), &requests
}

func callerContext() context.Context {
	return WithCaller(context.Background(), Caller{Authorization: "Bearer token", RequestID: "req-1", TraceParent: "trace-1"})
}

func TestCall_ForwardsCaller(t *testing.T) {
	t.Parallel()
	url, doer, requests := downstream(t, http.StatusOK, `{"name":"pie"}`)

	recipe, err := NewRecipeClient(url+"/", doer).Get(callerContext(), uuid.New())

	require.NoError(t, err)
	assert.Equal(t, "pie", recipe.Name)
	require.Len(t, *requests, 1)
	header := (*requests)[0].header
	assert.Equal(t, "Bearer token", header.Get("Authorization"))
	assert.Equal(t, "req-1", header.Get("X-Request-ID"))
	assert.Equal(t, "trace-1", header.Get("traceparent"))
}

// Without a caller token the call must not leave the BFF at all.
func TestCall_RefusesToGoOutWithoutToken(t *testing.T) {
	t.Parallel()
	url, doer, requests := downstream(t, http.StatusOK, `{}`)
	client := NewRecipeClient(url, doer)

	for _, ctx := range []context.Context{context.Background(), WithCaller(context.Background(), Caller{RequestID: "x"})} {
		_, err := client.Get(ctx, uuid.New())
		assert.ErrorIs(t, err, errNoCaller)
		assert.EqualError(t, err, "recipe-service: no caller token to forward")
	}
	assert.Empty(t, *requests)
}

func TestCall_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		status          int
		body            string
		wantStatus      int
		wantClientError bool
		wantText        string
	}{
		{"refusal keeps status and text", http.StatusNotFound, `{"error":"recipe not found"}`, http.StatusNotFound, true, "recipe-service: status 404: recipe not found"},
		{"refusal without a body", http.StatusForbidden, ``, http.StatusForbidden, true, "recipe-service: status 403: forbidden"},
		{"server error hides its text", http.StatusInternalServerError, `{"error":"pq: secret"}`, http.StatusInternalServerError, false, "recipe-service: status 500"},
		{"unexpected redirect status", http.StatusNotModified, ``, http.StatusNotModified, false, "recipe-service: status 304"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			url, doer, _ := downstream(t, tt.status, tt.body)

			_, err := NewRecipeClient(url, doer).Get(callerContext(), uuid.New())

			var e *Error
			require.ErrorAs(t, err, &e)
			assert.Equal(t, tt.wantStatus, e.StatusCode)
			assert.Equal(t, tt.wantClientError, e.IsClientError())
			assert.EqualError(t, err, tt.wantText)
			assert.NotContains(t, err.Error(), "secret")
		})
	}
}

func TestCall_InvalidJSONAndUnreachable(t *testing.T) {
	t.Parallel()

	url, doer, _ := downstream(t, http.StatusOK, `not json`)
	_, err := NewRecipeClient(url, doer).Get(callerContext(), uuid.New())
	assert.ErrorContains(t, err, "decode response")

	_, err = NewRecipeClient("http://127.0.0.1:1", doer).Get(callerContext(), uuid.New())
	var e *Error
	require.ErrorAs(t, err, &e)
	assert.Zero(t, e.StatusCode)
	assert.Error(t, errors.Unwrap(err))

	_, err = NewRecipeClient("http://bad host", doer).Get(callerContext(), uuid.New())
	assert.ErrorContains(t, err, "build request")
}

func TestRecipeClient_List(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	url, doer, requests := downstream(t, http.StatusOK, `{"data":[{"name":"pie"}],"pagination":{"total":1}}`)
	client := NewRecipeClient(url, doer)

	page, err := client.List(callerContext(), RecipeQuery{
		PaginationRequest: m.PaginationRequest{Page: 2, Limit: 10},
		Scope:             m.ScopeMine, Sort: "created_at:desc", Search: "a&b", IDs: []uuid.UUID{id},
	})
	require.NoError(t, err)
	assert.Len(t, page.Data, 1)
	assert.Equal(t, int64(1), page.Pagination.Total)

	_, err = client.List(callerContext(), RecipeQuery{PaginationRequest: m.PaginationRequest{Page: 1, Limit: 5}})
	require.NoError(t, err)

	assert.Equal(t, map[string][]string{
		"page": {"2"}, "limit": {"10"}, "scope": {"mine"}, "sort": {"created_at:desc"}, "q": {"a&b"}, "ids": {id.String()},
	}, (*requests)[0].query)
	assert.Equal(t, map[string][]string{"page": {"1"}, "limit": {"5"}}, (*requests)[1].query)
}

func TestWrites(t *testing.T) {
	t.Parallel()
	id := uuid.New()

	tests := []struct {
		name       string
		run        func(url string, doer HTTPDoer) error
		wantMethod string
		wantPath   string
		wantBody   string
	}{
		{"create recipe", func(u string, d HTTPDoer) error {
			_, err := NewRecipeClient(u, d).Create(callerContext(), m.RecipeDTO{Name: "pie"})
			return err
		}, http.MethodPost, "/recipe", `"name":"pie"`},
		{"update recipe", func(u string, d HTTPDoer) error {
			return NewRecipeClient(u, d).Update(callerContext(), id, m.RecipeDTO{Name: "pie"})
		}, http.MethodPut, "/recipe/" + id.String(), `"name":"pie"`},
		{"delete recipe", func(u string, d HTTPDoer) error {
			return NewRecipeClient(u, d).Delete(callerContext(), id)
		}, http.MethodDelete, "/recipe/" + id.String(), ""},
		{"replace amounts", func(u string, d HTTPDoer) error {
			return NewIngredientClient(u, d).ReplaceAmounts(callerContext(), id, []m.AmountDTO{})
		}, http.MethodPut, "/amount/" + id.String(), "[]"},
		{"replace instructions", func(u string, d HTTPDoer) error {
			return NewInstructionClient(u, d).ReplaceInstructions(callerContext(), id, []m.InstructionDTO{})
		}, http.MethodPut, "/instruction/" + id.String(), "[]"},
		{"replace metadata", func(u string, d HTTPDoer) error {
			return NewMetadataClient(u, d).ReplaceMetadata(callerContext(), id, m.RecipeMetadataDTO{PreparationTime: 5})
		}, http.MethodPut, "/metadata/recipe/" + id.String(), `"preparation_time":5`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			url, doer, requests := downstream(t, http.StatusOK, `{}`)

			require.NoError(t, tt.run(url, doer))

			require.Len(t, *requests, 1)
			got := (*requests)[0]
			assert.Equal(t, tt.wantMethod, got.method)
			assert.Equal(t, "/api/v2"+tt.wantPath, got.path)
			assert.Contains(t, got.body, tt.wantBody)
		})
	}
}

// The services answer 404 when a readable recipe has no rows of that kind.
func TestNoRowsIsNotAnError(t *testing.T) {
	t.Parallel()
	url, doer, _ := downstream(t, http.StatusNotFound, `{"error":"none"}`)

	amounts, err := NewIngredientClient(url, doer).Amounts(callerContext(), uuid.New())
	assert.NoError(t, err)
	assert.Empty(t, amounts)

	steps, err := NewInstructionClient(url, doer).Instructions(callerContext(), uuid.New())
	assert.NoError(t, err)
	assert.Empty(t, steps)

	_, err = NewUserClient(url, doer).DisplayName(callerContext(), uuid.New())
	assert.True(t, IsNotFound(err))
}

// A trashed recipe, or one whose restore the service has not heard of yet, must
// not look like a recipe without ingredients or steps.
func TestRecipeNotFoundIsAnError(t *testing.T) {
	t.Parallel()
	url, doer, _ := downstream(t, http.StatusNotFound, `{"error":"`+hh.RecipeNotFoundMessage+`"}`)

	_, err := NewIngredientClient(url, doer).Amounts(callerContext(), uuid.New())
	assert.True(t, IsNotFound(err))

	_, err = NewInstructionClient(url, doer).Instructions(callerContext(), uuid.New())
	assert.True(t, IsNotFound(err))
}

func TestBatch(t *testing.T) {
	t.Parallel()
	url, doer, requests := downstream(t, http.StatusOK, `{"data":[{}]}`)

	ids := make([]uuid.UUID, hh.MaxBatchIDs+1)
	for i := range ids {
		ids[i] = uuid.New()
	}

	units, err := NewIngredientClient(url, doer).Units(callerContext(), ids)
	require.NoError(t, err)
	assert.Len(t, units, 2, "one row from each of the two calls")
	require.Len(t, *requests, 2)
	assert.Len(t, strings.Split((*requests)[0].query["ids"][0], ","), hh.MaxBatchIDs)
	assert.Equal(t, ids[hh.MaxBatchIDs].String(), (*requests)[1].query["ids"][0])

	ingredients, err := NewIngredientClient(url, doer).Ingredients(callerContext(), nil)
	require.NoError(t, err)
	assert.Empty(t, ingredients)
	assert.Len(t, *requests, 2, "no IDs must mean no call")

	_, err = NewImageClient(url, doer).RecipeImages(callerContext(), ids[:1])
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"entityIDs": {ids[0].String()}, "entityType": {"recipe"}}, (*requests)[2].query)

	_, err = NewMetadataClient(url, doer).Metadata(callerContext(), ids[:1])
	require.NoError(t, err)
	assert.Equal(t, "/api/v2/metadata/recipe", (*requests)[3].path)

	badURL, badDoer, _ := downstream(t, http.StatusBadRequest, `{}`)
	_, err = NewImageClient(badURL, badDoer).RecipeImages(callerContext(), ids[:1])
	assert.Error(t, err)
}

func TestSearchRecipeIDs(t *testing.T) {
	t.Parallel()
	recipe, tag := uuid.New(), uuid.New()
	url, doer, requests := downstream(t, http.StatusOK, `[{"recipe_id":"`+recipe.String()+`"}]`)

	ids, err := NewMetadataClient(url, doer).SearchRecipeIDs(callerContext(), uuid.Nil, tag)

	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{recipe}, ids)
	var sent m.MetadataSearchRequestDTO
	require.NoError(t, json.Unmarshal([]byte((*requests)[0].body), &sent))
	assert.Equal(t, m.MetadataSearchRequestDTO{TagID: tag}, sent)

	badURL, badDoer, _ := downstream(t, http.StatusInternalServerError, ``)
	_, err = NewMetadataClient(badURL, badDoer).SearchRecipeIDs(callerContext(), uuid.Nil, tag)
	assert.Error(t, err)
}

func TestAdminReads(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	filter := changelog.Filter{Kind: changelog.KindTag, SubjectID: id, Limit: 5}
	entry := `[{"id":"` + id.String() + `","kind":"tag","action":"renamed","changes":[{"field":"name","old":"a","new":"b"}]}]`

	for _, tt := range []struct {
		name, body, path string
		query            map[string][]string
		call             func(url string, doer HTTPDoer) (any, error)
		want             any
	}{
		{"gaps", `{"data":[],"pagination":{"total":12}}`, "/api/v2/ingredient", map[string][]string{"missing": {"true"}, "limit": {"1"}},
			func(url string, doer HTTPDoer) (any, error) {
				return NewIngredientClient(url, doer).CountGaps(callerContext())
			}, int64(12)},
		{"unknown allergens", `{"data":[],"pagination":{"total":5}}`, "/api/v2/ingredient", map[string][]string{"missing": {"allergens"}, "limit": {"1"}},
			func(url string, doer HTTPDoer) (any, error) {
				return NewIngredientClient(url, doer).CountUnknownAllergens(callerContext())
			}, int64(5)},
		{"recipe allergens", `{"data":[{"recipe_id":"` + id.String() + `","unknown":["milk"]}]}`, "/api/v2/amount/allergens", map[string][]string{"ids": {id.String()}},
			func(url string, doer HTTPDoer) (any, error) {
				return NewIngredientClient(url, doer).RecipeAllergens(callerContext(), []uuid.UUID{id})
			}, []m.RecipeAllergensDTO{{RecipeID: id, Unknown: []m.Allergen{"milk"}}}},
		{"allergen search", `{"recipe_ids":["` + id.String() + `"]}`, "/api/v2/amount/allergens/search", map[string][]string{"without": {"milk,nuts"}, "include_unknown": {"true"}},
			func(url string, doer HTTPDoer) (any, error) {
				return NewIngredientClient(url, doer).SearchWithoutAllergens(callerContext(), hh.AllergenFilter{Without: []m.Allergen{"milk", "nuts"}, IncludeUnknown: true})
			}, []uuid.UUID{id}},
		{"ingredient changes", entry, "/api/v2/ingredient/changes", filter.Query(),
			func(url string, doer HTTPDoer) (any, error) {
				return NewIngredientClient(url, doer).Changes(callerContext(), filter)
			}, []changelog.Entry{{ID: id, Kind: "tag", Action: "renamed", Changes: []changelog.Change{{Field: "name", Old: "a", New: "b"}}}}},
		{"metadata changes", `[]`, "/api/v2/metadata/changes", filter.Query(),
			func(url string, doer HTTPDoer) (any, error) {
				return NewMetadataClient(url, doer).Changes(callerContext(), filter)
			}, []changelog.Entry{}},
		{"ingredient users", `["` + id.String() + `"]`, "/api/v2/ingredient/changes/users", map[string][]string{},
			func(url string, doer HTTPDoer) (any, error) {
				return NewIngredientClient(url, doer).ChangeUsers(callerContext())
			}, []uuid.UUID{id}},
		{"metadata users", `[]`, "/api/v2/metadata/changes/users", map[string][]string{},
			func(url string, doer HTTPDoer) (any, error) {
				return NewMetadataClient(url, doer).ChangeUsers(callerContext())
			}, []uuid.UUID{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			url, doer, requests := downstream(t, http.StatusOK, tt.body)

			got, err := tt.call(url, doer)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			require.Len(t, *requests, 1)
			assert.Equal(t, tt.path, (*requests)[0].path)
			assert.Equal(t, tt.query, (*requests)[0].query)
		})
	}
}

func TestNotificationClient(t *testing.T) {
	t.Parallel()
	url, doer, requests := downstream(t, http.StatusOK, `{"data":[{"type":"recipe_shared","data":{"recipe_id":"x"}}],"unread_count":3}`)

	page, err := NewNotificationClient(url, doer).Notifications(callerContext(), m.PaginationRequest{Page: 2, Limit: 10})

	require.NoError(t, err)
	assert.Equal(t, "recipe_shared", page.Data[0].Type)
	assert.JSONEq(t, `{"recipe_id":"x"}`, string(page.Data[0].Data))
	assert.EqualValues(t, 3, page.UnreadCount)
	assert.Equal(t, "/api/v2/notification", (*requests)[0].path)
	assert.Equal(t, map[string][]string{"page": {"2"}, "limit": {"10"}}, (*requests)[0].query)
}
