// Package chatagent mounts the frozen chat protocol as a server-rendered
// widget: one <chat-thread> tag client-side, one Register(e) server-side.
// It is one hxecho application among others — same seam, no special
// mounting — composing rest internally while agui connects the agent
// server app to the client.
//
// # The Agui interface
//
// The widget talks to exactly one thing — an Agui, the agent server app
// behind it, spoken entirely in agui protocol types. The widget owns
// HTTP, folding, and frames; the Agui owns persistence, execution, and
// fan-out:
//
//	type Agui interface {
//		SendInput(ctx context.Context, in agui.RunInput) error
//		Transcript(threadID string) []agui.Event
//		Stream(ctx context.Context, threadID string) (<-chan agui.Event, error)
//	}
//
// SendInput enqueues one run and must return quickly — the composer POST
// forwards the run input and returns Hold immediately, and the stream
// carries the outcome. Execution is async: the implementation opens the
// run, appends the user turn, runs to a terminal event (RUN_FINISHED or
// RUN_ERROR), and appends everything to the log. Every run ends terminal;
// a run left open keeps the composer's lock (and its stream) forever.
//
// Transcript returns the thread's entire event log, oldest first. The
// widget folds it for thread views, pre-JS-paint HTML, and replays —
// never cached, re-read on every render — so the log is the single source
// of truth for everything visible.
//
// Stream yields the log snapshot first, then realtime updates, closing at
// the run terminal (or when ctx ends on disconnect). Snapshot-first is
// load-bearing: a fresh connection converges without waiting for the next
// event, and no event falls between subscribing and reading. The widget
// re-folds on every streamed event; identical frames are deduped, so quiet
// threads cost nothing.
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
// thread segment re-anchors the refs to the resource path.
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
// No Agui yet? NewDemoAgui simulates one (canned scripts, in-memory)
// to click through the widget:
//
//	h := chatagent.New(chatagent.NewDemoAgui(), chatagent.Options{Path: "/chat/:thread"})
//
// With a real backend:
//
//	h := chatagent.New(backend, chatagent.Options{
//		Path:   "/chat/:thread",
//		Layout: shell, // func(c *echo.Context, body templ.Component) templ.Component
//	})
//	h.Register(e) // same seam as every hxecho application
//
//	<head>{ h.Head() }</head>
//	<body>{ h.Tag("abc", chatagent.WithTheme("comic")) }</body>
//
// Register mounts the widget resource on a rest.App carrying
// Options.Layout, and the asset resource (element.js, element.css) on a
// layout-less App beside it: assets serve bytes, and layouts wrap direct
// visits in HTML, which corrupts scripts. Prefer Register; use Resource
// directly only when composing the widget into a larger App (one page
// route over the widget resource, as the sandbox demo does).
package chatagent
