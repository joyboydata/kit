package scalev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
)

// API defaults. Paths below append the /v3 namespace, matching the
// OpenAPI servers URL (https://api.scalev.com).
const (
	// DefaultBaseURL is the Scalev API root.
	DefaultBaseURL = "https://api.scalev.com"

	// EnvAPIKey, EnvOAuthToken, EnvBaseURL, EnvBusinessUID configure New
	// when the matching option is absent. Explicitly empty values fail in
	// New instead of falling back to the environment.
	EnvAPIKey      = "SCALEV_API_KEY"
	EnvOAuthToken  = "SCALEV_OAUTH_TOKEN"
	EnvBaseURL     = "SCALEV_BASE_URL"
	EnvBusinessUID = "SCALEV_BUSINESS_UID"
)

// Client is a Scalev v3 client. Build with New; safe for concurrent use.
// It holds one credential (API key or OAuth access token); multi-tenant
// fan-out lives in the caller, which builds one client per credential.
type Client struct {
	apiKey      string
	oauthToken  string
	baseURL     string
	businessUID string
	httpClient  *http.Client
	headers     http.Header
	retry       *RetryPolicy

	Identity *IdentityService
	Stores   *StoresService
	OAuth    *OAuthService
}

type clientConfig struct {
	apiKey      string
	apiKeySet   bool
	oauthToken  string
	oauthSet    bool
	baseURL     string
	businessUID string
	httpClient  *http.Client
	headers     http.Header
	retry       *RetryPolicy
}

// Option configures a Client.
type Option func(*clientConfig)

// WithAPIKey sets the business API key (`rk_...`/`sk_...`). An explicitly
// empty key fails in New and does not fall back to the environment.
// Mutually exclusive with WithOAuthToken.
func WithAPIKey(key string) Option {
	return func(c *clientConfig) { c.apiKey = key; c.apiKeySet = true }
}

// WithOAuthToken sets the OAuth access token for installation auth. An
// explicitly empty token fails in New. Mutually exclusive with WithAPIKey.
func WithOAuthToken(token string) Option {
	return func(c *clientConfig) { c.oauthToken = token; c.oauthSet = true }
}

// WithBaseURL sets the API root, e.g. a sandbox fake in tests.
func WithBaseURL(rawURL string) Option {
	return func(c *clientConfig) { c.baseURL = strings.TrimSpace(rawURL) }
}

// WithBusinessUID sets the default selected business (`b_uid`) for
// business-scoped calls. Required when the credential spans more than one
// business; omit when it spans exactly one.
func WithBusinessUID(uid string) Option {
	return func(c *clientConfig) { c.businessUID = strings.TrimSpace(uid) }
}

// WithHTTPClient sets the transport. The client never mutates it.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *clientConfig) { c.httpClient = hc }
}

// WithHeaders sets default headers sent on every request.
func WithHeaders(h map[string]string) Option {
	return func(c *clientConfig) {
		if c.headers == nil {
			c.headers = http.Header{}
		}
		for k, v := range h {
			c.headers.Set(k, v)
		}
	}
}

// WithRetry sets the default retry policy. Nil restores the default policy.
func WithRetry(p *RetryPolicy) Option {
	return func(c *clientConfig) { c.retry = p }
}

// New builds a Client. Exactly one of API key / OAuth token must be set
// (option or env); both set is an error. Base URL and business UID fall
// back to env, then compiled defaults.
func New(opts ...Option) (*Client, error) {
	cfg := clientConfig{headers: http.Header{}}
	for _, opt := range opts {
		opt(&cfg)
	}
	apiKey := cfg.apiKey
	if !cfg.apiKeySet {
		apiKey = os.Getenv(EnvAPIKey)
	}
	oauthToken := cfg.oauthToken
	if !cfg.oauthSet {
		oauthToken = os.Getenv(EnvOAuthToken)
	}
	apiKey = strings.TrimSpace(apiKey)
	oauthToken = strings.TrimSpace(oauthToken)
	if apiKey != "" && oauthToken != "" {
		return nil, fmt.Errorf("scalev: WithAPIKey and WithOAuthToken are mutually exclusive")
	}
	credential := apiKey
	if credential == "" {
		credential = oauthToken
	}
	if err := validateCredential(credential); err != nil {
		return nil, err
	}
	baseURL := cfg.baseURL
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv(EnvBaseURL))
	}
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	uid := cfg.businessUID
	if uid == "" {
		uid = strings.TrimSpace(os.Getenv(EnvBusinessUID))
	}
	if uid != "" {
		if err := validateBusinessUID(uid); err != nil {
			return nil, err
		}
	}
	hc := cfg.httpClient
	if hc == nil {
		hc = http.DefaultClient
	}
	c := &Client{
		apiKey:      apiKey,
		oauthToken:  oauthToken,
		baseURL:     baseURL,
		businessUID: uid,
		httpClient:  hc,
		headers:     cfg.headers,
		retry:       DefaultRetryPolicy(),
	}
	if cfg.retry != nil {
		c.retry = cfg.retry.clone()
	}
	c.Identity = &IdentityService{client: c}
	c.Stores = &StoresService{client: c}
	c.OAuth = &OAuthService{client: c}
	return c, nil
}

