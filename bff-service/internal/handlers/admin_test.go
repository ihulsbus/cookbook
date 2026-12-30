package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"bff-service/internal/clients"
	"bff-service/internal/services"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	"github.com/stretchr/testify/assert"
)

// adminStub answers every call with err and records the filter.
type adminStub struct {
	err    error
	filter changelog.Filter
}

func (s *adminStub) Problems(context.Context) []services.Problem {
	count := int64(0)
	return []services.Problem{{Kind: services.ProblemMissingValues, Count: &count}, {Kind: "broken"}}
}

func (s *adminStub) Changes(_ context.Context, filter changelog.Filter) (services.ChangePage, error) {
	s.filter = filter
	return services.ChangePage{Data: []services.ChangeEntry{}, Warnings: []services.Warning{}}, s.err
}

func (s *adminStub) ChangeUsers(context.Context) ([]services.ChangeUser, error) {
	return []services.ChangeUser{{ID: uuid.Nil, Name: "Alice"}}, s.err
}

func serveAdmin(reader AdminReader, target string) *httptest.ResponseRecorder {
	h := NewAdminHandlers(reader, nopLogger{})
	router := gin.New()
	router.GET("/problems", h.Problems)
	router.GET("/changes", h.Changes)
	router.GET("/changes/users", h.ChangeUsers)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func TestAdminResponses(t *testing.T) {
	t.Parallel()
	for target, want := range map[string]string{
		"/problems":      `{"problems":[{"kind":"missing_values","count":0},{"kind":"broken"}]}`,
		"/changes":       `{"data":[],"warnings":[]}`,
		"/changes/users": `[{"id":"00000000-0000-0000-0000-000000000000","name":"Alice"}]`,
	} {
		w := serveAdmin(&adminStub{}, target)
		assert.Equal(t, http.StatusOK, w.Code, target)
		assert.JSONEq(t, want, w.Body.String(), target)
	}
}

func TestAdminChangesFilter(t *testing.T) {
	t.Parallel()
	stub := &adminStub{}

	assert.Equal(t, http.StatusOK, serveAdmin(stub, "/changes?kind=tag&user=system&limit=10").Code)
	assert.Equal(t, changelog.Filter{Kind: changelog.KindTag, SystemOnly: true, Limit: 10}, stub.filter)
	assert.Equal(t, http.StatusBadRequest, serveAdmin(stub, "/changes?kind=recipe").Code)
}

func TestAdminErrors(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"/changes", "/changes/users"} {
		assert.Equal(t, http.StatusBadGateway, serveAdmin(&adminStub{err: errors.New("down")}, target).Code)
		refused := &clients.Error{Service: "metadata-service", StatusCode: http.StatusForbidden, Message: "insufficient permissions"}
		assert.Equal(t, http.StatusForbidden, serveAdmin(&adminStub{err: refused}, target).Code)
	}
}
