package chatagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"

	"github.com/joyboydata/kit/adkruntime"
	"github.com/joyboydata/kit/agui"
	"github.com/joyboydata/kit/hxecho/rest"
	"github.com/joyboydata/kit/scope"
)

// RunState is the folded lifecycle of a thread: the latest run is open
// ("running"), the latest terminal was a failure ("error", RunID names
// the failed run for retry), or nothing is in flight ("idle").
type RunState struct {
	Phase string
	RunID string
}

// Phases of RunState.
const (
	PhaseIdle    = "idle"
	PhaseRunning = "running"
	PhaseError   = "error"
)

// Mount names one widget placement. Prefix defaults to the sanitized
// ThreadID; set it when two mounts share a thread on one page.
type Mount struct {
	ThreadID string
	Prefix   string
	Theme    string
}

// Options wires Chat to one resource. Path is the resource URL, params
// included ("/chat/:thread", "/apps/:id/revisions/:rid"). Tag must be
// rendered on a page served from Path: src/stream/post are relative so
// they resolve wherever Path is mounted. Render* slots default to the
// Default*View renderers; set one to decorate, never to reimplement.
type Options struct {
	Path     string
	Tick     time.Duration
	ThreadID func(c *echo.Context) string
	Prefix   func(c *echo.Context) string
	Theme    string
	// Layout is the app shell for direct visits. It takes the request
	// so shells can read per-request state (the user, the active path).
	// Nil means the widget serves bare fragments on direct visits too.
	Layout rest.LayoutFunc

	RenderThread   func(m Mount, msgs []agui.Message) templ.Component
	RenderMessage  func(m Mount, msg agui.Message) templ.Component
	RenderComposer func(m Mount, locked bool) templ.Component
	RenderStatus   func(m Mount, s RunState) templ.Component
	RenderError    func(m Mount, err error, runID string) templ.Component
	// UserID resolves the acting user for a request: the thread scope
	// roots at this user. The app owns identity (auth cookie, JWT, dev
	// stub); the widget only reads it.
	UserID func(c *echo.Context) string
	// ExtendScope appends application segments (workspace, tenant, …) to
	// the thread scope the widget builds. Nil keeps the frozen four.
	// Kit carries whatever it returns onto the thread and into every
	// run; tools read it back with adkruntime.ScopeFrom.
	ExtendScope func(c *echo.Context, threadID string, s scope.Scope) scope.Scope
}

// Chat is one widget instance: one runtime, one agent, one Options.
type Chat struct {
	rt    *adkruntime.Runtime
	agent string
	opts  Options
}

// New binds a durable adkruntime backend serving one agent. All threads
// mount under that agent; per-request users come from Options.UserID.
// It panics on a nil runtime, empty agent, or missing UserID: thread
// scope cannot be built without all three. An empty Path defaults to
// "/chat/:thread".
func New(rt *adkruntime.Runtime, agent string, opts Options) *Chat {
	if rt == nil {
		panic("chatagent: New requires a non-nil adkruntime")
	}
	if agent == "" {
		panic("chatagent: New requires an agent name")
	}
	if opts.UserID == nil {
		panic("chatagent: New requires Options.UserID")
	}
	if opts.Path == "" {
		opts.Path = "/chat/:thread"
	}
	if opts.RenderThread == nil {
		opts.RenderThread = DefaultThreadView
	}
	if opts.RenderMessage == nil {
		opts.RenderMessage = DefaultMessageView
	}
	if opts.RenderComposer == nil {
		opts.RenderComposer = DefaultComposerView
	}
	if opts.RenderStatus == nil {
		opts.RenderStatus = DefaultStatusView
	}
	if opts.RenderError == nil {
		opts.RenderError = DefaultErrorView
	}
	return &Chat{rt: rt, agent: agent, opts: opts}
}