func validateCredential(key string) error {
	if key == "" {
		return fmt.Errorf("scalev: missing credential: set %s or %s, or use WithAPIKey/WithOAuthToken", EnvAPIKey, EnvOAuthToken)
	}
	for _, r := range key {
		if r > unicode.MaxASCII || unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("scalev: invalid credential: must be printable ASCII without whitespace")
		}
	}
	return nil
}

func validateBusinessUID(uid string) error {
	if uid == "" {
		return nil
	}
	for _, r := range uid {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("scalev: invalid business UID: must not contain whitespace")
		}
	}
	return nil
}

// credential is the bearer value for machine routes.
func (c *Client) credential() string {
	if c.apiKey != "" {
		return c.apiKey
	}
	return c.oauthToken
}

type callConfig struct {
	businessUID string
	businessSet bool
	headers     http.Header
	retry       *RetryPolicy
}

// CallOption configures a single call.
type CallOption func(*callConfig)

// WithCallBusinessUID overrides the client's default selected business
// for one call. An explicitly empty value omits b_uid for that call.
func WithCallBusinessUID(uid string) CallOption {
	return func(c *callConfig) { c.businessUID = uid; c.businessSet = true }
}

// WithCallHeaders adds headers for one call.
func WithCallHeaders(h map[string]string) CallOption {
	return func(c *callConfig) {
		if c.headers == nil {
			c.headers = http.Header{}
		}
		for k, v := range h {
			c.headers.Set(k, v)
		}
	}
}

// WithRetryPolicy overrides the client's retry policy for one call.
// Nil keeps the client's default policy for the call.
func WithRetryPolicy(p *RetryPolicy) CallOption {
	return func(c *callConfig) { c.retry = p }
}

func (c *Client) callBusinessUID(cfg callConfig) string {
	if cfg.businessSet {
		return strings.TrimSpace(cfg.businessUID)
	}
	return c.businessUID
}

func (c *Client) pathWithBusiness(path, uid string) string {
	if uid == "" {
		return c.baseURL + path
	}
	u := c.baseURL + path
	if strings.Contains(u, "?") {
		return u + "&b_uid=" + url.QueryEscape(uid)
	}
	return u + "?b_uid=" + url.QueryEscape(uid)
}

// do performs an authenticated machine request with retries, returning the
// raw body on 2xx or a typed *APIError / transport error.
func (c *Client) do(ctx context.Context, method, path, queryUID string, body []byte, callHeaders http.Header, retry *RetryPolicy, contentType string) ([]byte, error) {
	endpointURL := c.pathWithBusiness(path, queryUID)
	headers := http.Header{}
	for k, v := range c.headers {
		headers[k] = v
	}
	for k, v := range callHeaders {
		headers[k] = v
	}

	var lastErr error
	backoff := retry.BackoffInitial
	for attempt := 0; ; attempt++ {
		respBody, apiErr, connErr := c.doOnce(ctx, method, endpointURL, headers, body, retry.Timeout, contentType, true)
		if connErr == nil && apiErr == nil {
			return respBody, nil
		}
		err := connErr
		if err == nil {
			err = apiErr
		}
		lastErr = err
		retryable := false
		wait := backoffWithJitter(backoff, retry.BackoffJitter)
		switch {
		case apiErr != nil:
			if !retry.retryStatus(apiErr.Status) {
				return nil, err
			}
			if retry.RespectRetryAfter {
				if d, ok := apiErr.RetryAfter(); ok {
					wait = d
				}
			}
			retryable = true
		case isTimeoutError(err):
			retryable = retry.RetryTimeout
		default:
			retryable = retry.RetryConnection
		}
		if !retryable || attempt >= retry.MaxRetries {
			return nil, lastErr
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("scalev: call canceled: %w", errors.Join(ctx.Err(), lastErr))
		case <-time.After(wait):
		}
		backoff = time.Duration(float64(backoff) * 2)
		if backoff > retry.BackoffMax {
			backoff = retry.BackoffMax
		}
	}
}

