package http

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestLogger(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		status      int
		err         error
		wantLevel   logrus.Level
		wantMessage string
	}{
		{name: "success", status: http.StatusOK, wantLevel: logrus.InfoLevel},
		{name: "client error", status: http.StatusNotFound, wantLevel: logrus.WarnLevel},
		{name: "server error", status: http.StatusBadGateway, wantLevel: logrus.ErrorLevel},
		{name: "handler error", status: http.StatusOK, err: errors.New("boom"), wantLevel: logrus.ErrorLevel, wantMessage: "boom"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			logger, hook := logtest.NewNullLogger()
			router := gin.New()
			router.Use(RequestLogger(logger))
			router.GET("/recipe", func(c *gin.Context) {
				c.Request.URL.Path = "/changed"
				if tt.err != nil {
					_ = c.Error(tt.err)
				}
				c.Status(tt.status)
			})
			req := httptest.NewRequest(http.MethodGet, "/recipe", nil)
			req.Header.Set(RequestIDHeader, "req-1")

			router.ServeHTTP(httptest.NewRecorder(), req)

			require.Len(t, hook.AllEntries(), 1)
			entry := hook.LastEntry()
			assert.Equal(t, tt.wantLevel, entry.Level)
			assert.Contains(t, entry.Message, tt.wantMessage)
			assert.Equal(t, "/recipe", entry.Data["path"])
			assert.Equal(t, tt.status, entry.Data["statusCode"])
			assert.Equal(t, "req-1", entry.Data["requestID"])
			assert.Equal(t, 0, entry.Data["dataLength"], "an empty body must not log as -1")
		})
	}
}
