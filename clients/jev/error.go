package jev

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// RequestIDHeader is the response header carrying the request's ID for
// support and log correlation.
const RequestIDHeader = "x-typesafe-request-id"

// APIError is an unsuccessful HTTP response from the TypeSafe API.
// Inspect with errors.As:
//
//	var apiErr *jev.APIError
//	if errors.As(err, &apiErr) && apiErr.IsRateLimit() { ... }
type APIError struct {
	// Status is the HTTP response status code.
	Status int
	// Body is the raw response body, if any.
	Body []byte
	// Headers are the response headers.
	Headers http.Header
	// Endpoint is the request method and URL without credentials, query, or
	// fragment, when available.
	Endpoint string
	// RequestID is the x-typesafe-request-id response header, or "".
	RequestID string

	detail string
	parsed bool
}

// Error implements error.
func (e *APIError) Error() string {
	if e.Endpoint != "" {
		return fmt.Sprintf("jev: %s: status %d: %s", e.Endpoint, e.Status, e.Detail())
	}
	return fmt.Sprintf("jev: status %d: %s", e.Status, e.Detail())
}

// Detail is the server's explanation: the string detail, a message field, or
// the raw body text. Bounded — the server shortens long values with ….
func (e *APIError) Detail() string {
	if !e.parsed {
		e.detail = parseDetail(e.Body)
		e.parsed = true
	}
	return e.detail
}

// IsAuth reports 401: missing or invalid API key.
func (e *APIError) IsAuth() bool { return e.Status == http.StatusUnauthorized }

// IsBadRequest reports 400: the body broke a request rule (bad encoding,
// too much nesting, non-finite numbers, malformed compression, or a request
// longer than the model's context).
func (e *APIError) IsBadRequest() bool { return e.Status == http.StatusBadRequest }

// IsUnprocessable reports 422: validation failed (missing field, malformed
// question). Detail names the offending field.
func (e *APIError) IsUnprocessable() bool { return e.Status == http.StatusUnprocessableEntity }

// IsRateLimit reports 429: slow down and retry. See RetryAfter.
func (e *APIError) IsRateLimit() bool { return e.Status == http.StatusTooManyRequests }

// IsOverloaded reports 529: TypeSafe is temporarily overloaded; retry.
func (e *APIError) IsOverloaded() bool { return e.Status == 529 }

// IsServer reports any 5xx.
func (e *APIError) IsServer() bool { return e.Status >= 500 && e.Status <= 599 }

// RetryAfter returns the server's requested wait from the Retry-After
// header (seconds or HTTP date), if present and parseable.
func (e *APIError) RetryAfter() (time.Duration, bool) {
	if e.Headers == nil {
		return 0, false
	}
	v := strings.TrimSpace(e.Headers.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	var secs int
	if _, err := fmt.Sscanf(v, "%d", &secs); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := time.Until(t)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

func parseDetail(body []byte) string {
	if len(body) == 0 {
		return "empty response body"
	}
	var env struct {
		Detail any `json:"detail"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return strings.TrimSpace(string(body))
	}
	switch d := env.Detail.(type) {
	case nil:
		return strings.TrimSpace(string(body))
	case string:
		if d == "" {
			return strings.TrimSpace(string(body))
		}
		return d
	case []any:
		parts := make([]string, 0, len(d))
		for _, item := range d {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			loc := ""
			if l, ok := m["loc"].([]any); ok {
				strs := make([]string, 0, len(l))
				for _, p := range l {
					strs = append(strs, fmt.Sprint(p))
				}
				loc = strings.Join(strs, ".")
			}
			msg, _ := m["msg"].(string)
			if loc != "" && msg != "" {
				parts = append(parts, loc+": "+msg)
			} else if msg != "" {
				parts = append(parts, msg)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
		return strings.TrimSpace(string(body))
	default:
		if b, err := json.Marshal(d); err == nil {
			return string(b)
		}
		return strings.TrimSpace(string(body))
	}
}

// ConnectionError is a request that failed without an HTTP response.
type ConnectionError struct {
	Err      error
	Endpoint string
}

// Error implements error.
func (e *ConnectionError) Error() string {
	if e.Endpoint != "" {
		return fmt.Sprintf("jev: %s: connection failed: %v", e.Endpoint, e.Err)
	}
	return fmt.Sprintf("jev: connection failed: %v", e.Err)
}

// Unwrap returns the underlying network error.
func (e *ConnectionError) Unwrap() error { return e.Err }

// TimeoutError is a request that exceeded its configured timeout.
type TimeoutError struct {
	Err      error
	Limit    time.Duration
	Endpoint string
}

// Error implements error.
func (e *TimeoutError) Error() string {
	if e.Endpoint != "" {
		return fmt.Sprintf("jev: %s: request timed out after %s: %v", e.Endpoint, e.Limit, e.Err)
	}
	return fmt.Sprintf("jev: request timed out after %s: %v", e.Limit, e.Err)
}

// Unwrap returns the underlying error.
func (e *TimeoutError) Unwrap() error { return e.Err }

// Timeout reports the configured timeout, so errors.As + Timeout() works
// with stdlib timeout checks.
func (e *TimeoutError) Timeout() bool { return true }
