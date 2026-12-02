# sandbox

sandbox runs an isolated, controllable server for exactly one
`rest.App`: your real app booted in-process on a throwaway port with
throwaway data, so end-to-end tests exercise the actual `rest.App`
in isolation instead of mocks of it. State is programmable — named
seeds set it up, the control plane switches it mid-run — letting each
test put the app in the exact state it needs, drive the real stack,
and assert on what changed.

One run: **boot** the app in-process on a random localhost port
(no real database touched, no DNS needed) → **seed** a named starting
state (`"published"`, `"empty"`), switchable mid-test over HTTP →
**drive** it like a user (pages, forms, webhooks) plus scriptable fake
services (billing, auth) for the outside world → **close** wipes
everything; the next run starts clean.

If `httptest` gives you one request against one handler, sandbox gives
you the whole running server plus a fresh world per test. The app it
boots is always a `rest.App` — resources, mutations, and streams with
HTMX policy — registered on the harness Echo instance; anything else
rides along via `Mount.Extra`.

The point is a **stateful** app under test control: the harness owns
the app's state from the outside through the control plane — reseed
the data (`PUT /_control/state`), script the fakes (`PUT/POST
/_control/world`), read the state back (`GET /_control/state`) — so
every test sets up its world, drives the real stack, and asserts on
what changed, without touching internals. This matters doubly for
HTMX apps: fragment-vs-page, swaps, redirects, and streams all hinge
on request kind and headers, which no unit test can exercise — the
only way to ensure the behavior is to actually run it.

## Quickstart: boot it, hit it

The fastest way to feel it is the notes demo — a real `rest.App`
with views, mutations, and a stream, behind the harness:

```bash
go run ./hxecho/rest/example/serve -seed full
# prints http://127.0.0.1:PORT
```

Hit it while it runs (replace PORT):

```bash
curl http://127.0.0.1:PORT/notes                     # full page, shell + list
curl -H 'HX-Request: true' 'http://127.0.0.1:PORT/notes?view=cards'
curl -X POST -d 'text=from curl' http://127.0.0.1:PORT/notes/add
curl -N http://127.0.0.1:PORT/notes/events           # SSE: clock + count frames
curl -X POST http://127.0.0.1:PORT/_control/state -d '{"scenario":"empty"}'  # wipe + reseed
```

`Ctrl-C` stops it and removes every trace (throwaway dirs, no residue).
In tests the same shape is `sandbox.Start(...)` + `env.WebClient()` +
`env.Seed(...)` + `env.Close()` — the `Mount` section below.

## Starting a run: your App, served

The common case: your `rest.App` value already exists — built inline
in the test or by a helper — and you want it served with a starting
state:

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

What each piece is, and whether you need it:

- **`Static`** — the Source for "here it is, serve it." Use it when
  the mount is fully known up front: no shared stores to create, no
  wiring to derive. (The alternative is `Dynamic`, below.)
- **`Mount.App`** — your `rest.App`. Always required: this is the
  thing being tested.
- **`Mount.Host`** — only if your app dispatches on `Host`
  (subdomain routing) or you fire webhooks at it. It names the host
  the app would see in production; skip it otherwise.
- **`Mount.Extra`** — raw Echo routes beside the resources (extra
  methods, file serving). Skip it unless a URL can't be a resource.
- **`Seeds`** — named starting states, one func per scenario
  (`"published"`, `"empty"`). Write them as plain setup code;
  switch anytime with `env.Seed(name)` or `PUT /_control/state`.
- **`Describe`** — what `GET /_control/state` returns so tests can
  assert on the world. Nil renders null; skip it if seeds are
  self-evident.
- **`WithDefault`** — which seed boots the run. Omit it for a
  wipe-only empty start, then `Seed` explicitly per test.

`Close` shuts everything down and removes the throwaway dirs — no
residue between runs.

## Dynamic: built from shared state

Reach for this when handlers **and** seeds must close over the same
store instances, and those stores must live in the throwaway dirs. If
you build the stores yourself outside `Start`, they'd live on your
disk, not the harness's — reseeds couldn't wipe them and parallel
runs would collide. `Dynamic` inverts it: you open the state inside
the harness dirs, then build the mount from it:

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

Lifetime rules that make it hermetic:

- `Open` runs once. The handle stays stable across every reseed, so
  runner subscriptions and handler captures never get swapped out
  from under the running mount.
- Reseed never reopens: it wipes the buckets (plus `External.Reset`)
  and reruns the seed func on the same stores.
- `Close` closes the handle once and removes the root.

Rule of thumb: mount fully known up front → `Static`; handlers and
seeds must share live stores in harness dirs → `Dynamic`.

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