// rtScope builds the thread scope for a request: user from Options.UserID,
// agent fixed at construction, app from the runtime, session from the URL —
// plus whatever Options.ExtendScope adds. Extension segments ride the
// thread into every run exactly like the frozen ones.
func (c *Chat) rtScope(ctx *echo.Context, threadID string) scope.Scope {
	sc := scope.ForUser(c.opts.UserID(ctx)).
		Enter(scope.KeyApp, c.rt.AppName()).
		Enter(scope.KeyAgent, c.agent).
		Enter(scope.KeySession, threadID)
	if c.opts.ExtendScope != nil {
		sc = c.opts.ExtendScope(ctx, threadID, sc)
	}
	return sc
}

// rtThread resolves the request thread, creating it on first touch:
// unknown threads read empty-idle until their first SendInput.
func (c *Chat) rtThread(ctx *echo.Context, threadID string) (adkruntime.Thread, error) {
	sc := c.rtScope(ctx, threadID)
	if th, err := c.rt.OpenThread(ctx.Request().Context(), sc); err == nil {
		return th, nil
	}
	return c.rt.CreateThreadWithID(ctx.Request().Context(), sc)
}

// rtSnapshot folds one status read: lock from Generating, error from the
// latest terminal marker. Unknown threads read zero (idle, empty).
func (c *Chat) rtSnapshot(ctx *echo.Context, th adkruntime.Thread) (locked bool, st RunState, rerr *runFailure) {
	snap, err := th.Snapshot(ctx.Request().Context())
	if err != nil {
		return false, RunState{Phase: PhaseIdle}, nil
	}
	if snap.Generating {
		runID := ""
		if live, lerr := th.ActiveRuns(ctx.Request().Context()); lerr == nil && len(live) > 0 {
			runID = live[0].RunID
		}
		return true, RunState{Phase: PhaseRunning, RunID: runID}, nil
	}
	if snap.Latest == "error" {
		msg := snap.LastError
		if msg == "" {
			msg = "the run failed"
		}
		return false, RunState{Phase: PhaseError}, &runFailure{err: errors.New(msg), runID: snap.LastRunID}
	}
	return false, RunState{Phase: PhaseIdle}, nil
}

// Register mounts the widget as one hxecho application: the widget
// resource (thread fragment, messages mutation returning Hold,
// Replay/Tick/dedup/terminal stream) on a rest.App carrying Options.Layout,
// plus the asset sibling serving element.js and element.css on a
// layout-less App (it serves bytes, and layouts wrap direct visits in
// HTML). One call, same seam as every other hxecho application.
// A route clash in either App aborts the whole mount.
func (c *Chat) Register(e *echo.Echo) error {
	res := c.Resource()
	if err := (rest.App{Layout: c.opts.Layout, Resources: []rest.Resource{res[0]}}).Register(e); err != nil {
		return err
	}
	return (rest.App{Resources: []rest.Resource{res[1]}}).Register(e)
}

// Resource returns the widget resource (thread fragment, messages
// mutation returning Hold, Replay/Tick/dedup/terminal stream) plus the
// asset sibling serving element.js and element.css. Prefer Register;
// use Resource when composing the widget into a larger App (one page
// route over the widget resource, as the sandbox demo does). The asset
// resource needs a nil Layout: it serves bytes, and layouts wrap direct
// visits in HTML.
func (c *Chat) Resource() []rest.Resource {
	return []rest.Resource{
		{
			Path: c.opts.Path,
			Representations: []rest.Representation{
				{Name: "thread", EmbedOnly: true, Handler: c.serveThread},
			},
			Mutations: []rest.Mutation{
				{Path: "messages", Handler: c.serveMessages},
			},
			Streams: []rest.Stream{
				{
					Path:   "stream",
					Replay: true,
					Tick:   c.opts.Tick,
					Events: []rest.Event{
						{
							Name:      "thread",
							Subscribe: c.watch,
							Resolve:   c.resolve,
						},
					},
					Terminal: c.terminal,
				},
			},
		},
		{
			Path: assetPath,
			Representations: []rest.Representation{
				{Name: "", Handler: serveAsset},
			},
		},
	}
}

