# Scalev

Stdlib-only Go client for the [Scalev v3 API](https://dev.scalev.com/reference/llms.txt).
Covers the `/v3` namespace: machine business APIs, OAuth install flows, and
the public storefront / page-runtime surfaces. No app glue — Apliq is a
consumer of this package, never its driver.

Source of truth: [api-openapi](https://github.com/scalevcom/api-openapi),
[llms.txt](https://dev.scalev.com/llms.txt),
[llms-full](https://dev.scalev.com/reference/llms.txt).

## Auth

Scalev has four credential families. The client holds one credential per
instance (jev-style) — multi-tenant fan-out lives in the caller, not here.

| Family | Credential | Where | Use |
|---|---|---|---|
| Business API key | `sk_...` full-access / `rk_...` scoped | `Authorization: Bearer` | trusted backend, single business |
| OAuth installation | access (1h) + refresh (30d) | `Authorization: Bearer` + `?b_uid=` | platform app, N businesses |
| Storefront / page public | `X-Scalev-Storefront-Api-Key` / `X-Scalev-Page-Api-Key` | header per route | browser storefront / landing runtime |
| Customer / intent | customer JWT, `X-Scalev-Guest-Token`, `cit_` write / `cip_` read | header or token field | shopper + recovery flows |

OAuth is Authorization Code + PKCE (`S256` only). Frontend authorize
`https://app.scalev.com/oauth/authorize`, machine endpoints under
`https://api.scalev.com/v3/oauth/*`: `register`, `token` (code exchange +
refresh), `introspect`, `revoke`, `installation/status`,
`installation/launch-token/exchange`, `scopes`, `applications/me`,
`.well-known/oauth-authorization-server`. Code TTL 10min single-use.
Business-scoped calls select one business via `b_uid=<unique_id>`
(`GET /v3/me` lists `connected_businesses[]`); omit only when the token has
exactly one. Billing reserves/charges accept the installed-app OAuth token
only — business keys and JWTs are rejected there.

Guides: [API-key auth](https://dev.scalev.com/docs/authentication-with-api-key.md),
[OAuth](https://dev.scalev.com/docs/authorization-with-o-auth.md).

## Quick start

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/joyboydata/kit/clients/scalev"
)

func main() {
    // Reads SCALEV_API_KEY, SCALEV_BASE_URL. Fails closed on missing key.
    client, err := scalev.New()
    if err != nil {
        log.Fatal(err)
    }

    me, err := client.Identity.Me(context.Background())
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(me.AuthMethod, len(me.ConnectedBusinesses))
}
```

OAuth (platform app, one instance per installation token):

```go
oauth, err := scalev.New(
    scalev.WithOAuthToken("ACCESS_TOKEN"),
    scalev.WithBusinessUID("ABC123"), // from /v3/me when multi-business
)
```

## Layout

One package, services per domain — same split as `jev`
(`doc/client/error/retry` + domain files + `client_test.go`):

```text
clients/scalev/
  doc.go        // package doc + spec links
  client.go     // New, Client, Option, service wiring
  error.go      // *APIError, *ConnectionError, *TimeoutError
  retry.go      // RetryPolicy (clone of jev defaults)
  oauth.go      // register/token/refresh/introspect/revoke/installation
  identity.go   // GET /v3/me
  stores.go     // simplified stores, products, bundles
  orders.go     // list/get/create/update + bulk/AWB/receipts
  checkout.go   // intents (contactable + page runtime cit_/cip_)
  storefront.go // public catalog/cart/checkout (X-Scalev-Storefront-Api-Key)
  pages.go      // landing pages + runtime (X-Scalev-Page-Api-Key)
```

Each service takes `ctx context.Context` first and decodes the
envelope-tolerant shape (`{data:[...]}` or bare array). Scalev is SoT —
responses are read-only projections, never persisted by this package.

## Configuration

| Env | Option | Default |
|---|---|---|
| `SCALEV_API_KEY` (key auth) | `WithAPIKey` | — (required for key auth) |
| `SCALEV_BASE_URL` | `WithBaseURL` | `https://api.scalev.com` |
| `SCALEV_BUSINESS_UID` | `WithBusinessUID` | — (required when token spans N businesses) |
| `SCALEV_OAUTH_TOKEN` | `WithOAuthToken` | — (alternative to API key) |

- `WithAPIKey` / `WithOAuthToken` are mutually exclusive; an explicitly
  empty key fails in `New` instead of falling back to env.
- `WithBaseURL` points at another root implementing the v3 spec
  (tests point it at `httptest`).
- `WithHTTPClient` swaps the transport (`http.DefaultClient` otherwise);
  the client never mutates it.
- `WithHeaders` sets defaults sent on every request.
- `WithRetry` sets the default policy (nil keeps the default).

`ctx` carries deadline/cancel on every call; `RetryPolicy.Timeout` is the
per-attempt timeout applied on top via a child context.

## Errors

```go
_, err := client.Stores.Simplified(ctx)
if err != nil {
    var apiErr *scalev.APIError
    if errors.As(err, &apiErr) {
        fmt.Println(apiErr.Status, apiErr.RequestID, apiErr.Detail())
        if apiErr.IsAuth() { /* 401: rotate key / re-install app */ }
        if apiErr.IsForbidden() { /* 403: revoked business or wrong b_uid */ }
    }
}
```

- `*scalev.APIError`: `Status`, `Body`, `Headers`, `Endpoint`, `RequestID`
  (`X-Request-Id` family). `Detail()` extracts the server explanation.
  Predicates: `IsBadRequest` (400), `IsAuth` (401), `IsForbidden` (403),
  `IsUnprocessable` (422), `IsRateLimit` (429, `RetryAfter()` parses
  `Retry-After`), `IsServer` (5xx).
- `*scalev.ConnectionError` / `*scalev.TimeoutError`: transport-level.
- Client-side validation (bad key shape, missing `b_uid` on multi-business
  token, bad PKCE args) returns plain `fmt.Errorf` before any HTTP call.

Rate limiting is per API key or per OAuth installation for machine routes,
per IP for browser public routes. `429` bodies may be plain text.

## Retries

Same defaults as `jev`: 2 retries, 0.5s→5s exponential backoff with 25%
jitter, retrying 408/429/5xx + connection/timeout errors, honoring
`Retry-After`, 30s per-attempt timeout. Override per client
(`WithRetry`) or per call (`WithRetryPolicy`).

## Resource map (spec, not Apliq)

Port in this order as sellers need them; each addition ships with an
`httptest` golden in `client_test.go`:

- Identity + OAuth (`/me`, `/oauth/*`) — token model first, everything else keys off it
- Stores + catalog (`/stores/simplified`, `/stores/{id}/products|bundles`)
- Orders (`order:list/read/create/update`, tags, UTMs, payments, shipment, AWB, chat/email history)
- Checkout intents (contactable `checkout_intent:*` + page runtime `cit_/cip_` + follow-up email + prefill)
- Storefront public (items, categories, variants, cart, checkout, shipping, summary, conversion events)
- Landing pages + runtime (CRUD, displays, public view, location/discount/shipping/summary/order)
- Web analytics, customer privacy, business users, shipping, billing reservations/charges/ledger

## Non-goals

Apliq concerns stay in Apliq: AES-GCM sealing of `rk_/sk_` into
`UserStore.ScalevTokenRef` (`APLIQ_SCALEV_KEY`), onboarding UX
(`PendingConnects`), sandbox fakes, and any multi-tenant key fan-out.
This package holds one credential and speaks HTTP.
