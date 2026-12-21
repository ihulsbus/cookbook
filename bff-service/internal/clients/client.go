package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	hc "github.com/ihulsbus/cookbook/shared/httpclient"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// maxResponseBytes bounds how much of a downstream answer is read.
const maxResponseBytes = 16 << 20

// errNoCaller guards against a call that would go out unauthenticated.
var errNoCaller = errors.New("no caller token to forward")

// HTTPDoer sends a request. In production it is a shared/httpclient client
// built with NewInternalHTTPClient (retry, circuit breaker, timeout), one per
// downstream service so that one failing service cannot trip another's
// breaker.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Error is a failed downstream call.
type Error struct {
	Service string
	// StatusCode is the downstream status, or 0 when no answer arrived.
	StatusCode int
	// Message is the downstream error text. Only set for 4xx answers: a 5xx
	// text may describe internals.
	Message string
	Err     error
}

// Error implements the error interface.
func (e *Error) Error() string {
	switch {
	case e.Message != "":
		return fmt.Sprintf("%s: status %d: %s", e.Service, e.StatusCode, e.Message)
	case e.StatusCode != 0:
		return fmt.Sprintf("%s: status %d", e.Service, e.StatusCode)
	default:
		return fmt.Sprintf("%s: %v", e.Service, e.Err)
	}
}

// Unwrap returns the underlying cause, if any.
func (e *Error) Unwrap() error { return e.Err }

// IsClientError reports whether the service answered with a 4xx, meaning the
// caller's request was refused rather than the service being unwell.
func (e *Error) IsClientError() bool {
	return e.StatusCode >= 400 && e.StatusCode < 500
}

// IsNotFound reports whether err is a downstream 404.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.StatusCode == http.StatusNotFound
}

// service is the shared plumbing behind each typed client.
type service struct {
	name    string
	baseURL string
	http    HTTPDoer
}

func newService(name, baseURL string, doer HTTPDoer) service {
	return service{name: name, baseURL: strings.TrimRight(baseURL, "/"), http: doer}
}

// call sends one JSON request and decodes a 2xx answer into out. in and out
// may be nil.
func (s service) call(ctx context.Context, method, path string, query url.Values, in, out any) error {
	caller, ok := CallerFromContext(ctx)
	if !ok || caller.Authorization == "" {
		return &Error{Service: s.name, Err: errNoCaller}
	}

	target := s.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	var body io.Reader
	if in != nil {
		payload, err := json.Marshal(in)
		if err != nil {
			return &Error{Service: s.name, Err: fmt.Errorf("encode request: %w", err)}
		}
		body = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return &Error{Service: s.name, Err: fmt.Errorf("build request: %w", err)}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", caller.Authorization)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if caller.RequestID != "" {
		req.Header.Set(hh.RequestIDHeader, caller.RequestID)
	}
	if caller.TraceParent != "" {
		req.Header.Set("traceparent", caller.TraceParent)
	}

	resp, err := s.http.Do(req)
	if err != nil {
		var status *hc.StatusError
		if errors.As(err, &status) {
			return &Error{Service: s.name, StatusCode: status.StatusCode, Err: err}
		}
		return &Error{Service: s.name, Err: err}
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, maxResponseBytes)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		failure := &Error{Service: s.name, StatusCode: resp.StatusCode}
		if failure.IsClientError() {
			failure.Message = errorMessage(limited, resp.StatusCode)
		}
		return failure
	}

	if out == nil {
		return nil
	}
	if err := json.NewDecoder(limited).Decode(out); err != nil {
		return &Error{Service: s.name, Err: fmt.Errorf("decode response: %w", err)}
	}
	return nil
}

// errorMessage extracts the {"error": "..."} text every service answers with.
func errorMessage(body io.Reader, status int) string {
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(body).Decode(&payload); err != nil || payload.Error == "" {
		return strings.ToLower(http.StatusText(status))
	}
	return payload.Error
}

// batch looks up ids through a "?<param>=a,b,c" endpoint, splitting them into
// as many calls as the endpoint's limit requires. No ids means no call.
func batch[T any](ctx context.Context, s service, path, param string, ids []uuid.UUID, extra url.Values) ([]T, error) {
	var all []T
	for chunk := range slices.Chunk(ids, hh.MaxBatchIDs) {
		query := url.Values{param: {joinIDs(chunk)}}
		for key, values := range extra {
			query[key] = values
		}

		var page m.PaginatedResponse[T]
		if err := s.call(ctx, http.MethodGet, path, query, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
	}
	return all, nil
}

func joinIDs(ids []uuid.UUID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = id.String()
	}
	return strings.Join(parts, ",")
}