// threadID resolves the thread for a request: the option, else the
// :thread param, else :id, else ?thread=.
func (c *Chat) threadID(ctx *echo.Context) string {
	if c.opts.ThreadID != nil {
		return c.opts.ThreadID(ctx)
	}
	if v := ctx.Param("thread"); v != "" {
		return v
	}
	if v := ctx.Param("id"); v != "" {
		return v
	}
	return ctx.QueryParam("thread")
}

// prefix resolves the region prefix: the connection's ?prefix= (the
// element reports the prefix attribute Tag rendered, so each mount's
// frames match its own markup), else the option, else the sanitized
// thread ID (the same default Tag applies).
func (c *Chat) prefix(ctx *echo.Context, threadID string) string {
	if v := ctx.QueryParam("prefix"); v != "" {
		return v
	}
	if c.opts.Prefix != nil {
		if v := c.opts.Prefix(ctx); v != "" {
			return v
		}
	}
	return SanitizePrefix(threadID)
}

// SanitizePrefix maps a thread ID to a region prefix: alphanumerics,
// dash, and underscore survive; anything else becomes a dash. Empty
// input falls back to "chat" so region IDs are never bare suffixes.
func SanitizePrefix(threadID string) string {
	if threadID == "" {
		return "chat"
	}
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, threadID)
}

// mountFor builds the Mount for a request thread.
func (c *Chat) mountFor(ctx *echo.Context, threadID string) Mount {
	return Mount{ThreadID: threadID, Prefix: c.prefix(ctx, threadID), Theme: c.opts.Theme}
}

// newID mints a run or message ID. Callers supply all chat IDs, so
// retries can reuse them and Append can dedupe exact duplicates.
func newID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("hxchat: rand: " + err.Error())
	}
	return prefix + hex.EncodeToString(b[:])
}

// threadView folds one full thread render for a request: transcript plus
// lock, status, and error. Failures degrade to idle-empty; the stream
// repairs on connect.
func (c *Chat) threadView(ctx *echo.Context, m Mount) templ.Component {
	idle := c.renderThread(m, nil, false, RunState{Phase: PhaseIdle}, nil)
	th, err := c.rtThread(ctx, m.ThreadID)
	if err != nil {
		return idle
	}
	msgs, merr := th.Transcript(ctx.Request().Context())
	if merr != nil {
		return idle
	}
	locked, st, rerr := c.rtSnapshot(ctx, th)
	return c.renderThread(m, msgs, locked, st, rerr)
}

// serveThread renders the ?view=thread fragment: the four regions with
// the lock derived from the current log. EmbedOnly keeps direct visits
// a 404; the page embeds this HTML inside Tag instead.
func (c *Chat) serveThread(ctx *echo.Context) (templ.Component, error) {
	threadID := c.threadID(ctx)
	m := c.mountFor(ctx, threadID)
	th, err := c.rtThread(ctx, threadID)
	if err != nil {
		return nil, rest.E(500, "could not open thread")
	}
	msgs, merr := th.Transcript(ctx.Request().Context())
	if merr != nil {
		return nil, rest.E(500, "could not read thread")
	}
	locked, st, rerr := c.rtSnapshot(ctx, th)
	return c.renderThread(m, msgs, locked, st, rerr), nil
}

// serveMessages appends the user turn, opens the run synchronously so
// the stream sees it before Hold returns, then executes async. It
// returns Hold: the stream pushes truth, the POST carries none.
func (c *Chat) serveMessages(ctx *echo.Context) (templ.Component, error) {
	threadID := c.threadID(ctx)
	text := strings.TrimSpace(ctx.FormValue("text"))
	if text == "" {
		return nil, rest.E(400, "text is required")
	}

	// The backend owns the run from here: opening, executing, closing
	// terminal. The POST carries none of it; the stream pushes truth.
	// ctx is detached: the run outlives the request.
	in := agui.RunInput{
		ThreadID:    threadID,
		RunID:       newID("r"),
		ParentRunID: ctx.FormValue("parent_run"),
		Message:     agui.Message{ID: newID("m"), Role: "user", Text: text},
	}
	th, err := c.rtThread(ctx, threadID)
	if err != nil {
		return nil, rest.E(500, "could not open thread")
	}
	if _, err := th.SendInput(context.WithoutCancel(ctx.Request().Context()), in); err != nil {
		if errors.Is(err, adkruntime.ErrBusy) {
			return rest.Hold(), nil // run already open; stream shows it
		}
		return nil, rest.E(500, "could not enqueue run")
	}
	return rest.Hold(), nil
}

