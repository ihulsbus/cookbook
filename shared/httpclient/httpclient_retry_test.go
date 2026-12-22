package httpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/sony/gobreaker"
)

func fastRetries() *RetryConfig {
	return &RetryConfig{MaxRetries: 2, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond, BackoffFactor: 1}
}

// countingServer answers every request with status and counts them.
func countingServer(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

func TestDo_RetriesOnlyIdempotentMethods(t *testing.T) {
	t.Parallel()

	tests := map[string]int32{
		http.MethodGet:    3,
		http.MethodPut:    3,
		http.MethodDelete: 3,
		http.MethodPost:   1,
		http.MethodPatch:  1,
	}

	for method, want := range tests {
		t.Run(method, func(t *testing.T) {
			t.Parallel()

			server, hits := countingServer(t, http.StatusServiceUnavailable)
			client := NewInternalHTTPClient(time.Second, &MockLogger{}, fastRetries(), nil)

			req, _ := http.NewRequest(method, server.URL, strings.NewReader("{}"))
			_, err := client.Do(req)

			var statusErr *StatusError
			if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("expected a StatusError carrying 503, got: %v", err)
			}
			if hits.Load() != want {
				t.Errorf("expected %d attempts, got %d", want, hits.Load())
			}
		})
	}
}

// A cancelled caller must stop the retries, and must not count against the
// server in the circuit breaker.
func TestDo_StopsWhenContextIsCancelled(t *testing.T) {
	t.Parallel()

	server, hits := countingServer(t, http.StatusServiceUnavailable)
	client := NewInternalHTTPClient(time.Second, &MockLogger{},
		&RetryConfig{MaxRetries: 5, InitialBackoff: time.Minute, MaxBackoff: time.Minute, BackoffFactor: 1},
		&CircuitBreakerConfig{ReadyToTrip: func(counts gobreaker.Counts) bool { return counts.TotalFailures > 0 }})

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	_, err := client.Do(req)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got: %v", err)
	}
	if hits.Load() != 1 {
		t.Errorf("expected 1 attempt, got %d", hits.Load())
	}
	if client.GetCircuitBreakerState() != gobreaker.StateClosed {
		t.Error("a cancelled caller must not open the circuit")
	}
}

func TestDo_ForwardsRequestID(t *testing.T) {
	t.Parallel()

	received := make(chan string, 1)
	downstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		received <- r.Header.Get(hh.RequestIDHeader)
	}))
	t.Cleanup(downstream.Close)
	client := NewInternalHTTPClient(time.Second, &MockLogger{}, fastRetries(), nil)

	router := gin.New()
	router.Use(hh.RequestID())
	router.GET("/", func(c *gin.Context) {
		req, _ := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, downstream.URL, nil)
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
		}
	})
	incoming := httptest.NewRequest(http.MethodGet, "/", nil)
	incoming.Header.Set(hh.RequestIDHeader, "req-1")
	router.ServeHTTP(httptest.NewRecorder(), incoming)

	select {
	case got := <-received:
		if got != "req-1" {
			t.Errorf("expected the caller's request ID, got %q", got)
		}
	default:
		t.Fatal("downstream was not called")
	}
}
