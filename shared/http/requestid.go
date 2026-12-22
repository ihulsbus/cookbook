package http

import (
	"context"
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
)

// RequestIDHeader carries the ID that ties together the log lines of every
// service involved in one request.
const RequestIDHeader = "X-Request-ID"

const requestIDField = "requestID"

// validRequestID keeps a caller from injecting text into the logs.
var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type requestIDKey struct{}

// RequestID makes sure every request has an ID, keeping a valid one sent by
// the caller. It echoes the ID in the response and stores it in the request's
// context, where RequestIDFromContext, ForwardRequestID and LogWithRequestID
// find it. Must run before RequestLogger.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(RequestIDHeader)
		if !validRequestID.MatchString(id) {
			id = uuid.NewString()
			c.Request.Header.Set(RequestIDHeader, id)
		}
		c.Header(RequestIDHeader, id)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), requestIDKey{}, id))
		c.Next()
	}
}

// RequestIDFromContext returns the ID stored by RequestID, or "" outside a
// request.
func RequestIDFromContext(ctx context.Context) string {
	// A *gin.Context does not look values up in its request's context.
	if c, ok := ctx.(*gin.Context); ok && c.Request != nil {
		ctx = c.Request.Context()
	}
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// ForwardRequestID copies the request ID from an outgoing request's context
// to its header, unless the caller already set one.
func ForwardRequestID(req *http.Request) {
	if id := RequestIDFromContext(req.Context()); id != "" && req.Header.Get(RequestIDHeader) == "" {
		req.Header.Set(RequestIDHeader, id)
	}
}

// LogWithRequestID returns logger with ctx's request ID added to every line.
// L is whatever logger interface the caller uses; a logger that is not a
// logrus one (a test double), or a ctx without an ID, returns logger as is.
// L must be an interface: a tagged logger is a *logrus.Entry, so with
// L = *logrus.Logger the ID would be left out.
func LogWithRequestID[L any](ctx context.Context, logger L) L {
	id := RequestIDFromContext(ctx)
	fieldLogger, ok := any(logger).(logrus.FieldLogger)
	if id == "" || !ok {
		return logger
	}
	if tagged, ok := any(fieldLogger.WithField(requestIDField, id)).(L); ok {
		return tagged
	}
	return logger
}
