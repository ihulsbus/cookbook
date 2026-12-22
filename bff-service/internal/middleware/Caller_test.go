package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bff-service/internal/clients"

	"github.com/gin-gonic/gin"
	hh "github.com/ihulsbus/cookbook/shared/http"
	"github.com/stretchr/testify/assert"
)

func TestCallerForwarding(t *testing.T) {
	t.Parallel()

	const trace = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

	tests := []struct {
		name          string
		requestID     string
		trace         string
		keepRequestID bool
		wantTrace     string
	}{
		{name: "valid headers are kept", requestID: "abc-123", trace: trace, keepRequestID: true, wantTrace: trace},
		{name: "missing request ID is generated"},
		{name: "unsafe values are replaced", requestID: "a b\tc", trace: "nope"},
		{name: "oversized request ID is replaced", requestID: strings.Repeat("a", 65)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got clients.Caller
			router := gin.New()
			router.Use(hh.RequestID(), ForwardCaller())
			router.GET("/", func(c *gin.Context) { got, _ = clients.CallerFromContext(c.Request.Context()) })

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer token")
			req.Header.Set("X-Request-ID", tt.requestID)
			req.Header.Set("traceparent", tt.trace)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			assert.Equal(t, "Bearer token", got.Authorization)
			assert.Equal(t, tt.wantTrace, got.TraceParent)
			assert.NotEmpty(t, got.RequestID)
			assert.Equal(t, tt.keepRequestID, got.RequestID == tt.requestID)
			assert.Equal(t, got.RequestID, w.Header().Get("X-Request-ID"))
		})
	}
}
