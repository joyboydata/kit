package scalev

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// SimplifiedStore is one row of GET /v3/stores/simplified. Users pick by
// Name; backend calls use ID; UniqueID is the stable cross-surface key.
type SimplifiedStore struct {
	ID       int64  `json:"id"`
	UniqueID string `json:"unique_id"`
	Name     string `json:"name"`
}

// FlexID decodes an identifier that may arrive as a JSON number or a
// string, normalizing to its text form.
type FlexID string

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexID) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*f = FlexID(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err == nil {
		*f = FlexID(n.String())
		return nil
	}
	return fmt.Errorf("scalev: id is neither string nor number: %s", string(data))
}

// CatalogItem is one row of GET /v3/stores/{id}/products or /bundles:
// enough to render the builder dropdown (value = Type + ID, label = Name).
// Scalev is SoT — this is a read-only projection, never persisted.
type CatalogItem struct {
	ID   FlexID `json:"id"`
	Name string `json:"name"`
	// Type is set by the listing caller (product|bundle), not the API.
	Type string `json:"-"`
}

// UnmarshalJSON implements json.Unmarshaler, accepting name or title.
func (c *CatalogItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID    FlexID `json:"id"`
		Name  string `json:"name"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.ID = raw.ID
	c.Name = raw.Name
	if c.Name == "" {
		c.Name = raw.Title
	}
	return nil
}

// StoresService reads the store catalog. Build via Client.Stores.
type StoresService struct {
	client *Client
}

// Simplified resolves the credential to its stores via
// GET /v3/stores/simplified. A valid credential on a business with no
// API-visible stores yields an empty slice.
func (s *StoresService) Simplified(ctx context.Context, opts ...CallOption) ([]SimplifiedStore, error) {
	cfg := callConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	retry := s.client.retry.clone()
	if cfg.retry != nil {
		retry = cfg.retry.clone()
	}
	body, err := s.client.do(ctx, http.MethodGet, "/v3/stores/simplified", s.client.callBusinessUID(cfg), nil, cfg.headers, retry, "")
	if err != nil {
		return nil, err
	}
	return decodeEnvelope[SimplifiedStore](body, "stores")
}

// Products reads GET /v3/stores/{id}/products for the dropdown.
func (s *StoresService) Products(ctx context.Context, storeID int64, opts ...CallOption) ([]CatalogItem, error) {
	return s.catalog(ctx, storeID, "products", "product", opts...)
}

// Bundles reads GET /v3/stores/{id}/bundles for the dropdown.
func (s *StoresService) Bundles(ctx context.Context, storeID int64, opts ...CallOption) ([]CatalogItem, error) {
	return s.catalog(ctx, storeID, "bundles", "bundle", opts...)
}

func (s *StoresService) catalog(ctx context.Context, storeID int64, path, typ string, opts ...CallOption) ([]CatalogItem, error) {
	cfg := callConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	retry := s.client.retry.clone()
	if cfg.retry != nil {
		retry = cfg.retry.clone()
	}
	url := fmt.Sprintf("/v3/stores/%d/%s", storeID, path)
	body, err := s.client.do(ctx, http.MethodGet, url, s.client.callBusinessUID(cfg), nil, cfg.headers, retry, "")
	if err != nil {
		return nil, err
	}
	items, err := decodeEnvelope[CatalogItem](body, path)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Type = typ
	}
	return items, nil
}
