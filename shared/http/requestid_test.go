package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contextWithID returns the context a handler sees for a request with id.
func contextWithID(t *testing.T, id string) context.Context {
	t.Helper()

	var ctx context.Context
	router := gin.New()
	router.Use(RequestID())
	router.GET("/", func(c *gin.Context) { ctx = c.Request.Context() })
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(RequestIDHeader, id)
	router.ServeHTTP(httptest.NewRecorder(), req)
	return ctx
}

func TestRequestID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		header string
		kept   bool
	}{
		{name: "valid ID is kept", header: "abc-123_x.y", kept: true},
		{name: "missing ID is generated"},
		{name: "unsafe ID is replaced", header: "a b\tc"},
		{name: "oversized ID is replaced", header: strings.Repeat("a", 65)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var fromRequest, fromGin, header string
			router := gin.New()
			router.Use(RequestID())
			router.GET("/", func(c *gin.Context) {
				fromRequest = RequestIDFromContext(c.Request.Context())
				fromGin = RequestIDFromContext(c)
				header = c.GetHeader(RequestIDHeader)
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set(RequestIDHeader, tt.header)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			require.NotEmpty(t, fromRequest)
			assert.Equal(t, tt.kept, fromRequest == tt.header)
			assert.Equal(t, fromRequest, fromGin)
			assert.Equal(t, fromRequest, header)
			assert.Equal(t, fromRequest, w.Header().Get(RequestIDHeader))
		})
	}
}

func TestForwardRequestID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		ctx      context.Context
		existing string
		want     string
	}{
		{name: "from the context", ctx: contextWithID(t, "req-1"), want: "req-1"},
		{name: "an explicit header wins", ctx: contextWithID(t, "req-1"), existing: "own", want: "own"},
		{name: "outside a request", ctx: context.Background()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req, err := http.NewRequestWithContext(tt.ctx, http.MethodGet, "http://example.test", nil)
			require.NoError(t, err)
			if tt.existing != "" {
				req.Header.Set(RequestIDHeader, tt.existing)
			}

			ForwardRequestID(req)

			assert.Equal(t, tt.want, req.Header.Get(RequestIDHeader))
		})
	}
}

type warner interface {
	Warnf(format string, args ...interface{})
}

type plainLogger struct{ lines int }

func (l *plainLogger) Warnf(string, ...interface{}) { l.lines++ }

func TestLogWithRequestID(t *testing.T) {
	t.Parallel()

	t.Run("adds the ID through any logger interface", func(t *testing.T) {
		t.Parallel()
		logger, hook := logtest.NewNullLogger()

		LogWithRequestID[warner](contextWithID(t, "req-1"), logger).Warnf("boom")
		LogWithRequestID[logrus.FieldLogger](contextWithID(t, "req-2"), logger).Warnf("boom")

		require.Len(t, hook.AllEntries(), 2)
		assert.Equal(t, "req-1", hook.AllEntries()[0].Data["requestID"])
		assert.Equal(t, "req-2", hook.AllEntries()[1].Data["requestID"])
	})

	t.Run("leaves other loggers and contexts alone", func(t *testing.T) {
		t.Parallel()
		plain := &plainLogger{}
		LogWithRequestID[warner](contextWithID(t, "req-1"), plain).Warnf("boom")
		assert.Equal(t, 1, plain.lines)

		logger, _ := logtest.NewNullLogger()
		assert.Same(t, logger, LogWithRequestID(context.Background(), logger))
		// *logrus.Entry is not a *logrus.Logger, so the ID cannot be added.
		assert.Same(t, logger, LogWithRequestID(contextWithID(t, "req-1"), logger))
	})
}
