# hxecho

A collection of pluggable Echo applications sharing one seam:

```go
type Application interface {
    Register(e *echo.Echo)
}
```

The host composes apps without knowing their internals:

```go
e := echo.New()
for _, a := range []hxecho.Application{dashboard, chat} {
    if err := a.Register(e); err != nil {
        log.Fatal(err) // duplicate route: fix the declaration
    }
}
```

## Apps

| Package | What it is |
|---|---|
| `rest` | Resource-centric handler abstraction: one URL, N `?view` representations, mutations (`SwapWith` / `RedirectTo` / `Hold`), and SSE streams with `Resolve` + debounce + terminal redirect. Layout, errors, and framing applied as framework policy; `Layout` takes the request so shells read per-request state. |
| `chatagent` | Server-rendered `<chat-thread>` widget. `New(backend, opts)` → `Register(e)` (same seam) + `Tag`/`Head`. Composes `rest` internally; `agui` connects the agent server app to the client. |

Shared rules: sub-paths are always relative, unmatched paths stay
app-owned (no framework catch-all), bytes skip layouts, and every app
dumps its route table for tests to audit.

## Mounting chatagent

```go
h := chatagent.New(backend, chatagent.Options{
    Path:   "/chat/:thread",
    Layout: shell, // func(c *echo.Context, body templ.Component) templ.Component
})
if err := h.Register(e); err != nil {
    log.Fatal(err)
}

// <head>{ h.Head() }</head>
// <body>{ h.Tag("abc", chatagent.WithTheme("comic")) }</body>
```

## Developing

```bash
go build ./...
go test ./...
```

`templ` components need regeneration after `.templ` edits:

```bash
go generate ./...
```

Package docs (`doc.go` in each package) are the reference; this file
is the map.
