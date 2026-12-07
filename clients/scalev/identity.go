package scalev

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// Identity is the GET /v3/me response: token-level identity, never the
// selected business. For OAuth tokens it lists every connected business;
// the caller selects one per business-scoped request via b_uid.
type Identity struct {
	AuthMethod          string              `json:"auth_method"`
	User                *IdentityUser       `json:"user,omitempty"`
	OAuthApplication    *OAuthApplication   `json:"oauth_application,omitempty"`
	ConnectedBusinesses []ConnectedBusiness `json:"connected_businesses,omitempty"`
}

// IdentityUser is the token owner.
type IdentityUser struct {
	ID       int64  `json:"id"`
	UniqueID string `json:"unique_id"`
	Email    string `json:"email"`
	FullName string `json:"fullname"`
	Avatar   string `json:"avatar"`
}

// OAuthApplication is the app the token was issued for.
type OAuthApplication struct {
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
}

// ConnectedBusiness is one business installation the token can act on.
// Pass UniqueID as b_uid on business-scoped calls when the token spans
// more than one business.
type ConnectedBusiness struct {
	UniqueID  string   `json:"unique_id"`
	Username  string   `json:"username"`
	Name      string   `json:"name"`
	IsEnabled bool     `json:"is_enabled"`
	Scopes    []string `json:"scopes"`
}

// IdentityService reads token identity. Build via Client.Identity.
type IdentityService struct {
	client *Client
}

// Me returns token-level identity for the client's credential.
// OAuth tokens with no remaining active business get a 403 *APIError
// without identity data — check with errors.As and IsForbidden.
func (s *IdentityService) Me(ctx context.Context, opts ...CallOption) (*Identity, error) {
	cfg := callConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	retry := s.client.retry.clone()
	if cfg.retry != nil {
		retry = cfg.retry.clone()
	}
	body, err := s.client.do(ctx, http.MethodGet, "/v3/me", "", nil, cfg.headers, retry, "")
	if err != nil {
		return nil, err
	}
	var out Identity
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("scalev: decode identity: %w", err)
	}
	return &out, nil
}
