# clients

Typed HTTP clients for third-party AI APIs, stdlib-only.

Each child package owns one vendor API and mirrors its OpenAPI shapes
in plain Go types. No shared base client — `net/http` + `encoding/json`
is the only transport, so every package stays independently versionable.

| Package | Vendor | Endpoint |
|---|---|---|
| `jev` | TypeSafe Jev (System One) | `POST /v1/systemone`, `GET /v1/models` |
| `scalev` | Scalev v3 (stores, catalog, identity, OAuth) | `GET /v3/stores/simplified`, `GET /v3/me`, `POST /v3/oauth/*` |

Conventions every client follows:

- `New(...Option)` reads `*_API_KEY` / `*_BASE_URL` env as fallback, fails closed on missing key.
- Every call takes `ctx context.Context` first for timeout/cancel.
- Errors are typed `*APIError` (status + body + request ID), inspectable with `errors.As`.
- Retries with backoff + `Retry-After` are on by default, overridable per call.
