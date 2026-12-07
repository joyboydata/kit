package scalev

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func testClient(t *testing.T, srv *httptest.Server, opts ...Option) *Client {
	t.Helper()
	opts = append([]Option{WithAPIKey("test-key"), WithBaseURL(srv.URL)}, opts...)
	c, err := New(opts...)
	require.NoError(t, err)
	return c
}

func TestNewRequiresCredential(t *testing.T) {
	t.Setenv(EnvAPIKey, "")
	t.Setenv(EnvOAuthToken, "")
	_, err := New()
	require.ErrorContains(t, err, "missing credential")
}

func TestNewRejectsBoth(t *testing.T) {
	_, err := New(WithAPIKey("rk_x"), WithOAuthToken("tok"))
	require.ErrorContains(t, err, "mutually exclusive")
}

func TestNewExplicitEmptyDoesNotFallBack(t *testing.T) {
	t.Setenv(EnvAPIKey, "env-key")
	_, err := New(WithAPIKey(""))
	require.ErrorContains(t, err, "missing credential")
}

func TestNewReadsEnv(t *testing.T) {
	t.Setenv(EnvAPIKey, "  env-key\n")
	t.Setenv(EnvBaseURL, "")
	t.Setenv(EnvBusinessUID, "")
	c, err := New()
	require.NoError(t, err)
	require.Equal(t, "env-key", c.apiKey)
	require.Equal(t, DefaultBaseURL, c.baseURL)
}

func TestNewRejectsBadKeys(t *testing.T) {
	for _, key := range []string{"has space", "has\nnewline", "non-ascii-é"} {
		_, err := New(WithAPIKey(key))
		require.Error(t, err, "key %q", key)
	}
}

func TestStoresSimplified(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		require.Equal(t, "/v3/stores/simplified", r.URL.Path)
		require.Empty(t, r.URL.Query().Get("b_uid"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []any{
				map[string]any{"id": 7, "unique_id": "U7", "name": "Toko A"},
			},
		})
	}))
	defer srv.Close()

	stores, err := testClient(t, srv).Stores.Simplified(context.Background())
	require.NoError(t, err)
	require.Equal(t, "Bearer test-key", gotAuth)
	require.Len(t, stores, 1)
	require.Equal(t, int64(7), stores[0].ID)
	require.Equal(t, "U7", stores[0].UniqueID)
}

func TestStoresSimplifiedBareArray(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	stores, err := testClient(t, srv).Stores.Simplified(context.Background())
	require.NoError(t, err)
	require.NotNil(t, stores)
	require.Empty(t, stores)
}

func TestCatalogProducts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v3/stores/9/products", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []any{
				map[string]any{"id": 11, "name": "Kopi"},
				map[string]any{"id": "b2", "title": "Bundle X"},
			},
		})
	}))
	defer srv.Close()

	items, err := testClient(t, srv).Stores.Products(context.Background(), 9)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, FlexID("11"), items[0].ID)
	require.Equal(t, "Kopi", items[0].Name)
	require.Equal(t, "product", items[0].Type)
	require.Equal(t, FlexID("b2"), items[1].ID)
	require.Equal(t, "Bundle X", items[1].Name)
}

func TestBusinessUIDQuery(t *testing.T) {
	var gotUID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUID = r.URL.Query().Get("b_uid")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	c := testClient(t, srv, WithBusinessUID("ABC123"))
	_, err := c.Stores.Simplified(context.Background())
	require.NoError(t, err)
	require.Equal(t, "ABC123", gotUID)

	_, err = c.Stores.Simplified(context.Background(), WithCallBusinessUID(""))
	require.NoError(t, err)
	require.Equal(t, "", gotUID)
}

func TestUnauthorizedIsAuthNoRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"bad key"}`))
	}))
	defer srv.Close()

	_, err := testClient(t, srv).Stores.Simplified(context.Background())
	require.Error(t, err)
	var apiErr *APIError
	require.True(t, errors.As(err, &apiErr))
	require.True(t, apiErr.IsAuth())
	require.Equal(t, int32(1), calls.Load())
}

func TestRetry429ThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`busy`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	stores, err := testClient(t, srv).Stores.Simplified(context.Background())
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load())
	require.Empty(t, stores)
}

func TestIdentityMe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v3/me", r.URL.Path)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"auth_method": "oauth",
			"user":        map[string]any{"id": 1, "unique_id": "U1", "email": "a@b.c"},
			"connected_businesses": []any{
				map[string]any{"unique_id": "ABC123", "name": "Store A", "is_enabled": true, "scopes": []any{"order:list"}},
			},
		})
	}))
	defer srv.Close()

	me, err := testClient(t, srv).Identity.Me(context.Background())
	require.NoError(t, err)
	require.Equal(t, "oauth", me.AuthMethod)
	require.Len(t, me.ConnectedBusinesses, 1)
	require.Equal(t, "ABC123", me.ConnectedBusinesses[0].UniqueID)
}

func TestOAuthExchange(t *testing.T) {
	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v3/oauth/token", r.URL.Path)
		require.Empty(t, r.Header.Get("Authorization"))
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "AT", "refresh_token": "RT",
			"token_type": "Bearer", "expires_in": 3600,
		})
	}))
	defer srv.Close()

	tok, err := testClient(t, srv).OAuth.ExchangeCode(context.Background(), "code", "verifier", "cid", "secret")
	require.NoError(t, err)
	require.Equal(t, "authorization_code", gotBody["grant_type"])
	require.Equal(t, "AT", tok.AccessToken)
	require.Equal(t, 3600, tok.ExpiresIn)
}
