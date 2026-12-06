package jev

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func testClient(t *testing.T, srv *httptest.Server, opts ...Option) *Client {
	t.Helper()
	opts = append([]Option{WithAPIKey("test-key"), WithBaseURL(srv.URL)}, opts...)
	c, err := New(opts...)
	require.NoError(t, err)
	return c
}

func TestNewMissingKey(t *testing.T) {
	t.Setenv(EnvAPIKey, "")
	_, err := New()
	require.ErrorContains(t, err, "missing API key")
}

func TestNewExplicitEmptyKeyDoesNotFallBack(t *testing.T) {
	t.Setenv(EnvAPIKey, "env-key")
	_, err := New(WithAPIKey(""))
	require.ErrorContains(t, err, "missing API key")
}

func TestNewTrimsKeyAndReadsEnv(t *testing.T) {
	t.Setenv(EnvAPIKey, "  env-key\n")
	t.Setenv(EnvBaseURL, "")
	t.Setenv(EnvDefaultModel, "")
	c, err := New()
	require.NoError(t, err)
	require.Equal(t, "env-key", c.apiKey)
	require.Equal(t, DefaultBaseURL, c.baseURL)
	require.Equal(t, DefaultModel, c.model)
}

func TestNewRejectsBadKeys(t *testing.T) {
	for _, key := range []string{"has space", "has\nnewline", "contr\x01ol", "non-ascii-é"} {
		_, err := New(WithAPIKey(key))
		require.Error(t, err, "key %q", key)
	}
}

func TestSystemOneRoundTrip(t *testing.T) {
	var gotAuth, gotImages, gotModel string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotImages = r.Header.Get(ImagesHeader)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		gotModel, _ = gotBody["model"].(string)
		w.Header().Set(RequestIDHeader, "req-123")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "jev-1.14.0",
			"answers": map[string]any{
				"department": map[string]any{
					"type": "choice", "choice": "technical",
					"confidence":    0.9,
					"probabilities": map[string]any{"billing": 0.1, "technical": 0.9},
				},
				"frustration": map[string]any{
					"type": "score", "score": 1.7, "confidence": 0.55,
					"legend":        map[string]any{"0": "low", "1": "mid", "2": "high"},
					"probabilities": map[string]any{"0": 0.1, "1": 0.1, "2": 0.8},
				},
				"is_urgent": map[string]any{"type": "noul", "noul": 0.99},
			},
			"usage": map[string]any{"input_tokens": 428, "output_tokens": 73},
		})
	}))
	defer srv.Close()

	c := testClient(t, srv)
	resp, err := c.SystemOne(context.Background(),
		"Our API returns 500 on every request.",
		map[string]Question{
			"department":  Choice("Which team?", map[string]Content{"billing": Text("..."), "technical": Text("...")}),
			"frustration": Score("How frustrated?", []Content{Text("low"), Text("mid"), Text("high")}),
			"is_urgent":   Noul("Urgent?"),
		})
	require.NoError(t, err)
	require.Equal(t, "Bearer test-key", gotAuth)
	require.Equal(t, "", gotImages) // no assets, no box
	require.Equal(t, "jev-latest", gotModel)
	require.Equal(t, "jev-1.14.0", resp.Model)
	require.Equal(t, 428, resp.Usage.InputTokens)

	require.Equal(t, "technical", resp.Choices["department"].Choice)
	require.InDelta(t, 0.9, resp.Choices["department"].Confidence, 1e-9)
	require.Equal(t, "technical", resp.Answers["department"].(*ChoiceAnswer).Choice)
	require.InDelta(t, 1.7, resp.Scores["frustration"].Score, 1e-9)
	require.Equal(t, "mid", resp.Scores["frustration"].Legend["1"])
	require.InDelta(t, 0.99, resp.Nouls["is_urgent"].Noul, 1e-9)
	require.Empty(t, resp.Boxes)
}

func TestSystemOneBoxNullConfidence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "true", r.Header.Get(ImagesHeader))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "jev-preview",
			"answers": map[string]any{
				"loc": map[string]any{
					"type":       "box",
					"box":        map[string]any{"top": 0.2, "bottom": 0.66, "left": 0.19, "right": 0.68},
					"confidence": nil,
				},
			},
			"usage": map[string]any{"input_tokens": 1, "output_tokens": 2},
		})
	}))
	defer srv.Close()

	c := testClient(t, srv)
	resp, err := c.SystemOne(context.Background(), Text("photo"),
		map[string]Question{"loc": Box("Locate it.")})
	require.NoError(t, err)
	box := resp.Boxes["loc"]
	require.NotNil(t, box)
	require.Nil(t, box.Confidence)
	require.InDelta(t, 0.68, box.Box.Right, 1e-9)
}

