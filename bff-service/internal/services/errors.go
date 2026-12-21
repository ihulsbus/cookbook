// Package services aggregates reads and orchestrates writes across the
// services behind the BFF.
package services

import (
	"errors"
	"fmt"

	"bff-service/internal/clients"
)

// ErrUpstream marks a failure of a service the response cannot do without.
var ErrUpstream = errors.New("a required service is unavailable")

// ValidationError is a request the BFF rejects before calling any service.
type ValidationError struct{ Message string }

// Error implements the error interface.
func (e *ValidationError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// upstream wraps err as ErrUpstream, deliberately without unwrapping to the
// original: a 403 from a child service after recipe-service granted access is
// a fault behind the BFF, not an answer for the caller.
func upstream(part Part, err error) error {
	return fmt.Errorf("%w: %s: %v", ErrUpstream, part, err)
}

// refusal reports whether err is a service declining the caller's request, as
// opposed to failing. Only refusals carry text that is safe to show.
func refusal(err error) (string, bool) {
	var e *clients.Error
	if errors.As(err, &e) && e.IsClientError() {
		return e.Message, true
	}
	return "", false
}
