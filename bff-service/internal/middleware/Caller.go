package middleware

import (
	"regexp"

	"bff-service/internal/clients"

	"github.com/gin-gonic/gin"
	hh "github.com/ihulsbus/cookbook/shared/http"
)

// validTraceParent keeps a caller from injecting text into the logs of every
// downstream service.
var validTraceParent = regexp.MustCompile(`^[0-9a-f]{2}-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`)

// ForwardCaller stores the caller's bearer token, request ID and trace
// context for downstream calls. Must run after oidc.Module.RequireAuth, so
// that only a token which was already validated is ever forwarded, and after
// RequestID, which validates the ID.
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
