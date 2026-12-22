package http

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// MetricsPath is where every service exposes its Prometheus metrics. No
// ingress or Traefik rule routes it, so it is only reachable internally.
const MetricsPath = "/metrics"

// unmatchedRoute is the route label for requests that match no route. Using
// the raw path would let a caller create an unlimited number of series.
const unmatchedRoute = "unmatched"

// ProjectionCounter reports how often a recipe-access lookup did and did not
// find a projection row. shared/authz.Authorizer implements it.
type ProjectionCounter interface {
	HitCount() uint64
	MissCount() uint64
}

// Metrics holds one service's Prometheus metrics.
type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// NewMetrics creates the request metrics plus the standard Go runtime and
// process metrics, in a registry of their own.
func NewMetrics() *Metrics {
	labels := []string{"method", "route", "status"}
	metrics := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Handled HTTP requests.",
		}, labels),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "Time taken to handle an HTTP request.",
			Buckets: prometheus.DefBuckets,
		}, labels[:2]),
	}
	metrics.registry.MustRegister(
		metrics.requests,
		metrics.duration,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return metrics
}

// AddProjectionLookups exposes counter's hits and misses. Call it at most
// once per Metrics: registering the same metric twice panics.
func (m *Metrics) AddProjectionLookups(counter ProjectionCounter) {
	m.registry.MustRegister(
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Name: "authz_projection_hits_total",
			Help: "Recipe access lookups answered by the local projection.",
		}, func() float64 { return float64(counter.HitCount()) }),
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Name: "authz_projection_misses_total",
			Help: "Recipe access lookups for a recipe the local projection did not know yet.",
		}, func() float64 { return float64(counter.MissCount()) }),
	)
}

// Middleware counts and times every request, except probes and scrapes. Must
// run before gin.Recovery, so that a panic is counted as the 500 it becomes.
func (m *Metrics) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		route := c.FullPath()
		if route == MetricsPath || strings.HasPrefix(route, "/health/") {
			return
		}
		if route == "" {
			route = unmatchedRoute
		}

		method := methodLabel(c.Request.Method)
		m.requests.WithLabelValues(method, route, strconv.Itoa(c.Writer.Status())).Inc()
		m.duration.WithLabelValues(method, route).Observe(time.Since(start).Seconds())
	}
}

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() gin.HandlerFunc {
	return gin.WrapH(promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{}))
}

// methodLabel maps methods outside the standard set to "other": a client can
// send any token as the method, and each would become a new series.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "other"
	}
}
