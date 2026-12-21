// Package clients holds one typed client per downstream service. Every call
// carries the original caller's bearer token, so each service enforces its
// own authorization; the BFF has no credentials and never adds privileges.
package clients

import "context"

// Caller is what the BFF forwards from an incoming request to every
// downstream call made on its behalf.
type Caller struct {
	// Authorization is the full header value ("Bearer ...").
	Authorization string
	RequestID     string
	TraceParent   string
}

type callerKey struct{}

// WithCaller returns a context carrying caller for downstream calls.
func WithCaller(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

// CallerFromContext returns the Caller stored by WithCaller.
func CallerFromContext(ctx context.Context) (Caller, bool) {
	caller, ok := ctx.Value(callerKey{}).(Caller)
	return caller, ok
}
