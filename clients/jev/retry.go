package jev

import "time"

// RetryPolicy configures retry behavior for the client or a single call.
// Mirrors the Python SDK's RetryPolicy with Go durations.
type RetryPolicy struct {
	// MaxRetries is the number of retries after the first attempt.
	// 0 disables retries. Default 2.
	MaxRetries int
	// BackoffInitial is the base delay before the first retry. Default 500ms.
	BackoffInitial time.Duration
	// BackoffMax caps the exponential backoff. Default 5s.
	BackoffMax time.Duration
	// BackoffJitter is the ± fraction applied to each backoff. Default 0.25.
	BackoffJitter float64
	// HTTPStatuses are the response statuses worth retrying.
	// Default 408, 429, and 500–599.
	HTTPStatuses map[int]bool
	// RespectRetryAfter honors the Retry-After header on 429/529 when
	// present. Default true.
	RespectRetryAfter bool
	// RetryConnection retries requests that fail without a response.
	// Default true.
	RetryConnection bool
	// RetryTimeout retries requests that exceed their timeout. Default true.
	RetryTimeout bool
	// Timeout is the per-attempt timeout. <=0 means no timeout.
	// Default 30s.
	Timeout time.Duration
}

// DefaultRetryPolicy returns the default policy: 2 retries, 0.5s→5s
// exponential backoff with 25% jitter, retrying 408/429/5xx, connection
// errors, and timeouts, honoring Retry-After, 30s per-attempt timeout.
func DefaultRetryPolicy() *RetryPolicy {
	statuses := map[int]bool{408: true, 429: true}
	for s := 500; s <= 599; s++ {
		statuses[s] = true
	}
	return &RetryPolicy{
		MaxRetries:        2,
		BackoffInitial:    500 * time.Millisecond,
		BackoffMax:        5 * time.Second,
		BackoffJitter:     0.25,
		HTTPStatuses:      statuses,
		RespectRetryAfter: true,
		RetryConnection:   true,
		RetryTimeout:      true,
		Timeout:           30 * time.Second,
	}
}

// clone returns a deep copy so callers can mutate the result freely.
func (p *RetryPolicy) clone() *RetryPolicy {
	if p == nil {
		return DefaultRetryPolicy()
	}
	out := *p
	if p.HTTPStatuses != nil {
		out.HTTPStatuses = make(map[int]bool, len(p.HTTPStatuses))
		for s, v := range p.HTTPStatuses {
			out.HTTPStatuses[s] = v
		}
	} else {
		out.HTTPStatuses = map[int]bool{}
	}
	if out.BackoffInitial <= 0 {
		out.BackoffInitial = 500 * time.Millisecond
	}
	if out.BackoffMax <= 0 {
		out.BackoffMax = 5 * time.Second
	}
	return &out
}

// retryStatus reports whether a response status is retryable.
func (p *RetryPolicy) retryStatus(status int) bool {
	return p.HTTPStatuses[status]
}
