package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"metadata-service/internal/named"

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

var (
	entry = m.NamedDTO{ID: uuid.MustParse("0197a0aa-0000-7000-8000-000000000001"), Name: "Italian"}
	path  = "/cuisine/" + entry.ID.String()
	kept  = uuid.MustParse("0197a0aa-0000-7000-8000-000000000002")

	entryJSON = `{"id":"0197a0aa-0000-7000-8000-000000000001","name":"Italian"}`
)

// serviceStub answers every call with err, and records the caller's input.
type serviceStub struct {
	err        error
	withCounts bool
	id, into   uuid.UUID
	by         uuid.UUID
}

func (s *serviceStub) FindAll(_ m.PaginationRequest, withCounts bool) (m.PaginatedResponse[m.NamedDTO], error) {
	s.withCounts = withCounts
	return m.SinglePage([]m.NamedDTO{entry}), s.err
}

func (s *serviceStub) FindSingle(id uuid.UUID) (m.NamedDTO, error) {
	s.id = id
	return entry, s.err
}

func (s *serviceStub) Create(_ m.NamedDTO, by uuid.UUID) (m.NamedDTO, error) {
	s.by = by
	return entry, s.err
}

func (s *serviceStub) Update(e m.NamedDTO, by uuid.UUID) (m.NamedDTO, error) {
	s.id, s.by = e.ID, by
	return entry, s.err
}

func (s *serviceStub) Delete(id uuid.UUID, by uuid.UUID) error {
	s.id, s.by = id, by
	return s.err
}

func (s *serviceStub) Merge(from, into uuid.UUID, by uuid.UUID) (m.NamedDTO, error) {
	s.id, s.into, s.by = from, into, by
	return entry, s.err
}

func serve(service NamedService, principal *oidc.Principal, method, target, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if principal != nil {
			oidc.SetPrincipal(c, principal)
		}
	})
	h := NewNamedHandlers(service, named.Cuisine, nopLogger{})
	router.GET("/cuisine", h.GetAll)
	router.GET("/cuisine/:id", h.Get)
	router.POST("/cuisine", h.Create)
	router.PUT("/cuisine/:id", h.Update)
	router.DELETE("/cuisine/:id", h.Delete)
	router.POST("/cuisine/:id/merge", h.Merge)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(body)))
	return w
}

func TestResponses(t *testing.T) {
	user := uuid.New()
	caller := &oidc.Principal{UserID: user.String()}
	mergeBody := `{"into":"` + kept.String() + `"}`

	requests := map[string]struct {
		method, target, body string
		status               int
		want                 string
	}{
		"list":   {http.MethodGet, "/cuisine", "", http.StatusOK, `{"data":[` + entryJSON + `],"pagination":{"page":1,"limit":1,"total":1,"total_pages":1,"has_next":false,"has_previous":false}}`},
		"get":    {http.MethodGet, path, "", http.StatusOK, entryJSON},
		"create": {http.MethodPost, "/cuisine", `{"name":"Italian"}`, http.StatusCreated, entryJSON},
		"update": {http.MethodPut, path, `{"id":"` + kept.String() + `","name":"Italian"}`, http.StatusOK, entryJSON},
		"merge":  {http.MethodPost, path + "/merge", mergeBody, http.StatusOK, entryJSON},
		"delete": {http.MethodDelete, path, "", http.StatusNoContent, ""},
	}
	failures := []struct {
		err    error
		status int
		want   string
	}{
		{named.InvalidError("name is empty"), http.StatusBadRequest, `{"error":"name is empty"}`},
		{&named.ConflictError{Kind: named.Cuisine, Existing: entry}, http.StatusConflict, `{"error":"cuisine already exists","cuisine":` + entryJSON + `}`},
		{&named.InUseError{Kind: named.Cuisine, RecipeCount: 2}, http.StatusConflict, `{"error":"cuisine is used by 2 recipe(s)","recipe_count":2}`},
		{named.ErrNotFound, http.StatusNotFound, `{"error":"cuisine not found"}`},
		{errors.New("internal server error"), http.StatusInternalServerError, `{"error":"internal server error"}`},
	}

	for name, r := range requests {
		t.Run(name, func(t *testing.T) {
			service := &serviceStub{}
			w := serve(service, caller, r.method, r.target, r.body)
			assert.Equal(t, r.status, w.Code)
			assert.Equal(t, r.want, w.Body.String())
			if strings.HasPrefix(r.target, path) {
				assert.Equal(t, entry.ID, service.id, "the ID in the URL wins")
			}
			if name == "merge" {
				assert.Equal(t, kept, service.into)
			}

			writes := r.method != http.MethodGet
			if writes {
				assert.Equal(t, user, service.by)
				for _, principal := range []*oidc.Principal{nil, {UserID: "not-a-uuid"}} {
					assert.Equal(t, http.StatusUnauthorized, serve(service, principal, r.method, r.target, r.body).Code)
				}
			}

			for _, failure := range failures {
				w := serve(&serviceStub{err: failure.err}, caller, r.method, r.target, r.body)
				assert.Equal(t, failure.status, w.Code)
				assert.JSONEq(t, failure.want, w.Body.String())
			}
		})
	}
}

func TestBadRequests(t *testing.T) {
	caller := &oidc.Principal{UserID: uuid.NewString()}
	for _, r := range []struct{ method, target, body string }{
		{http.MethodGet, "/cuisine?page=x", ""},
		{http.MethodGet, "/cuisine/x", ""},
		{http.MethodPost, "/cuisine", `{`},
		{http.MethodPost, "/cuisine", `{"name":""}`},
		{http.MethodPost, "/cuisine", `{"name":"` + strings.Repeat("a", 101) + `"}`},
		{http.MethodPut, "/cuisine/x", `{"name":"a"}`},
		{http.MethodPut, path, `{}`},
		{http.MethodDelete, "/cuisine/x", ""},
		{http.MethodPost, "/cuisine/x/merge", `{}`},
		{http.MethodPost, path + "/merge", `{}`},
		{http.MethodPost, path + "/merge", `{"into":"x"}`},
	} {
		assert.Equal(t, http.StatusBadRequest, serve(&serviceStub{}, caller, r.method, r.target, r.body).Code, "%s %s %s", r.method, r.target, r.body)
	}
}

func TestOnlyAdminsGetRecipeCounts(t *testing.T) {
	for role, want := range map[string]bool{"cookbook-admin": true, "other": false} {
		service := &serviceStub{}
		serve(service, &oidc.Principal{UserID: uuid.NewString(), Roles: []string{role}}, http.MethodGet, "/cuisine", "")
		assert.Equal(t, want, service.withCounts, role)
	}
}
