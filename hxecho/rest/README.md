# rest

Resource-centric handler abstraction for Echo, with HTMX policy
applied as framework code. Handlers return components or coded errors
and never touch the response; the framework owns fragment-vs-page,
redirect duality, error shapes, and SSE framing.

## Mount

```go
app := rest.App{Layout: shell, Resources: []rest.Resource{apps}}
if err := app.Register(e); err != nil {
    log.Fatal(err) // duplicate route: fix the declaration
}
```

`Register` is the same seam as every `hxecho` application. It
pre-flights: Echo overwrites duplicate routes silently (last wins), so
a duplicate method+path — on the Echo instance or twice in the App —
returns an error and registers nothing.

## Shape

One URL declares everything it serves:

```go
var apps = rest.Resource{
    Path: "/apps",
    Representations: []rest.Representation{
        {Name: "", Handler: listApps},          // GET /apps
        {Name: "cards", Handler: cardsApps},    // GET /apps?view=cards
        {Name: "dialog", EmbedOnly: true, Handler: appDialog},
    },
    Mutations: []rest.Mutation{
        {Path: "publish", Handler: publishApp}, // POST /apps/publish
    },
    Streams: []rest.Stream{appsEvents}, // GET /apps/events
}
```

What each declaration registers:

| Declaration | Route | Serves |
|---|---|---|
| `Representation{Name: ""}` | `GET {Path}` | default view (direct visit or `GET {Path}`) |
| `Representation{Name: "cards"}` | `GET {Path}?view=cards` | named view; unknown `?view` 404s |
| `Representation{EmbedOnly: true}` | same `GET` | fragment only; direct visits 404 |
| `Mutation{Path: "publish"}` | `POST {Path}/publish` | write endpoint (method defaults to POST) |
| `Stream{Path: "events"}` | `GET {Path}/events` | SSE live regions |

Sub-paths are always relative: a leading `/` is stripped, `""` means
the resource path. No absolute override — off-prefix endpoints are
their own `Resource`.

## Fragment vs page

One URL serves two shapes, and the framework picks by request kind:

- **Page** — a complete HTML document (`<html>`, head, shell, body).
  Served on direct visits: address-bar navigation, link clicks,
  refresh. The `Layout` wraps the body.
- **Fragment** — a bare HTML snippet: no `<html>`, no head, no shell.
  Served on HTMX requests (anything carrying `HX-Request: true`).
  htmx swaps it into the live DOM without reloading the page.

```html
<button hx-get="/apps?view=cards"
        hx-target="#app-list"
        hx-swap="innerHTML">
  Cards
</button>
<div id="app-list"><!-- cards land here --></div>
```

- Paste `/apps?view=cards` into the address bar (or refresh it): the
  browser sends a plain `GET`, so rest wraps the fragment in `Layout`
  and returns a full page. Every state has a URL that renders whole —
  bookmarks, refresh, and back button keep working.
- Click the button: htmx sends the same `GET` with `HX-Request: true`
  plus `HX-Target: app-list`, so rest returns the bare fragment and
  htmx swaps it into `#app-list`. The rest of the page never moves:
  no reload, no scroll reset, no client-side templating.

That is the whole trick: authors write one representation, users get
both navigations. Dialogs and drawers go one step further with
`EmbedOnly` — fragment-only by declaration, direct visits 404 — so a
URL that only makes sense inside a page can never render as one.

## Client setup (HTMX)

The server shapes assume this client: htmx plus the SSE extension,
loaded once in the shell head:

```html
<script src="https://unpkg.com/htmx.org@2.0.8/dist/htmx.min.js"></script>
<script src="https://cdn.jsdelivr.net/npm/htmx-ext-sse@2.2.4"></script>
```

Two rules cover every interaction below:

- **2xx swaps; anything else fires `htmx:responseError`.** htmx only
  swaps successful responses into the DOM. The error shapes never
  swap by themselves — the shell listens for them (toast, re-enable
  locked forms) instead of leaving the page stuck.
- **`HX-Redirect` and `HX-Trigger` are automatic.** htmx navigates on
  `HX-Redirect` and fires `HX-Trigger` payloads as client events
  with no extra code — the shell just needs a listener that turns
  the toast event into a visible toast.

```html
<body>
  <div id="toast-container"></div>
  <script>
    document.body.addEventListener('htmx:responseError', function (evt) {
      showToast('Something failed. Try again.', 'error');
      evt.detail.elt.closest('form')?.querySelectorAll('textarea,button')
        .forEach(function (el) { el.disabled = false; });
    });
  </script>
</body>
```

### Fragments: point and swap

```html
<a href="/store/abc/landing"
   hx-get="/store/abc/landing"
   hx-target="#main"
   hx-push-url="true">Landing Pages</a>
```

`hx-get` fetches the fragment, `hx-target` names the element it
replaces (`innerHTML` by default; `hx-swap="outerHTML"` replaces
the element itself, `"delete"` removes it on a `Hold`).
`hx-push-url` keeps the address bar honest, so refresh and back
button land on the full page. Without it the URL goes stale while
the content moves on.

### Mutations: post a form, get back a command

```html
<form hx-post="/apps/123/publish" hx-target="#app-status">
  <button>Publish</button>
</form>
```

