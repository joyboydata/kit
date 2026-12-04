// Package chatagent mounts the frozen chat protocol as a server-rendered
// widget: one <chat-thread> tag client-side, one Register(e) server-side.
// It is one hxecho application among others (same seam, no special
// mounting), composing rest internally while an adkruntime Thread backs
// every conversation.
//
// # The runtime backend
//
// The widget talks to exactly one thing: an adkruntime Thread, resolved
// per request from a scope.Scope the widget builds itself (user from
// Options.UserID, app from the runtime, agent fixed at construction,
// session from the URL). The widget owns HTTP, folding, and frames; the
// thread owns persistence, execution, and fan-out:
//
//   - SendInput dispatches one run and returns at once. The run opens,
//     the user turn appends, the agent executes to a terminal marker,
//     all in the background. A second send on an open thread fails
//     fast with adkruntime.ErrBusy, and the composer stays locked
//     while the stream shows the run.
//   - Transcript returns the thread's folded messages for thread
//     views, pre-JS-paint HTML, and replays: re-read on every render,
//     never cached, the single source of truth for everything visible.
//   - Subscribe yields live events, snapshot first then realtime,
//     closing at the run terminal (or when ctx ends on disconnect).
//     Snapshot-first is load-bearing: a fresh connection converges
//     without waiting for the next event. The widget re-folds on every
//     streamed event; identical frames are deduped, so quiet threads
//     cost nothing.
//   - Snapshot folds liveness in one read: Generating locks the
//     composer, a terminal "error" outcome renders the error region
//     with retry, anything else is idle.
//
// # Slots
//
// Each region renders through a Render* slot defaulting to its
// Default*View. Unset means stock; set means decorate: call the Default
// inside yours and wrap it. The thread renderer threads the effective
// message slot through, so a RenderMessage override applies to every
// message while composer, status, and error stay stock.
//
// # Widget contract
//
// Attributes: thread (stable conversation), prefix (region scope,
// defaults to the sanitized thread ID), theme (CSS hook), src
// ("?view=thread"), stream ("{thread}/stream"), post
// ("{thread}/messages"). The URLs are relative: render Tag on the
// canonical page served from Options.Path (no trailing slash), so the
// thread segment re-anchors the refs to the resource path. Tag takes
// the page request: pre-JS paint reads the same scoped thread the
// stream will converge on.
//
// Regions: {prefix}-messages, {prefix}-composer, {prefix}-status,
// {prefix}-error. The element rewrites them per instance to
// {prefix}-{ns}-{region} on connect, where ns is its auto-minted
// ?hxchatns= query value; the stream prefixes frame names the same
// way, so two mounts on one page never swap each other. The element
// reports its own prefix back as ?prefix=, so frames match Tag's
// per-mount Prefix even when two mounts share a thread.
//
// Wire format: HTML frames over SSE (Replay on connect, Tick debounce,
// identical-frame dedup, Terminal close after the run's terminal
// frame). Streams stay open across quiet threads, so passive mounts
// converge. The composer POST returns Hold with an empty body; the
// stream pushes truth. The element swaps server HTML by region ID and
// never templates JSON.
//
// # Theme and override model
//
// element.css exposes --hxchat-* vars on chat-thread plus a
// data-theme="comic" palette. Override with vars, a theme block, or
// plain selectors (light DOM, no shadow boundary). Slot example:
//
//	RenderComposer: func(m chatagent.Mount, locked bool) templ.Component {
//	    if !currentUser.HasAIAccess() {
//	        return paywallNudge(m)
//	    }
//	    return chatagent.DefaultComposerView(m, locked)
//	},
//
// # Worked mount
//
// One fixed agent per mount; the user comes from Options.UserID, the
// thread from the URL:
//
//	h := chatagent.New(rt, "support", chatagent.Options{
//		Path:   "/chat/:thread",
//		Layout: shell, // func(c *echo.Context, body templ.Component) templ.Component
//		UserID: func(c *echo.Context) string { return currentUser(c).ID },
//	})
//	h.Register(e) // same seam as every hxecho application
//
//	<head>{ h.Head() }</head>
//	<body>{ h.Tag(c, "abc", chatagent.WithTheme("comic")) }</body>
//
// Register mounts the widget resource on a rest.App carrying
// Options.Layout, and the asset resource (element.js, element.css) on a
// layout-less App beside it: assets serve bytes, and layouts wrap direct
// visits in HTML, which corrupts scripts. Prefer Register; use Resource
// directly only when composing the widget into a larger App (one page
// route over the widget resource, as the sandbox demo does).
package chatagent
