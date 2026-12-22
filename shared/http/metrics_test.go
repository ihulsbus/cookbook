package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fixedLookups struct{ hits, misses uint64 }

func (l fixedLookups) HitCount() uint64  { return l.hits }
func (l fixedLookups) MissCount() uint64 { return l.misses }

func newMetricsRouter() (*gin.Engine, *Metrics) {
	logger, _ := logtest.NewNullLogger()
	metrics := NewMetrics()
	router := NewRouter(logger, metrics)
	router.GET("/health/live", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/recipe/:id", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/panic", func(*gin.Context) { panic("boom") })
	return router, metrics
}

func scrape(t *testing.T, router http.Handler) string {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, MetricsPath, nil))
	require.Equal(t, http.StatusOK, w.Code)
	return w.Body.String()
}

func TestMetricsMiddleware(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method string
		paths  []string
		want   string
	}{
		{
			name:   "labels by route, not by path",
			method: http.MethodGet,
			paths:  []string{"/recipe/1", "/recipe/2"},
			want:   `http_requests_total{method="GET",route="/recipe/:id",status="200"} 2`,
		},
		{
			name:   "unknown paths share one series",
			method: http.MethodGet,
			paths:  []string{"/a", "/b", "/c"},
			want:   `http_requests_total{method="GET",route="unmatched",status="404"} 3`,
		},
		{
			name:   "unknown methods share one series",
			method: "BREW",
			paths:  []string{"/a"},
			want:   `http_requests_total{method="other",route="unmatched",status="404"} 1`,
		},
		{
			name:   "a panic counts as a 500",
			method: http.MethodGet,
			paths:  []string{"/panic"},
			want:   `http_requests_total{method="GET",route="/panic",status="500"} 1`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			router, _ := newMetricsRouter()

			for _, path := range tt.paths {
				router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tt.method, path, nil))
			}

			assert.Contains(t, scrape(t, router), tt.want)
		})
	}
}

func TestMetricsMiddleware_ObservesLatency(t *testing.T) {
	t.Parallel()
	router, _ := newMetricsRouter()

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/recipe/1", nil))

	assert.Contains(t, scrape(t, router), `http_request_duration_seconds_count{method="GET",route="/recipe/:id"} 1`)
}

func TestMetricsMiddleware_SkipsProbesAndScrapes(t *testing.T) {
	t.Parallel()
	router, _ := newMetricsRouter()

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health/live", nil))
	scrape(t, router)

	assert.NotContains(t, scrape(t, router), "http_requests_total{")
}

func TestAddProjectionLookups(t *testing.T) {
	t.Parallel()
	router, metrics := newMetricsRouter()

	metrics.AddProjectionLookups(fixedLookups{hits: 7, misses: 3})

	body := scrape(t, router)
	assert.Contains(t, body, "authz_projection_hits_total 7")
	assert.Contains(t, body, "authz_projection_misses_total 3")
}

func TestNewRouter_LogsPanicWithRequestID(t *testing.T) {
	t.Parallel()
	logger, hook := logtest.NewNullLogger()
	router := NewRouter(logger, NewMetrics())
	router.GET("/panic", func(*gin.Context) { panic("boom") })

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/panic", nil))

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	require.Len(t, hook.AllEntries(), 1)
	assert.Equal(t, http.StatusInternalServerError, hook.LastEntry().Data["statusCode"])
	assert.NotEmpty(t, hook.LastEntry().Data["requestID"])
	assert.Equal(t, w.Header().Get(RequestIDHeader), hook.LastEntry().Data["requestID"])
}
