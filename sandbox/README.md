# sandbox

Boots your real app, inside your test, on a throwaway port with
throwaway data — so end-to-end tests exercise the actual server
instead of mocks of it.

One run: **boot** the app in-process on a random localhost port
(no real database touched, no DNS needed) → **seed** a named starting
state (`"published"`, `"empty"`), switchable mid-test over HTTP →
**drive** it like a user (pages, forms, webhooks) plus scriptable fake
services (billing, auth) for the outside world → **close** wipes
everything; the next run starts clean.

If `httptest` gives you one request against one handler, sandbox gives
you the whole running server plus a fresh world per test.

## Mount

```go
env, err := sandbox.Start(sandbox.Static{
    Mount: sandbox.Mount{App: app},
    Seeds: map[string]func(ctx context.Context) error{
        "published": seedPublished,
    },
    Describe: currentState,
}, sandbox.WithDefault("published"))
if err != nil {
    t.Fatal(err)
}
defer env.Close()

client := env.WebClient() // cookie jar, no DNS needed
_ = env.Seed("published") // wipe + reseed over HTTP
```

`Start` makes throwaway `Dirs`, opens the `Source`, resolves the
`Built` mount, registers it on one Echo instance, applies the default
seed, and serves on an ephemeral port. `Close` shuts everything down
and removes the root.

Two sources cover two flows:

| Source | Flow |
|---|---|
| `Static` | pure flow: mount, seeds, and describe are fixed values |
| `Dynamic` | build flow: `Open` creates shared state (stores), `Build` derives the mount and seeds closing over it |

Open owns the handle lifetime: it opens once and closes once on
`Close` — never across reseed — so runner subscriptions and handler
captures stay stable. Reseed hermeticity comes from wiping the buckets
plus `External.Reset`, not from reopening.

## Dynamic construction

When handlers and seeds must share store instances that live in the
throwaway dirs, the mount can't be a fixed value — it has to be
derived from opened state:

```go
env, err := sandbox.Start(sandbox.Dynamic{
    Open: func(d sandbox.Dirs) (io.Closer, error) {
        return openStores(d.Data) // e.g. bbolt at d.Data/app.db
    },
    Build: func(d sandbox.Dirs, h io.Closer) (sandbox.Built, error) {
        st := h.(*stores)
        return sandbox.Built{
            Mount: sandbox.Mount{
                App: rest.App{Resources: []rest.Resource{notesResource(st)}},
            },
            Seeds: map[string]func(ctx context.Context) error{
                // seeds mutate the SAME stores the handlers read —
                // no reopen, no second instance to drift apart
                "full":  func(ctx context.Context) error { return st.seedFull(ctx) },
                "empty": func(ctx context.Context) error { return st.reset() },
            },
            Describe: func() any {
                return map[string]int{"notes": st.count()}
            },
        }, nil
    },
}, sandbox.WithDefault("full"))
```

Rule of thumb: mount fully known up front → `Static`; handlers and
seeds must close over the same live stores → `Dynamic`.

## One port, one shape

The app, the state resource, and the world resource share a single
localhost port. There is no second mux and no subdomain routing;
`FakeBase` aliases `BaseURL` for callers that still drive fakes over
HTTP. `WebClient` dials `127.0.0.1` for any hostname while preserving
`Host`, so tests skip DNS while the real stack still runs.

Domain trap: apps that dispatch on `Host` (subdomain routers) serve
the wrong shape on a bare `127.0.0.1` URL. A webhook fire must dial
the mount address yet set `req.Host` explicitly to the app-facing
host. `Mount.Host` names the host the app would see in production; an
explicit per-fire host wins, the mount host is the fallback.

## Control plane

| Method | Path | What |
|---|---|---|
| `GET` | `/_control/state` | `Describe()` snapshot (nil renders null) |
| `PUT` | `/_control/state` | `{"scenario": "x"}` — wipe + reseed + reset |
| `POST` | `/_control/seed` | compat alias for the above |
| `GET` | `/_control/scenarios` | seed names |
| `GET` | `/_control/world` | every external's `State()` |
| `GET` / `PUT` | `/_control/world/:name` | one external's state / `Set` it |
| `POST` | `/_control/world/:name/fire` | `Fire(host)` — dials the mount with `req.Host` set |

`Env.Seed` drives the wipe+reseed over HTTP like any out-of-process
driver would — tests never touch internals to change state.

## Fakes and behavior

Fakes are in-process `External` services behind the world resource:

```go
type External interface {
    Name() string
    State() any
    Set(state map[string]any) error
    Fire(host string) error
    Reset()
}
```

`State` reports for `GET`, `Set` applies a `PUT` body, `Fire` dials the
app with `req.Host` set to the given host (never the dial address),
`Reset` restores defaults so reseed wipes under running services.

Behavior control rule: app pages plus action endpoints go through
`Mount.Extra` — the raw-handler escape hatch beside `Resources`,
running on the same Echo instance (extra methods, `e.Any` file
serving, host-dispatched subdomains). A behavior neither `Extra` nor
`External` can express is a deliberate contract gap: add the minimal
slot and say so loudly.

## Identity

One fixture identity per run. Reseed swaps the identity through seeds
the way fixtures do; a fresh harness is a cheap full reset. There is
no `As` scoping: the stores are shared in-process, so a scoped handle
would fake an isolation the harness does not enforce.
