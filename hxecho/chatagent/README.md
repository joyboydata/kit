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

## Seam

One backend, three agui-native calls:

| Call | Contract |
|---|---|
| `SendInput(ctx, in agui.RunInput)` | enqueue one run for async execution |
| `Transcript(threadID)` | entire event log, oldest first |
| `Stream(ctx, threadID)` | snapshot first, then realtime updates |

The backend owns persistence, execution, and fan-out; the widget owns
HTTP, folding, and frames. The composer POST forwards a run input and
returns `Hold`; the thread view folds the transcript; a stream bridge
re-folds on every streamed event.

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
