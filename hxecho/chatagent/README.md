# chatagent

Server-rendered `<chat-thread>` widget as one `hxecho` application —
same `Register(e)` seam, no special mounting. It composes `rest`
internally; `agui` connects the agent server app to the client.

## Mount

```go
h := chatagent.New(backend, chatagent.Options{
    Path:   "/chat/:thread",
    Layout: shell, // func(c *echo.Context, body templ.Component) templ.Component
})
if err := h.Register(e); err != nil {
    log.Fatal(err) // duplicate route: fix the declaration
}

// <head>{ h.Head() }</head>  — asset includes, once per page
// <body>{ h.Tag("abc", chatagent.WithTheme("comic")) }</body>
```

No backend yet? `NewDemoAgui` simulates one — five canned scripts picked
at random (streaming text, tool call, reasoning, failure), in-memory
only — so `New(NewDemoAgui(), …)` plus `Register` is a working chat to
click through:

```go
h := chatagent.New(chatagent.NewDemoAgui(), chatagent.Options{Path: "/chat/:thread"})
h.Register(e)
```

## Routes

With the default `Path: "/chat/:thread"`, `Register` adds:

| Method | Path | What |
|---|---|---|
| GET | `/chat/:thread?view=thread` | thread fragment (`EmbedOnly`: 404s direct visits; the page embeds it via `Tag`) |
| POST | `/chat/:thread/messages` | composer post; validates `text`, enqueues via `SendInput`, returns `Hold` (empty body — the stream pushes truth) |
| GET | `/chat/:thread/stream` | SSE live regions (`Replay` on connect, Tick debounce, identical-frame dedup, closes at the run terminal) |
| GET | `/hxchat/element.js` | widget element script (immutable cache) |
| GET | `/hxchat/element.css` | widget stylesheet (immutable cache) |

Set `Options.Path` to move the widget resource (params included,
e.g. `"/apps/:id/revisions/:rid"` — `Tag` must render on a page
served from that path so the relative refs resolve). Unknown asset
names 404.

`Register` mounts the widget resource (thread view, messages mutation,
Replay stream) on a `rest.App` carrying `Options.Layout`, and the
asset sibling (`element.js`, `element.css`) on a layout-less App
beside it — assets serve bytes, and layouts wrap direct visits in
HTML, which corrupts scripts. Prefer `Register`; use `Resource()`
directly only when composing the widget into a larger `App` (one page
route over the widget resource, as the sandbox demo does).

## The Agui interface

The widget talks to exactly one thing — an `Agui`, the agent server app
behind it, spoken entirely in `agui` protocol types. The widget owns
HTTP, folding, and frames; the `Agui` owns persistence, execution, and
fan-out:

```go
type Agui interface {
    SendInput(ctx context.Context, in agui.RunInput) error
    Transcript(threadID string) []agui.Event
    Stream(ctx context.Context, threadID string) (<-chan agui.Event, error)
}
```

**`SendInput`** enqueues one run and must return quickly — the composer
POST forwards the run input and returns `Hold` immediately, and the
stream carries the outcome. Execution is async: the implementation opens
the run, appends the user turn, runs to a terminal event (`RUN_FINISHED`
or `RUN_ERROR`), and appends everything to the log. Every run ends
terminal; a run left open keeps the composer's lock (and its stream)
forever.

**`Transcript`** returns the thread's entire event log, oldest first. The
widget folds it for thread views, pre-JS-paint HTML, and replays — never
cached, re-read on every render — so the log is the single source of
truth for everything visible.

**`Stream`** yields the log snapshot first, then realtime updates, closing
at the run terminal (or when `ctx` ends on disconnect). Snapshot-first is
load-bearing: a fresh connection converges without waiting for the next
event, and no event falls between subscribing and reading. The widget
re-folds on every streamed event; identical frames are deduped, so quiet
threads cost nothing.

## Slots

Each region renders through a `Render*` slot defaulting to its
`Default*View`. Unset means stock; set means decorate — call the
Default inside yours and wrap it:

```go
RenderComposer: func(m chatagent.Mount, locked bool) templ.Component {
    if !currentUser.HasAIAccess() {
        return paywallNudge(m)
    }
    return chatagent.DefaultComposerView(m, locked)
},
```

## Widget contract

Attributes: `thread` (stable conversation), `prefix` (region scope,
defaults to the sanitized thread ID), `theme` (CSS hook), `src`
(`?view=thread`), `stream` (`{thread}/stream`), `post`
(`{thread}/messages`). URLs are relative: render `Tag` on the page
served from `Options.Path` so the thread segment re-anchors them.

Regions `{prefix}-messages`, `-composer`, `-status`, `-error` are
rewritten per instance to `{prefix}-{ns}-{region}` on connect, so two
mounts on one page never swap each other; the element reports its own
prefix back as `?prefix=`.

Wire: HTML frames over SSE (Replay on connect, Tick debounce,
identical-frame dedup, Terminal close after the run's terminal
frame). The composer POST returns `Hold` with an empty body — the
stream pushes truth. `element.css` exposes `--hxchat-*` vars plus a
`data-theme="comic"` palette; override with vars or plain selectors
(light DOM, no shadow boundary).
