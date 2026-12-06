package jev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"
)

// API defaults and model aliases. The response's Model field reports the
// versioned ID that answered; pin one once thresholds are tuned.
const (
	// DefaultBaseURL is the TypeSafe API root.
	DefaultBaseURL = "https://api.typesafe.ai"
	// DefaultModel is the SDK default model alias.
	DefaultModel = "jev-latest"
	// ModelLatest points to the most recent stable release.
	ModelLatest = "jev-latest"
	// ModelPreview points to the most recent build, including previews.
	ModelPreview = "jev-preview"

	// ImagesHeader opts a request into images and Box questions.
	ImagesHeader = "TypeSafe-Danger-Zone-Images"
	// LongContextHeader raises per-request and per-question context to 262k
	// tokens when set to "true".
	LongContextHeader = "TypeSafe-Danger-Zone-Long-Context"

	// EnvAPIKey, EnvBaseURL, EnvDefaultModel configure New when the matching
	// option is absent. Keys are whitespace-trimmed; empty, whitespace-bearing,
	// control-bearing, or non-ASCII keys are rejected before any request.
	EnvAPIKey       = "TYPESAFE_API_KEY"
	EnvBaseURL      = "TYPESAFE_BASE_URL"
	EnvDefaultModel = "TYPESAFE_DEFAULT_MODEL"
)

// Client is a TypeSafe Jev client. Build with New; safe for concurrent use.
type Client struct {
	apiKey     string
	baseURL    string
	model      string
	httpClient *http.Client
	headers    http.Header
	retry      *RetryPolicy

	Models *ModelsService
}

type clientConfig struct {
	apiKey     string
	apiKeySet  bool
	baseURL    string
	model      string
	httpClient *http.Client
	headers    http.Header
	retry      *RetryPolicy
}

// Option configures a Client.
type Option func(*clientConfig)

// WithAPIKey sets the API key. An explicitly empty key fails in New and does
// not fall back to the environment.
func WithAPIKey(key string) Option {
	return func(c *clientConfig) { c.apiKey = key; c.apiKeySet = true }
}

// WithBaseURL sets the API root, e.g. an AI gateway implementing the
// TypeSafe OpenAPI spec.
func WithBaseURL(url string) Option {
	return func(c *clientConfig) { c.baseURL = strings.TrimSpace(url) }
}

// WithModel sets the default model for requests that don't override it.
func WithModel(model string) Option {
	return func(c *clientConfig) { c.model = strings.TrimSpace(model) }
}

// WithHTTPClient sets the transport. The client never mutates it.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *clientConfig) { c.httpClient = hc }
}

// WithHeaders sets default headers sent on every request (e.g.
// LongContextHeader: "true" for 262k context).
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

// New builds a Client. The API key comes from WithAPIKey or TYPESAFE_API_KEY
// and is validated before any request; base URL and model fall back to
// TYPESAFE_BASE_URL / TYPESAFE_DEFAULT_MODEL, then compiled defaults.
func New(opts ...Option) (*Client, error) {
	cfg := clientConfig{headers: http.Header{}}
	for _, opt := range opts {
		opt(&cfg)
	}
	apiKey := cfg.apiKey
	if !cfg.apiKeySet {
		apiKey = os.Getenv(EnvAPIKey)
	}
	apiKey = strings.TrimSpace(apiKey)
	if err := validateAPIKey(apiKey); err != nil {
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
	model := cfg.model
	if model == "" {
		model = strings.TrimSpace(os.Getenv(EnvDefaultModel))
	}
	if model == "" {
		model = DefaultModel
	}
	hc := cfg.httpClient
	if hc == nil {
		hc = http.DefaultClient
	}
	c := &Client{
		apiKey:     apiKey,
		baseURL:    baseURL,
		model:      model,
		httpClient: hc,
		headers:    cfg.headers,
		retry:      DefaultRetryPolicy(),
	}
	if cfg.retry != nil {
		c.retry = cfg.retry.clone()
	}
	c.Models = &ModelsService{client: c}
	return c, nil
}

func validateAPIKey(key string) error {
	if key == "" {
		return fmt.Errorf("jev: missing API key: set %s or use WithAPIKey", EnvAPIKey)
	}
	for _, r := range key {
		if r > unicode.MaxASCII || unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("jev: invalid API key: must be printable ASCII without whitespace")
		}
	}
	return nil
}

type callConfig struct {
	model   string
	assets  []Image
	headers http.Header
	retry   *RetryPolicy
}

// CallOption configures a single SystemOne call.
type CallOption func(*callConfig)

// WithAssets attaches images referenced from state, instructions, or
// criteria. Each image's Ref() must appear in the request content.
func WithAssets(images ...Image) CallOption {
	return func(c *callConfig) { c.assets = append(c.assets, images...) }
}

