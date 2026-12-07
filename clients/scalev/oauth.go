package scalev

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// TokenResponse is a successful POST /v3/oauth/token response.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

// InstallationStatus is one merchant connection snapshot from
// POST /v3/oauth/installation/status. It covers a single installation —
// passing a multi-business token reference is an error; use
// Identity.Me to list businesses on such tokens.
type InstallationStatus struct {
	AuthorizedBusinessID int64    `json:"authorized_business_id"`
	ClientID             string   `json:"client_id"`
	IsActive             bool     `json:"is_active"`
	IsEnabled            bool     `json:"is_enabled"`
	GrantedScopes        []string `json:"granted_scopes"`
	WebhookStatus        string   `json:"webhook_status"`
	GrantedWebhookEvents []string `json:"granted_webhook_events"`
	ApprovedBillingTags  []string `json:"approved_billing_tags"`
	ManageLaunchAvail    bool     `json:"manage_launch_available"`
	UpdatedAt            string   `json:"updated_at"`
}

// Introspection is the POST /v3/oauth/introspect verdict for a token.
type Introspection struct {
	Active    bool   `json:"active"`
	ClientID  string `json:"client_id"`
	Scope     string `json:"scope"`
	TokenType string `json:"token_type"`
}

// OAuthService runs the install/token flows. Build via Client.OAuth.
// These endpoints carry client credentials in the body and never take the
// client's bearer token, so they work before any installation exists.
type OAuthService struct {
	client *Client
}

func (s *OAuthService) retryFor(opts []CallOption) (*RetryPolicy, http.Header) {
	cfg := callConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	retry := s.client.retry.clone()
	if cfg.retry != nil {
		retry = cfg.retry.clone()
	}
	return retry, cfg.headers
}

func postJSON[T any](ctx context.Context, s *OAuthService, path string, payload any, opts []CallOption, what string) (*T, error) {
	retry, headers := s.retryFor(opts)
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("scalev: encode %s: %w", what, err)
	}
	body, err := s.client.doPublic(ctx, http.MethodPost, path, raw, headers, retry)
	if err != nil {
		return nil, err
	}
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("scalev: decode %s: %w", what, err)
	}
	return &out, nil
}

// ExchangeCode trades an authorization code (plus PKCE verifier) for the
// first access/refresh pair. Codes live 10 minutes and are single-use.
func (s *OAuthService) ExchangeCode(ctx context.Context, code, verifier, clientID, clientSecret string, opts ...CallOption) (*TokenResponse, error) {
	return postJSON[TokenResponse](ctx, s, "/v3/oauth/token", map[string]string{
		"grant_type":    "authorization_code",
		"code":          code,
		"code_verifier": verifier,
		"client_id":     clientID,
		"client_secret": clientSecret,
	}, opts, "token exchange")
}

// Refresh rotates an access token. Always replace both tokens from the
// response; refresh reloads the connected businesses and drops revoked or
// disabled ones. Fails when the last connected business is gone.
func (s *OAuthService) Refresh(ctx context.Context, refreshToken, clientID, clientSecret string, opts ...CallOption) (*TokenResponse, error) {
	return postJSON[TokenResponse](ctx, s, "/v3/oauth/token", map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": refreshToken,
		"client_id":     clientID,
		"client_secret": clientSecret,
	}, opts, "token refresh")
}

// Introspect checks whether a token is currently active.
func (s *OAuthService) Introspect(ctx context.Context, token, tokenType, clientID, clientSecret string, opts ...CallOption) (*Introspection, error) {
	return postJSON[Introspection](ctx, s, "/v3/oauth/introspect", map[string]string{
		"token":         token,
		"token_type":    tokenType,
		"client_id":     clientID,
		"client_secret": clientSecret,
	}, opts, "introspection")
}

// Revoke revokes an access or refresh token (tokenType: access|refresh).
// Success returns HTTP 204 with no body.
func (s *OAuthService) Revoke(ctx context.Context, token, tokenType, clientID, clientSecret string, opts ...CallOption) error {
	retry, headers := s.retryFor(opts)
	raw, err := json.Marshal(map[string]string{
		"token":         token,
		"token_type":    tokenType,
		"client_id":     clientID,
		"client_secret": clientSecret,
	})
	if err != nil {
		return fmt.Errorf("scalev: encode revocation: %w", err)
	}
	_, err = s.client.doPublic(ctx, http.MethodPost, "/v3/oauth/revoke", raw, headers, retry)
	return err
}

// InstallationStatus returns one merchant connection snapshot for an
// app-backend lookup.
func (s *OAuthService) InstallationStatus(ctx context.Context, token, tokenType, clientID, clientSecret string, opts ...CallOption) (*InstallationStatus, error) {
	return postJSON[InstallationStatus](ctx, s, "/v3/oauth/installation/status", map[string]string{
		"token":         token,
		"token_type":    tokenType,
		"client_id":     clientID,
		"client_secret": clientSecret,
	}, opts, "installation status")
}

// ExchangeLaunchToken trades a short-lived Manage launch token (from a
// merchant launch link) for an installation snapshot.
func (s *OAuthService) ExchangeLaunchToken(ctx context.Context, launchToken, clientID, clientSecret string, opts ...CallOption) (*InstallationStatus, error) {
	return postJSON[InstallationStatus](ctx, s, "/v3/oauth/installation/launch-token/exchange", map[string]string{
		"launch_token":  launchToken,
		"client_id":     clientID,
		"client_secret": clientSecret,
	}, opts, "launch token")
}

// ListScopes returns the machine scope catalog (scope → description).
// Public helper endpoint; no credential scopes required. Accepts a bare
// map as well as {data:{...}} / {scopes:{...}} envelopes.
func (s *OAuthService) ListScopes(ctx context.Context, opts ...CallOption) (map[string]string, error) {
	retry, headers := s.retryFor(opts)
	body, err := s.client.doPublic(ctx, http.MethodGet, "/v3/oauth/scopes", nil, headers, retry)
	if err != nil {
		return nil, err
	}
	var direct map[string]string
	if err := json.Unmarshal(body, &direct); err == nil {
		if _, ok := direct["data"]; !ok {
			if _, ok := direct["scopes"]; !ok {
				return direct, nil
			}
		}
	}
	var wrapped map[string]map[string]string
	if err := json.Unmarshal(body, &wrapped); err != nil {
		return nil, fmt.Errorf("scalev: decode scopes: %w", err)
	}
	if m, ok := wrapped["data"]; ok {
		return m, nil
	}
	if m, ok := wrapped["scopes"]; ok {
		return m, nil
	}
	return nil, fmt.Errorf("scalev: decode scopes: unexpected shape")
}