func TestSystemOneSendsImageAssets(t *testing.T) {
	var gotImages string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotImages = r.Header.Get(ImagesHeader)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "jev-1.14.0",
			"answers": map[string]any{"p": map[string]any{"type": "noul", "noul": 0.1}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
	defer srv.Close()

	photo := ImageFromBytes("door-1", "jpg", []byte{0xFF, 0xD8, 0xFF})
	require.Equal(t, "door-1", photo.Ref())
	c := testClient(t, srv)
	_, err := c.SystemOne(context.Background(),
		map[string]any{"door": photo.Ref()},
		map[string]Question{"p": Noul("Person in `door`?")},
		WithAssets(photo))
	require.NoError(t, err)
	require.Equal(t, "true", gotImages)
	assets, ok := gotBody["assets"].(map[string]any)
	require.True(t, ok, "assets must be sent, got %v", gotBody)
	entry, ok := assets["door-1"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "jpg", entry["format"])
	require.NotEmpty(t, entry["data_base64"])
}

func TestSystemOneValidation(t *testing.T) {
	c, err := New(WithAPIKey("k"))
	require.NoError(t, err)
	ctx := context.Background()

	_, err = c.SystemOne(ctx, "s", nil)
	require.ErrorContains(t, err, "must not be empty")

	_, err = c.SystemOne(ctx, "s", map[string]Question{
		"bad": Choice("x?", map[string]Content{}),
	})
	require.ErrorContains(t, err, "1–255")

	_, err = c.SystemOne(ctx, "s", map[string]Question{
		"bad": Score("x?", nil),
	})
	require.ErrorContains(t, err, "1–10")

	_, err = c.SystemOne(ctx, "s", map[string]Question{
		"ok": Noul("x?"),
	}, WithAssets(ImageFromBytes("r", "gif", []byte{1})))
	require.ErrorContains(t, err, "format")
}

func TestSystemOneRetries429ThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]any{"detail": "slow down"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "jev-1.14.0",
			"answers": map[string]any{"b": map[string]any{"type": "noul", "noul": 0.2}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
	defer srv.Close()

	c := testClient(t, srv)
	resp, err := c.SystemOne(context.Background(), "s", map[string]Question{"b": Noul("x?")})
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load())
	require.InDelta(t, 0.2, resp.Nouls["b"].Noul, 1e-9)
}

func TestSystemOneNoRetryOn401(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set(RequestIDHeader, "req-auth")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"detail": "bad key"})
	}))
	defer srv.Close()

	c := testClient(t, srv)
	_, err := c.SystemOne(context.Background(), "s", map[string]Question{"b": Noul("x?")})
	require.Error(t, err)
	var apiErr *APIError
	require.True(t, errors.As(err, &apiErr))
	require.True(t, apiErr.IsAuth())
	require.Equal(t, 401, apiErr.Status)
	require.Equal(t, "req-auth", apiErr.RequestID)
	require.Equal(t, "bad key", apiErr.Detail())
	require.Equal(t, int32(1), calls.Load())
}

func TestSystemOne422Detail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"detail": []any{map[string]any{
				"loc": []any{"body", "questions", "x"},
				"msg": "Field required", "type": "missing",
			}},
		})
	}))
	defer srv.Close()

	c := testClient(t, srv)
	_, err := c.SystemOne(context.Background(), "s", map[string]Question{"x": Noul("y?")})
	var apiErr *APIError
	require.True(t, errors.As(err, &apiErr))
	require.True(t, apiErr.IsUnprocessable())
	require.Contains(t, apiErr.Detail(), "Field required")
}

func TestModelsList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/models", r.URL.Path)
		require.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"models": []any{map[string]any{
				"name": "jev-latest", "description": "General-purpose system one model.",
				"release_date": "2026-09-15",
			}},
		})
	}))
	defer srv.Close()

	c := testClient(t, srv)
	list, err := c.Models.List(context.Background())
	require.NoError(t, err)
	require.Len(t, list.Models, 1)
	require.Equal(t, "jev-latest", list.Models[0].Name)
	require.Equal(t, "2026-09-15", list.Models[0].ReleaseDate)
}

func TestCallModelOverride(t *testing.T) {
	var gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		gotModel, _ = body["model"].(string)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   gotModel,
			"answers": map[string]any{"b": map[string]any{"type": "noul", "noul": 0.5}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
	defer srv.Close()

	c := testClient(t, srv, WithModel("jev-latest"))
	_, err := c.SystemOne(context.Background(), "s", map[string]Question{"b": Noul("x?")},
		WithCallModel("jev-1.14.0"))
	require.NoError(t, err)
	require.Equal(t, "jev-1.14.0", gotModel)
}

func TestRetryDisabled(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"detail": "down"})
	}))
	defer srv.Close()

	c := testClient(t, srv, WithRetry(&RetryPolicy{
		MaxRetries: 0, Timeout: 5 * time.Second,
		HTTPStatuses: map[int]bool{503: true},
	}))
	_, err := c.SystemOne(context.Background(), "s", map[string]Question{"b": Noul("x?")})
	require.Error(t, err)
	require.Equal(t, int32(1), calls.Load())
}