The handler returns `SwapWith` (fragment swaps into `#app-status`),
`RedirectTo` (htmx navigates via `HX-Redirect`), or `Hold` (empty
response — nothing swaps, which is the point: for deletes pair it
with `hx-swap="delete"` so the row removes itself). The POST
carries no redirect logic; the command decides per client kind.

### Streams: connect once, name the regions

```html
<nav hx-ext="sse" sse-connect="/status/stream">
  <span id="nav-status" sse-swap="status"></span>
  <ul id="nav-build-list" sse-swap="build-list"></ul>
</nav>
```

`sse-connect` opens one stream; each `sse-swap` names the region it
receives. The value must equal the server `Event.Name` — that string
is the entire contract binding a pushed frame to its element. One
stream feeds many regions; `Replay` paints them all on connect, then
only changed frames travel.

### Errors: listen, don't swap

A `402` navigates to login on its own (`HX-Redirect`, with `?next=`
so the composer can re-enable after login). A `5xx` arrives with an
`HX-Trigger` toast payload and an empty body — the shell's toast
listener shows it; there is nothing to swap. A `4xx` fires
`htmx:responseError` with the alert fragment as the response body:
handle it in the listener (toast, unlock the form) rather than
expecting a swap.

## The Handler contract

One signature — `func(c *echo.Context) (templ.Component, error)` —
for representations, mutations, and stream resolvers. Return a
component to render, or a coded error (`rest.E(code, msg)`); a nil
component with a nil error is a framework 500, because
representations always owe the client a body.

Mutations return commands instead of rendering, and the framework
interprets them per client kind:

| Return | Plain request | HTMX request |
|---|---|---|
| `rest.SwapWith(comp)` | renders fragment (layout-wrapped on direct) | renders fragment to swap in |
| `rest.RedirectTo(url)` | `303` to `Location` | empty `200` with `HX-Redirect` (HTMX follows 3xx invisibly — the header navigates) |
| `rest.Hold()` | `204` | empty `200` (the file-delete shape) |
| plain component | renders (layout-wrapped on direct) | renders fragment |

```go
func publishApp(c *echo.Context) (templ.Component, error) {
    if err := doPublish(c); err != nil {
        return nil, rest.E(http.StatusForbidden, "plan does not allow publishing")
    }
    return rest.RedirectTo("/apps?view=cards"), nil
}
```

## Layout and errors

`Layout` takes the request — `func(c *echo.Context, body
templ.Component) templ.Component` — so shells read per-request state
(the user, the active path). It runs for direct visits only; HTMX
swaps receive the bare fragment. Nil means no shell.

Failures are `rest.E(code, msg)`; the App maps them onto the wire:

| Code | HTMX request | Plain request |
|---|---|---|
| `402` | `HX-Redirect` to login with `?next=` | `303` to login with `?next=` |
| `4xx` | inline `role=alert` fragment | layout-wrapped alert page |
| `5xx` | empty body + `HX-Trigger` toast (details stay server-side) | generic message (details stay server-side) |

Router errors (unknown routes, bind failures) flow through the same
policy via `App.HandleError`, so framework 404s need no catch-all to
look right. Unmatched paths are otherwise left to Echo: branding is
app-owned, and a framework page would be wrong-brand for at least one
host. The escape hatch is raw Echo after `Register`, plus `Render`
for non-resource routes (marketing pages, logout).

## Streams

```go
var appsEvents = rest.Stream{
    Path: "events", Replay: true,
    Events: []rest.Event{{
        Name:      "status", // must equal the layout's sse-swap value
        Subscribe: store.WatchApps, // func(c *echo.Context) (<-chan struct{}, func())
        Resolve:   currentFrames,   // func(c *echo.Context) []rest.Fired
    }},
    Terminal: onShutdown, // optional: func(c *echo.Context) (string, bool)
}
```

`Watch` adapts stores to subscriptions at the call site — it receives
the request so apps build per-user subscriptions, and rest never
imports a datastore. `Resolve` computes current frames on demand. The
event `Name` binds the pushed frame to the element that swaps it (the
`htmx-ext-sse` `sse-swap` contract); one subscription can update
several layout slots at once.

`Replay` converges late joiners, `Tick` debounces bursts (80ms
default), identical frames dedup, render errors skip the frame without
killing the connection, and `Terminal` emits a `redirect` frame then
closes. A stream with no events 404s; a missing flusher 500s.

## Trying it

`hxecho/rest/sandbox` is a runnable tour of everything above — a
notes app with named views, an `EmbedOnly` dialog, all three mutation
commands, error shapes, and a two-region stream:

```bash
go run ./hxecho/rest/example/serve -seed full
```

Open the printed URL, click through views, post/delete/publish, break
it with `locked`/`boom`, watch the clock tick. The sandbox test boots
the same mount, so the demo and the gate cannot drift apart.

## Rules

- Sub-paths are always relative — a leading `/` is stripped, `""`
  means the resource path. A leading-/ typo once registered `PATCH
  /:id` at root, so the override class was removed instead of warned
  about.
- No catch-all: unmatched paths stay app-owned. `Render` is the
  escape hatch for routes that are not resources.
- Bytes are not representations: serve them from a nil-`Layout` App
  or raw Echo, or the shell corrupts them.
- Dump `App.Routes()` in tests and deploy checks to audit the final
  method+path table. `Register` pre-flights it: a duplicate
  method+path returns an error and registers nothing.
