# chatagent

Server-rendered `<chat-thread>` widget as one `hxecho` application,
same `Register(e)` seam, no special mounting. It composes `rest`
internally; an `adkruntime` thread backs every conversation.

## Mount

One fixed agent per mount; the user comes from `Options.UserID`, the
thread from the URL:

```go
h := chatagent.New(rt, "support", chatagent.Options{
    Path:   "/chat/:thread",
    Layout: shell,
    UserID: func(c *echo.Context) string { return currentUser(c).ID },
})
```

```go
if err := h.Register(e); err != nil {
    log.Fatal(err) // duplicate route: fix the declaration
}

// <head>{ h.Head() }</head>, asset includes, once per page
// <body>{ h.Tag(c, "abc", chatagent.WithTheme("comic")) }</body>
```

`Tag` takes the page request: thread identity roots at its user, so
pre-JS paint reads the same scoped thread the stream converges on.
Threads auto-vivify on first touch, dispatches race as `ErrBusy` with
the composer locked, and status/lock/terminal come from the thread
`Snapshot`.

Identity is a `scope.Scope` built per request: user from
`Options.UserID`, app from the runtime, agent fixed at construction,
session from the URL — plus whatever `Options.ExtendScope` appends.
Extension segments ride the thread into every run like the frozen
ones, so tools read app addressing (workspace, tenant, …) with
`adkruntime.ScopeFrom`.

## Routes

With the default `Path: "/chat/:thread"`, `Register` adds:

| Method | Path | What |
|---|---|---|
| GET | `/chat/:thread?view=thread` | thread fragment (`EmbedOnly`: 404s direct visits; the page embeds it via `Tag`) |
| POST | `/chat/:thread/messages` | composer post; validates `text`, enqueues via `SendInput`, returns `Hold` (empty body, the POST carries nothing) |
| GET | `/chat/:thread/stream` | SSE live regions (`Replay` on connect, Tick debounce, identical-frame dedup, closes at the run terminal) |
| GET | `/hxchat/element.js` | widget element script (immutable cache) |
| GET | `/hxchat/element.css` | widget stylesheet (immutable cache) |

Set `Options.Path` to move the widget resource (params included,
e.g. `"/apps/:id/revisions/:rid"`. `Tag` must render on a page
served from that path so the relative refs resolve). Unknown asset
names 404.

`Register` mounts the widget resource (thread view, messages mutation,
Replay stream) on a `rest.App` carrying `Options.Layout`, and the
asset sibling (`element.js`, `element.css`) on a layout-less App
beside it. Assets serve bytes, and layouts wrap direct visits in
HTML, which corrupts scripts. Prefer `Register`; use `Resource()`
directly only when composing the widget into a larger `App` (one page
route over the widget resource, as the sandbox demo does).

## The thread backend

The widget talks to exactly one thing: the request's `adkruntime`
thread, resolved from the scope above. The widget owns HTTP, folding,
and frames; the thread owns persistence, execution, and fan-out:

**`SendInput`** dispatches one run and returns at once. The run opens,
the user turn appends, the agent executes to a terminal marker, all in
the background. A second send on an open thread fails fast with
`ErrBusy`, and the composer stays locked while the stream shows the
run.

**`Transcript`** returns the thread's folded messages. The widget
folds them for thread views, pre-JS-paint HTML, and replays: re-read
on every render, never cached, so the messages are the single source
of truth for everything visible.

**`Subscribe`** yields live events, snapshot first then realtime,
closing at the run terminal (or when `ctx` ends on disconnect).
Snapshot-first is load-bearing: a fresh connection converges without
waiting for the next event, and no event falls between subscribing
and reading. The widget re-folds on every streamed event; identical
frames are deduped, so quiet threads cost nothing.

**`Snapshot`** folds liveness in one read: `Generating` locks the
composer, a terminal `error` outcome renders the error region with
retry, anything else is idle.

## Slots

Each region renders through a `Render*` slot defaulting to its
`Default*View`. Unset means stock; set means decorate: call the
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
frame). The composer POST returns `Hold` with an empty body, and the
stream pushes truth. `element.css` exposes `--hxchat-*` vars plus a
`data-theme="comic"` palette; override with vars or plain selectors
(light DOM, no shadow boundary).
