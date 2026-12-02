# hxecho

A collection of pluggable Echo applications sharing one seam:

```go
type Application interface {
    Register(e *echo.Echo) error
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

`Register` returns an error instead of registering anything when two
routes claim the same method+path — on the Echo instance or twice in
one App — because Echo would otherwise overwrite silently (last wins).

## Apps

| Package | What it is |
|---|---|
| `rest` | Resource-centric handler abstraction: one URL, N `?view` representations, mutations (`SwapWith` / `RedirectTo` / `Hold`), and SSE streams with `Resolve` + debounce + terminal redirect. Layout, errors, and framing applied as framework policy; `Layout` takes the request so shells read per-request state. |
| `chatagent` | Server-rendered `<chat-thread>` widget speaking `agui`: `SendInput` / `Transcript` / `Stream`. Same `Register(e)` seam, `Tag`/`Head` for mounting, `NewDemoAgui` for click-through trials with no backend. Composes `rest` internally. |

Each package README covers its own mounting, routes, and wire
shapes — this file is only the map. Shared rules: sub-paths are
always relative, unmatched paths stay app-owned (no framework
catch-all), bytes skip layouts, `Register` refuses duplicate routes
instead of shadowing them, and every app dumps its route table for
tests to audit.

## Trying it

Each app ships a runnable tour under its `example/` dir:

```bash
go run ./hxecho/rest/example/serve -seed full
go run ./hxecho/chatagent/example/serve
```

Open the printed URL and click through. The wiring tests boot the
same mounts, so demos and gates cannot drift apart.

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
