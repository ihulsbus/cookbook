package http

import (
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

// RequestIDHeader carries the ID that ties together the log lines of every
// service involved in one request. bff-service assigns and forwards it.
const RequestIDHeader = "X-Request-ID"

// RequestLogger logs every handled request: as an error for a 5xx status or a
// handler error, a warning for 4xx, and info otherwise.
//
// Adapted from github.com/toorop/gin-logrus to match this app's logging output.
func RequestLogger(logger logrus.FieldLogger) gin.HandlerFunc {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}

	return func(c *gin.Context) {
		// Captured before c.Next(), since a handler may change the path.
		path := c.Request.URL.Path
		start := time.Now()
		c.Next()
		latency := time.Since(start)
		status := c.Writer.Status()

		entry := logger.WithFields(logrus.Fields{
			"method":     c.Request.Method,
			"path":       path,
			"statusCode": status,
			"clientIP":   c.ClientIP(),
			"hostname":   hostname,
			"userAgent":  c.Request.UserAgent(),
			"latency":    int((latency + time.Millisecond - 1) / time.Millisecond), // rounded up
			"referer":    c.Request.Referer(),
			"dataLength": max(c.Writer.Size(), 0),
			"requestID":  c.GetHeader(RequestIDHeader),
		})

		switch {
		case len(c.Errors) > 0:
			entry.Error(c.Errors.ByType(gin.ErrorTypePrivate).String())
		case status >= http.StatusInternalServerError:
			entry.Error()
		case status >= http.StatusBadRequest:
			entry.Warn()
		default:
			entry.Info()
		}
	}
}
