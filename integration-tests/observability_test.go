//go:build integration

package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRequestIDFollowsProjectionMiss asks ingredient-service about a recipe
// nobody knows, which makes it call recipe-service.
func TestRequestIDFollowsProjectionMiss(t *testing.T) {
	t.Parallel()
	requestID, recipeID := uuid.NewString(), uuid.NewString()

	resp := sendWithID(t, env.issuer.newUser(t), http.MethodGet, env.ingredient, "/api/v2/amount/"+recipeID, nil, requestID)

	assert.Equal(t, http.StatusForbidden, resp.status, string(resp.body))
	assert.Equal(t, requestID, resp.header.Get(hh.RequestIDHeader))
	assertLogged(t, env.ingredient, requestID, "projection miss for recipe "+recipeID)
	assertLogged(t, env.recipe, requestID, "/internal/v1/recipe/"+recipeID+"/access")

	metrics := send(t, user{}, http.MethodGet, env.ingredient, hh.MetricsPath, nil)
	require.Equal(t, http.StatusOK, metrics.status)
	assert.Regexp(t, `(?m)^authz_projection_misses_total [1-9]`, string(metrics.body))
}

func TestMetricsAreServed(t *testing.T) {
	t.Parallel()
	for _, s := range env.services() {
		send(t, user{}, http.MethodGet, s, "/no-such-route", nil)
		metrics := send(t, user{}, http.MethodGet, s, hh.MetricsPath, nil)
		require.Equal(t, http.StatusOK, metrics.status, s.name)
		assert.Contains(t, string(metrics.body), `http_requests_total{method="GET",route="unmatched",status="404"}`, s.name)
	}
}

// assertLogged checks that s logged text in a line carrying requestID.
func assertLogged(t *testing.T, s *service, requestID, text string) {
	t.Helper()
	eventually(t, func() (bool, error) {
		for line := range strings.Lines(s.logs()) {
			if strings.Contains(line, "requestID="+requestID) && strings.Contains(line, text) {
				return true, nil
			}
		}
		return false, nil
	}, "%s-service logs %q with request ID %s", s.name, text, requestID)
}
