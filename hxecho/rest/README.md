# rest

Resource-centric handler abstraction for Echo, with HTMX policy
applied as framework code. Handlers return components or coded errors
and never touch the response; the framework owns fragment-vs-page,
redirect duality, error shapes, and SSE framing.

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
    Streams: []rest.Stream{appsEvents},
}

app := rest.App{Layout: shell, Resources: []rest.Resource{apps}}
if err := app.Register(e); err != nil {
    log.Fatal(err) // duplicate route: fix the declaration
}
```

## Handlers

```go
func publishApp(c *echo.Context) (templ.Component, error) {
    if err := doPublish(c); err != nil {
        return nil, rest.E(http.StatusForbidden, "plan does not allow publishing")
    }
    return rest.RedirectTo("/apps?view=cards"), nil // plain→303, HTMX→HX-Redirect
}
```

One signature — `func(c *echo.Context) (templ.Component, error)` —
for representations, mutations, and stream resolvers. Return
`rest.SwapWith(comp)`, `rest.RedirectTo(url)`, or `rest.Hold()` from a
mutation to command the wire instead of rendering: `Hold` stays put
(204 plain, empty 200 HTMX), `RedirectTo` navigates (`HX-Redirect`
for HTMX, 303 otherwise).

## Layout and errors

`Layout` takes the request — `func(c *echo.Context, body
templ.Component) templ.Component` — so shells read per-request state
(the user, the active path). It runs for direct visits only; HTMX
swaps receive the bare fragment. Nil means no shell.

Handlers report failures as `rest.E(code, msg)` and the App maps
them: 402 → login redirect (with `?next=`), 4xx → inline
`role=alert` fragment, 5xx → empty body plus a toast trigger, details
kept server-side.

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

`Watch` adapts stores to subscriptions at the call site (rest never
imports a datastore); `Resolve` computes frames on demand. Replay
converges late joiners, Tick debounces bursts, identical frames dedup,
render errors skip the frame without killing the connection.

## Rules

- Sub-paths are always relative: a leading `/` is stripped, `""`
  means the resource path. No absolute override — off-prefix
  endpoints are their own `Resource`.
- No catch-all: unmatched paths stay app-owned (branding differs per
  host). The escape hatch is raw Echo after `Register`, plus
  `Render` for non-resource routes (marketing pages, logout).
- Bytes are not representations: serve them from a nil-`Layout` App
  or raw Echo, or the shell corrupts them.
- Dump `App.Routes()` in tests and deploy checks to audit the final
  method+path table. `Register` pre-flights it: a duplicate
  method+path returns an error and registers nothing.