// doPublic performs an unauthenticated request (OAuth flows, scope
// catalog): no bearer header, same retry transport.
func (c *Client) doPublic(ctx context.Context, method, path string, body []byte, callHeaders http.Header, retry *RetryPolicy) ([]byte, error) {
	endpointURL := c.baseURL + path
	headers := http.Header{}
	for k, v := range c.headers {
		headers[k] = v
	}
	for k, v := range callHeaders {
		headers[k] = v
	}

	var lastErr error
	backoff := retry.BackoffInitial
	for attempt := 0; ; attempt++ {
		respBody, apiErr, connErr := c.doOnce(ctx, method, endpointURL, headers, body, retry.Timeout, "application/json", false)
		if connErr == nil && apiErr == nil {
			return respBody, nil
		}
		err := connErr
		if err == nil {
			err = apiErr
		}
		lastErr = err
		retryable := false
		wait := backoffWithJitter(backoff, retry.BackoffJitter)
		switch {
		case apiErr != nil:
			if !retry.retryStatus(apiErr.Status) {
				return nil, err
			}
			if retry.RespectRetryAfter {
				if d, ok := apiErr.RetryAfter(); ok {
					wait = d
				}
			}
			retryable = true
		case isTimeoutError(err):
			retryable = retry.RetryTimeout
		default:
			retryable = retry.RetryConnection
		}
		if !retryable || attempt >= retry.MaxRetries {
			return nil, lastErr
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("scalev: call canceled: %w", errors.Join(ctx.Err(), lastErr))
		case <-time.After(wait):
		}
		backoff = time.Duration(float64(backoff) * 2)
		if backoff > retry.BackoffMax {
			backoff = retry.BackoffMax
		}
	}
}

func isTimeoutError(err error) bool {
	var te *TimeoutError
	return errors.As(err, &te)
}

func (c *Client) doOnce(ctx context.Context, method, rawURL string, headers http.Header, body []byte, timeout time.Duration, contentType string, withAuth bool) (respBody []byte, apiErr *APIError, connErr error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, nil, &ConnectionError{Err: fmt.Errorf("build request: %w", err), Endpoint: method + " " + rawURL}
	}
	if withAuth {
		req.Header.Set("Authorization", "Bearer "+c.credential())
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header[k] = v
	}
	endpoint := req.Method + " " + rawURL
	res, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, nil, &TimeoutError{Err: err, Limit: timeout, Endpoint: endpoint}
		}
		return nil, nil, &ConnectionError{Err: err, Endpoint: endpoint}
	}
	defer func() { _ = res.Body.Close() }()
	respBytes, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, nil, &ConnectionError{Err: fmt.Errorf("read response: %w", err), Endpoint: endpoint}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		rid := res.Header.Get(RequestIDHeader)
		if rid == "" {
			rid = res.Header.Get("X-Request-Id")
		}
		return nil, &APIError{
			Status:    res.StatusCode,
			Body:      respBytes,
			Headers:   res.Header.Clone(),
			Endpoint:  endpoint,
			RequestID: rid,
		}, nil
	}
	return respBytes, nil, nil
}

// backoffWithJitter applies ±jitter to d.
func backoffWithJitter(d time.Duration, jitter float64) time.Duration {
	if jitter <= 0 || d <= 0 {
		return d
	}
	f := 1 + jitter*(2*rand.Float64()-1)
	out := time.Duration(float64(d) * f)
	if out < 0 {
		return 0
	}
	return out
}

// decodeEnvelope decodes {data:[...]} first, then a bare array, normalizing
// nil to an empty slice.
func decodeEnvelope[T any](body []byte, what string) ([]T, error) {
	var enveloped struct {
		Data []T `json:"data"`
	}
	if err := json.Unmarshal(body, &enveloped); err == nil && enveloped.Data != nil {
		return enveloped.Data, nil
	}
	var bare []T
	if err := json.Unmarshal(body, &bare); err != nil {
		return nil, fmt.Errorf("scalev: decode %s: %w", what, err)
	}
	if bare == nil {
		return []T{}, nil
	}
	return bare, nil
}
