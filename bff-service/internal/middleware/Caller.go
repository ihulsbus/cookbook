package middleware

import (
	"regexp"

	"bff-service/internal/clients"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
)

var (
	// Restricting both keeps a caller from injecting text into the logs of
	// every downstream service.
	validRequestID   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	validTraceParent = regexp.MustCompile(`^[0-9a-f]{2}-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`)
)

// RequestID makes sure every request has an ID, keeping a valid one sent by
// the caller, and echoes it in the response.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(hh.RequestIDHeader)
		if !validRequestID.MatchString(id) {
			id = uuid.NewString()
			c.Request.Header.Set(hh.RequestIDHeader, id)
		}
		c.Header(hh.RequestIDHeader, id)
		c.Next()
	}
}

// ForwardCaller stores the caller's bearer token, request ID and trace
// context for downstream calls. Must run after oidc.Module.RequireAuth, so
// that only a token which was already validated is ever forwarded.
func ForwardCaller() gin.HandlerFunc {
	return func(c *gin.Context) {
		caller := clients.Caller{
			Authorization: c.GetHeader("Authorization"),
			RequestID:     c.GetHeader(hh.RequestIDHeader),
		}
		if trace := c.GetHeader("traceparent"); validTraceParent.MatchString(trace) {
			caller.TraceParent = trace
		}
		c.Request = c.Request.WithContext(clients.WithCaller(c.Request.Context(), caller))
		c.Next()
	}
}