// watch bridges the backend event stream to rest's wakeup seam: every
// streamed event wakes the stream, which re-folds the transcript.
// Unsubscribing ends the bridge; the request context ends the stream.
func (c *Chat) watch(ctx *echo.Context) (wake <-chan struct{}, cancel func()) {
	wakeCh := make(chan struct{}, 1)
	streamCtx, cancelFn := context.WithCancel(ctx.Request().Context())
	if th, err := c.rtThread(ctx, c.threadID(ctx)); err == nil {
		go func() {
			ch, stop := th.Subscribe(streamCtx, 0)
			defer stop()
			for {
				select {
				case <-streamCtx.Done():
					return
				case _, ok := <-ch:
					if !ok {
						return
					}
					select {
					case wakeCh <- struct{}{}:
					default:
					}
				}
			}
		}()
	}
	return wakeCh, cancelFn
}

// resolve folds the thread into one frame per region. Frame names carry
// the connection ns (?hxchatns=, minted per element instance), so two
// mounts on one page swap only their own regions.
func (c *Chat) resolve(ctx *echo.Context) []rest.Fired {
	threadID := c.threadID(ctx)
	m := c.mountFor(ctx, threadID)
	ns := frameNS(m.Prefix, ctx.QueryParam("hxchatns"))
	var msgs []agui.Message
	var locked bool
	st := RunState{Phase: PhaseIdle}
	var rerr *runFailure
	if th, err := c.rtThread(ctx, threadID); err == nil {
		if m, merr := th.Transcript(ctx.Request().Context()); merr == nil {
			msgs = m
		}
		locked, st, rerr = c.rtSnapshot(ctx, th)
	}
	var errComp templ.Component
	if st.Phase == PhaseError && rerr != nil {
		errComp = c.opts.RenderError(m, rerr.err, rerr.runID)
	}
	return []rest.Fired{
		{Name: ns.messages(), Component: messagesRegion(ns.messages(), m, msgs, c.opts.RenderMessage)},
		{Name: ns.composer(), Component: composerRegion(ns.composer(), m, locked, c.opts.RenderComposer)},
		{Name: ns.status(), Component: statusRegion(ns.status(), m, st, c.opts.RenderStatus)},
		{Name: ns.error(), Component: errorRegion(ns.error(), m, errComp)},
	}
}

// terminal closes the stream once the thread's latest event is a run
// terminal: after the final frames of a finished run. Streams are
// otherwise long-lived, so passive mounts converge without sending.
// A level (no open run) would close every quiet connection and force
// a reconnect loop; the edge (latest event terminal) closes exactly
// once per run. The redirect frame carries no URL; the element treats
// close with an unlocked composer as rest, with a locked one as a
// drop to redial.
func (c *Chat) terminal(ctx *echo.Context) (string, bool) {
	th, err := c.rtThread(ctx, c.threadID(ctx))
	if err != nil {
		return "", false
	}
	snap, err := th.Snapshot(ctx.Request().Context())
	if err != nil {
		return "", false
	}
	return "", snap.Runs > 0 && !snap.Generating
}

// runFailure carries a RUN_ERROR terminal for the error region.
type runFailure struct {
	err   error
	runID string
}

// frameNS prefixes region names per connection. An empty ns (plain
// EventSource without the element) falls back to bare prefix names.
func frameNS(prefix, ns string) regionNames {
	if ns == "" {
		return regionNames{base: prefix}
	}
	return regionNames{base: prefix + "-" + ns}
}

// regionNames renders the four frame/element IDs for one scope.
type regionNames struct{ base string }

func (n regionNames) messages() string { return n.base + "-messages" }
func (n regionNames) composer() string { return n.base + "-composer" }
func (n regionNames) status() string   { return n.base + "-status" }
func (n regionNames) error() string    { return n.base + "-error" }
