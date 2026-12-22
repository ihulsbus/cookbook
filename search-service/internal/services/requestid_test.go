package services_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"search-service/internal/handlers"
	ir "search-service/internal/repositories/ingredients"
	mr "search-service/internal/repositories/metadata"
	rr "search-service/internal/repositories/recipes"
	"search-service/internal/services"

	"github.com/gin-gonic/gin"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/stretchr/testify/assert"
)

// TestSearch_ForwardsRequestID runs a search through the real handler and
// clients, since the ID is lost if any of them drops the request's context.
func TestSearch_ForwardsRequestID(t *testing.T) {
	t.Parallel()

	received := map[string]string{} // search calls the services one by one
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received[r.URL.Path] = r.Header.Get(hh.RequestIDHeader)
		if r.URL.Path == "/metadata/search/all" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(downstream.Close)

	service := services.NewSearchService(
		rr.NewRecipeRepository(downstream.URL),
		ir.NewIngredientRepository(downstream.URL),
		mr.NewMetadataRepository(downstream.URL),
	)
	router := gin.New()
	router.Use(hh.RequestID())
	router.POST("/search", handlers.NewSearchHandlers(service).Search)
	req := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(`{"query":"pie","page":1,"limit":10}`))
	req.Header.Set(hh.RequestIDHeader, "req-1")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, map[string]string{"/recipe": "req-1", "/ingredient": "req-1", "/metadata/search/all": "req-1"}, received)
}