// WithCallModel overrides the client's default model for one call.
func WithCallModel(model string) CallOption {
	return func(c *callConfig) { c.model = strings.TrimSpace(model) }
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

type systemOneRequest struct {
	Model     string              `json:"model"`
	State     Content             `json:"state"`
	Questions map[string]Question `json:"questions"`
	Assets    map[string]asset    `json:"assets,omitempty"`
}

// SystemOne evaluates every question against the same state in one request
// and returns one typed answer per question ID. Questions run in parallel
// server-side; extra questions cost tokens, not latency.
func (c *Client) SystemOne(ctx context.Context, state Content, questions map[string]Question, opts ...CallOption) (*SystemOneResponse, error) {
	cfg := callConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	if err := validateQuestions(questions); err != nil {
		return nil, err
	}
	for _, im := range cfg.assets {
		if err := validateImage(im); err != nil {
			return nil, err
		}
	}
	model := cfg.model
	if model == "" {
		model = c.model
	}
	assets := make(map[string]asset, len(cfg.assets))
	for _, im := range cfg.assets {
		if _, dup := assets[im.Reference]; dup {
			return nil, fmt.Errorf("jev: duplicate image reference %q", im.Reference)
		}
		assets[im.Reference] = im.toAsset()
	}
	var assetsOrNil map[string]asset
	if len(assets) > 0 {
		assetsOrNil = assets
	}
	body, err := json.Marshal(systemOneRequest{
		Model:     model,
		State:     state,
		Questions: questions,
		Assets:    assetsOrNil,
	})
	if err != nil {
		return nil, fmt.Errorf("jev: encode request: %w", err)
	}
	retry := c.retry.clone()
	if cfg.retry != nil {
		retry = cfg.retry.clone()
	}
	headers := http.Header{}
	for k, v := range c.headers {
		headers[k] = v
	}
	for k, v := range cfg.headers {
		headers[k] = v
	}
	if needsImagesHeader(questions, cfg.assets) {
		headers.Set(ImagesHeader, "true")
	}
	endpoint := "POST " + c.baseURL + "/v1/systemone"

	var lastErr error
	backoff := retry.BackoffInitial
	for attempt := 0; ; attempt++ {
		resp, err := c.doSystemOne(ctx, endpoint, headers, body, retry.Timeout)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		var apiErr *APIError
		retryable := false
		wait := backoffWithJitter(backoff, retry.BackoffJitter)
		switch {
		case errors.As(err, &apiErr):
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
			return nil, fmt.Errorf("jev: call canceled: %w", errors.Join(ctx.Err(), lastErr))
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

func (c *Client) doSystemOne(ctx context.Context, endpoint string, headers http.Header, body []byte, timeout time.Duration) (*SystemOneResponse, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	url := c.baseURL + "/v1/systemone"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("jev: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header[k] = v
	}
	res, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, &TimeoutError{Err: err, Limit: timeout, Endpoint: endpoint}
		}
		return nil, &ConnectionError{Err: err, Endpoint: endpoint}
	}
	defer func() { _ = res.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, &ConnectionError{Err: fmt.Errorf("read response: %w", err), Endpoint: endpoint}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		apiErr := &APIError{
			Status:    res.StatusCode,
			Body:      respBody,
			Headers:   res.Header.Clone(),
			Endpoint:  endpoint,
			RequestID: res.Header.Get(RequestIDHeader),
		}
		return nil, apiErr
	}
	var out SystemOneResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, &APIError{
			Status:    res.StatusCode,
			Body:      respBody,
			Headers:   res.Header.Clone(),
			Endpoint:  endpoint,
			RequestID: res.Header.Get(RequestIDHeader),
		}
	}
	if out.Answers == nil {
		return nil, &APIError{
			Status:    res.StatusCode,
			Body:      respBody,
			Headers:   res.Header.Clone(),
			Endpoint:  endpoint,
			RequestID: res.Header.Get(RequestIDHeader),
		}
	}
	return &out, nil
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

// ModelMetadata is one model or alias accepted by the model field.
type ModelMetadata struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ReleaseDate string `json:"release_date"`
}

// ModelList is the GET /v1/models response.
type ModelList struct {
	Models []ModelMetadata `json:"models"`
}

// ModelsService lists the models and aliases available to the account.
type ModelsService struct {
	client *Client
}

// List returns the model names the account can send in the model field.
func (m *ModelsService) List(ctx context.Context) (*ModelList, error) {
	c := m.client
	url := c.baseURL + "/v1/models"
	endpoint := "GET " + url
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("jev: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	for k, v := range c.headers {
		req.Header[k] = v
	}
	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, &ConnectionError{Err: err, Endpoint: endpoint}
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, &ConnectionError{Err: fmt.Errorf("read response: %w", err), Endpoint: endpoint}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, &APIError{
			Status:    res.StatusCode,
			Body:      body,
			Headers:   res.Header.Clone(),
			Endpoint:  endpoint,
			RequestID: res.Header.Get(RequestIDHeader),
		}
	}
	var out ModelList
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, &APIError{
			Status:    res.StatusCode,
			Body:      body,
			Headers:   res.Header.Clone(),
			Endpoint:  endpoint,
			RequestID: res.Header.Get(RequestIDHeader),
		}
	}
	return &out, nil
}
