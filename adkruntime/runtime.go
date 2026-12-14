package adkruntime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/google/uuid"
	"github.com/joyboydata/kit/agui"
	"github.com/joyboydata/kit/scope"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/memory"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// agentBinding is the session-state key pinning a thread to its agent.
const agentBinding = "agent_name"

// scopeSnapshot is the session-state key holding the thread scope's
// encoded prefix at creation. Resume restores extension segments from
// it, so threads rehydrated after a restart keep the scope they were
// created with. Pre-snapshot sessions fall back to the frozen rebuild.
const scopeSnapshot = "adkruntime.scope"

// ErrBusy reports a dispatch on a thread with an open run. Map to
// 423 Locked / retry: the composer stays locked via ActiveRuns.
var ErrBusy = errors.New("adkruntime: thread busy")

// ErrNotFound reports a missing session: OpenThread surfaces it when the
// session service has no such session. It carries the session service's own
// sentinel, so hosts map it with errors.Is without importing the ADK session
// package.
var ErrNotFound = session.ErrNotFound

// Config wires the runtime. Agents maps name -> root agent; Sessions is
// the shared durable store (nil = in-memory, dev/tests only).
type Config struct {
	AppName  string
	Agents   map[string]agent.Agent
	Sessions session.Service
	Memory   memory.Service
	Plugins  []*plugin.Plugin
}

// Runtime is the durable, in-process multi-agent host. One Runner per
// agent over one wrapped session.Service; the session log is the sole
// record. A thread owns exactly one agent.
type Runtime struct {
	appName string
	runners map[string]*runner.Runner
	svc     *notifyService
	raw     session.Service

	threadMu    sync.Mutex
	threadLocks map[string]*sync.Mutex
}

// New builds the runtime and one Runner per agent.
func New(cfg Config) (*Runtime, error) {
	if cfg.AppName == "" {
		return nil, fmt.Errorf("adkruntime: AppName is required")
	}
	if len(cfg.Agents) == 0 {
		return nil, fmt.Errorf("adkruntime: at least one agent is required")
	}
	raw := cfg.Sessions
	if raw == nil {
		raw = session.InMemoryService()
	}
	wrapped := wrapSessions(raw)
	runners := make(map[string]*runner.Runner, len(cfg.Agents))
	for name, ag := range cfg.Agents {
		if ag == nil {
			return nil, fmt.Errorf("adkruntime: agent %q is nil", name)
		}
		r, err := runner.New(runner.Config{
			AppName:        cfg.AppName,
			Agent:          ag,
			SessionService: wrapped,
			MemoryService:  cfg.Memory,
			PluginConfig:   runner.PluginConfig{Plugins: cfg.Plugins},
		})
		if err != nil {
			return nil, fmt.Errorf("adkruntime: agent %q: %w", name, err)
		}
		runners[name] = r
	}
	return &Runtime{appName: cfg.AppName, runners: runners, svc: wrapped, raw: raw, threadLocks: map[string]*sync.Mutex{}}, nil
}

func (r *Runtime) lockFor(userID, threadID string) *sync.Mutex {
	r.threadMu.Lock()
	defer r.threadMu.Unlock()
	key := r.appName + "\x00" + userID + "\x00" + threadID
	if m, ok := r.threadLocks[key]; ok {
		return m
	}
	m := &sync.Mutex{}
	r.threadLocks[key] = m
	return m
}

// Close releases the underlying store when it is a Closer.
func (r *Runtime) Close() error {
	if c, ok := r.raw.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// threadScope builds the canonical scope for a thread: the runtime's app
// plus the claimed user, agent, and session. The app segment always comes
// from config; a scope carrying a different app is rejected by checkScope.
// threadScope enforces the runtime invariants and carries caller
// extension segments through: the canonical frozen four first (app from
// this runtime, session pinned to the given ID), then every non-frozen
// caller segment in order. Constraint, not construction.
func (r *Runtime) threadScope(s scope.Scope, sessionID string) scope.Scope {
	user, _ := s.Get(scope.KeyUser)
	agentName, _ := s.Get(scope.KeyAgent)
	out := scope.ForUser(user).Enter(scope.KeyApp, r.appName).Enter(scope.KeyAgent, agentName).Enter(scope.KeySession, sessionID)
	for _, lv := range s.Levels() {
		switch lv.Type {
		case scope.KeyUser, scope.KeyApp, scope.KeyAgent, scope.KeySession:
			continue
		}
		out = out.Enter(lv.Type, lv.ID)
	}
	return out
}

// checkScope validates a call-site scope: user, agent, and session are
// mandatory; a present app must match this runtime. Fail closed.
func (r *Runtime) checkScope(s scope.Scope) (userID, agentName, threadID string, err error) {
	if err := s.Require(scope.KeyUser, scope.KeyAgent, scope.KeySession); err != nil {
		return "", "", "", err
	}
	if app, ok := s.Get(scope.KeyApp); ok && app != r.appName {
		return "", "", "", fmt.Errorf("adkruntime: scope app %q does not match runtime %q", app, r.appName)
	}
	userID, _ = s.Get(scope.KeyUser)
	agentName, _ = s.Get(scope.KeyAgent)
	threadID, _ = s.Get(scope.KeySession)
	if _, ok := r.runners[agentName]; !ok {
		return "", "", "", fmt.Errorf("adkruntime: unknown agent %q", agentName)
	}
	return userID, agentName, threadID, nil
}

// checkScopeForCreate validates a create-site scope: user and agent are
// mandatory, session must be absent (it is minted).
func (r *Runtime) checkScopeForCreate(s scope.Scope) (userID, agentName string, err error) {
	if err := s.Require(scope.KeyUser, scope.KeyAgent); err != nil {
		return "", "", err
	}
	if _, ok := s.Get(scope.KeySession); ok {
		return "", "", fmt.Errorf("adkruntime: create scope must not carry a session; it is minted")
	}
	if app, ok := s.Get(scope.KeyApp); ok && app != r.appName {
		return "", "", fmt.Errorf("adkruntime: scope app %q does not match runtime %q", app, r.appName)
	}
	userID, _ = s.Get(scope.KeyUser)
	agentName, _ = s.Get(scope.KeyAgent)
	if _, ok := r.runners[agentName]; !ok {
		return "", "", fmt.Errorf("adkruntime: unknown agent %q", agentName)
	}
	return userID, agentName, nil
}

// CreateThread mints one stable conversation from a scope carrying user
// and agent (session is minted). The scope's app, when present, must
// match this runtime.
func (r *Runtime) CreateThread(ctx context.Context, s scope.Scope) (Thread, error) {
	userID, agentName, err := r.checkScopeForCreate(s)
	if err != nil {
		return Thread{}, err
	}
	id := uuid.NewString()
	full := r.threadScope(s, id)
	if _, err := r.svc.Create(ctx, &session.CreateRequest{
		AppName: r.appName, UserID: userID, SessionID: id,
		State: map[string]any{agentBinding: agentName, scopeSnapshot: full.String()},
	}); err != nil {
		return Thread{}, err
	}
	return Thread{rt: r, scope: full}, nil
}

// CreateThreadWithID mints a conversation under a caller-supplied session
// ID (e.g. the widget's URL thread). Fails if the ID is taken — the caller
// retries with a fresh one, never silently reuses one.
func (r *Runtime) CreateThreadWithID(ctx context.Context, s scope.Scope) (Thread, error) {
	userID, agentName, threadID, err := r.checkScope(s)
	if err != nil {
		return Thread{}, err
	}
	if _, err := r.svc.Create(ctx, &session.CreateRequest{
		AppName: r.appName, UserID: userID, SessionID: threadID,
		State: map[string]any{agentBinding: agentName, scopeSnapshot: r.threadScope(s, threadID).String()},
	}); err != nil {
		return Thread{}, err
	}
	return Thread{rt: r, scope: r.threadScope(s, threadID)}, nil
}

// OpenThread resolves a known conversation from a full scope (user, agent,
// session; app must match when present). The stored agent binding must
// agree with the scope's — fail closed on mismatch, never auto-create.
func (r *Runtime) OpenThread(ctx context.Context, s scope.Scope) (Thread, error) {
	userID, agentName, threadID, err := r.checkScope(s)
	if err != nil {
		return Thread{}, err
	}
	resp, err := r.svc.Get(ctx, &session.GetRequest{
		AppName: r.appName, UserID: userID, SessionID: threadID,
	})
	if err != nil {
		return Thread{}, err
	}
	name, err := agentNameOf(resp.Session)
	if err != nil {
		return Thread{}, err
	}
	if name != agentName {
		return Thread{}, fmt.Errorf("adkruntime: thread %q belongs to agent %q, not %q", threadID, name, agentName)
	}
	return Thread{rt: r, scope: r.threadScope(s, threadID)}, nil
}

// Resume scans all sessions and returns threads with open runs.
func (r *Runtime) Resume(ctx context.Context) ([]Thread, error) {
	list, err := r.svc.List(ctx, &session.ListRequest{AppName: r.appName})
	if err != nil {
		return nil, err
	}
	var out []Thread
	for _, s := range list.Sessions {
		if s == nil {
			continue
		}
		name, err := agentNameOf(s)
		if err != nil {
			continue
		}
		if _, ok := r.runners[name]; !ok {
			continue
		}
		resp, err := r.svc.Get(ctx, &session.GetRequest{
			AppName: r.appName, UserID: s.UserID(), SessionID: s.ID(),
		})
		if err != nil {
			continue
		}
		if len(openRuns(drainEvents(resp.Session))) == 0 {
			continue
		}
		out = append(out, Thread{rt: r, scope: r.restoreScope(resp.Session, s.UserID(), name, s.ID())})
	}
	return out, nil
}

// NotifyRuns wakes on run-lifecycle transitions (dispatch + terminal).
func (r *Runtime) NotifyRuns() (wake <-chan struct{}, cancel func()) {
	return r.svc.subscribeRuns()
}

// AppName returns the application namespace this runtime serves.
func (r *Runtime) AppName() string { return r.appName }

func agentNameOf(sess session.Session) (string, error) {
	v, err := sess.State().Get(agentBinding)
	if err != nil {
		return "", fmt.Errorf("adkruntime: thread has no agent binding: %w", err)
	}
	name, ok := v.(string)
	if !ok || name == "" {
		return "", fmt.Errorf("adkruntime: thread has invalid agent binding")
	}
	return name, nil
}

// restoreScope rebuilds a rehydrated thread's scope from its creation
// snapshot, enforcing the runtime invariants on top. Sessions predating
// the snapshot fall back to the frozen rebuild.
func (r *Runtime) restoreScope(sess session.Session, userID, agentName, threadID string) scope.Scope {
	if v, err := sess.State().Get(scopeSnapshot); err == nil {
		if str, ok := v.(string); ok {
			if s, err := scope.Parse(str); err == nil {
				return r.threadScope(s, threadID)
			}
		}
	}
	return r.threadScope(scope.ForUser(userID).Enter(scope.KeyApp, r.appName).Enter(scope.KeyAgent, agentName), threadID)
}

// Thread is one stable conversation: one scope, one agent.
type Thread struct {
	rt    *Runtime
	scope scope.Scope
}

// ID returns the conversation (session) identifier.
func (t Thread) ID() string {
	id, _ := t.scope.Get(scope.KeySession)
	return id
}

// AgentName returns the pinned agent.
func (t Thread) AgentName() string {
	name, _ := t.scope.Get(scope.KeyAgent)
	return name
}

// Scope returns the thread's full identity scope.
func (t Thread) Scope() scope.Scope { return t.scope }

// userID resolves the thread owner for service calls.
func (t Thread) userID() string {
	id, _ := t.scope.Get(scope.KeyUser)
	return id
}

func (t Thread) runner() (*runner.Runner, error) {
	if t.rt == nil {
		return nil, fmt.Errorf("adkruntime: nil runtime")
	}
	r, ok := t.rt.runners[t.AgentName()]
	if !ok {
		return nil, fmt.Errorf("adkruntime: unknown agent %q", t.AgentName())
	}
	return r, nil
}

// SendInput dispatches one run and returns immediately: Start marker,
// then the Runner turn in the background, then the terminal marker.
// The returned runID stays open until the terminal lands; poll Snapshot /
// ActiveRuns or tail Subscribe. Dispatch errors return here; run errors
// land in the terminal marker (Snapshot.LastError), never in this return.
func (t Thread) SendInput(ctx context.Context, in agui.RunInput) (string, error) {
	r, err := t.runner()
	if err != nil {
		return "", err
	}
	sess, err := t.get()
	if err != nil {
		return "", err
	}
	runID := in.RunID
	if runID == "" {
		runID = uuid.NewString()
	}
	rt, userID, threadID := t.rt, t.userID(), t.ID()
	lk := rt.lockFor(userID, threadID)
	if !lk.TryLock() {
		return "", fmt.Errorf("%w: %s", ErrBusy, threadID)
	}
	if len(openRuns(t.events(ctx))) > 0 {
		lk.Unlock()
		return "", fmt.Errorf("%w: %s", ErrBusy, threadID)
	}
	if err := appendStart(ctx, t.rt.svc, sess, runID); err != nil {
		lk.Unlock()
		return "", err
	}
	t.rt.svc.broadcastRuns()
	msg := userContent(agui.RunInput{
		ThreadID: t.ID(), RunID: runID,
		Message: in.Message, Messages: in.Messages, Resume: in.Resume,
	})
	go func() {
		runCtx := WithScope(context.WithoutCancel(ctx), t.scope)
		defer lk.Unlock()
		var backgroundErr error
		for ev, err := range r.Run(runCtx, userID, threadID, msg, agent.RunConfig{}) {
			if err != nil {
				backgroundErr = err
				break
			}
			_ = ev
		}
		outcome, message := outcomeSuccess, ""
		if backgroundErr != nil {
			outcome, message = outcomeError, backgroundErr.Error()
		}
		_ = appendTerminal(runCtx, rt.svc, sess, runID, outcome, message, "")
	}()
	return runID, nil
}

// Resume redispatches this thread's open runs with dispatch-time prompts.
// Skips when the thread is already running (busy). Holds the thread lock
// for the whole sweep so SendInput fails fast meanwhile.
func (t Thread) Resume(ctx context.Context) ([]string, error) {
	r, err := t.runner()
	if err != nil {
		return nil, err
	}
	lk := t.rt.lockFor(t.userID(), t.ID())
	if !lk.TryLock() {
		return nil, nil
	}
	defer lk.Unlock()
	evs := t.events(ctx)
	var out []string
	for _, run := range openRuns(evs) {
		if run.prompt == "" {
			continue
		}
		msg := &genai.Content{Role: "user", Parts: []*genai.Part{{Text: run.prompt}}}
		var runErr error
		runCtx := WithScope(ctx, t.scope)
		for ev, err := range r.Run(runCtx, t.userID(), t.ID(), msg, agent.RunConfig{}) {
			if err != nil {
				runErr = err
				break
			}
			_ = ev
		}
		outcome, message := outcomeSuccess, ""
		if runErr != nil {
			outcome, message = outcomeError, runErr.Error()
		}
		sess, err := t.get()
		if err != nil {
			return out, err
		}
		if err := appendTerminal(ctx, t.rt.svc, sess, run.runID, outcome, message, ""); err != nil {
			return out, err
		}
		out = append(out, run.runID)
		if runErr != nil {
			return out, runErr
		}
	}
	return out, nil
}

// Snapshot folds one read: liveness, run count, latest outcome.
func (t Thread) Snapshot(ctx context.Context) (Snapshot, error) {
	evs := t.events(ctx)
	open := openRuns(evs)
	snap := Snapshot{Generating: len(open) > 0, Runs: countRuns(evs)}
	for _, ev := range evs {
		m, ok := parseMarker(ev)
		if !ok {
			continue
		}
		snap.LastOutcome = m.outcome
		snap.LastError = ""
		snap.Latest = "completed"
		snap.LastRunID = m.runID
		if m.outcome == outcomeError {
			snap.LastError = m.message
			snap.Latest = "error"
		}
	}
	return snap, nil
}

// ActiveRuns reports live runs as AGUI RUN_STARTED events.
func (t Thread) ActiveRuns(ctx context.Context) ([]agui.Event, error) {
	evs := t.events(ctx)
	var out []agui.Event
	for _, r := range openRuns(evs) {
		out = append(out, agui.Event{
			Type: agui.EventRunStarted, ThreadID: t.ID(), RunID: r.runID,
		})
	}
	return out, nil
}

// Transcript returns the thread's messages in AGUI protocol types.
func (t Thread) Transcript(ctx context.Context) ([]agui.Message, error) {
	return agui.Fold(buildEvents(t.ID(), t.events(ctx))), nil
}

// Subscribe streams AGUI events, snapshot first then realtime, closing at
// the run terminal (or when ctx ends). fromSeq is the number of events
// already seen; the stream replays from there, so a fresh connection
// converges without waiting. Single events, in log order.
func (t Thread) Subscribe(ctx context.Context, fromSeq int64) (events <-chan agui.Event, stop func()) {
	out := make(chan agui.Event, 64)
	done := make(chan struct{})
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		defer close(out)
		defer cancel()
		if fromSeq < 0 {
			fromSeq = 0
		}
		sent := fromSeq
		emit := func(evs []agui.Event) bool {
			for sent < int64(len(evs)) {
				e := evs[sent]
				sent++
				select {
				case out <- e:
				case <-done:
					return false
				case <-ctx.Done():
					return false
				}
				if e.Type == agui.EventRunFinished || e.Type == agui.EventRunError {
					return false
				}
			}
			return true
		}
		if !emit(buildEvents(t.ID(), t.events(ctx))) {
			return
		}
		if t.rt == nil {
			return
		}
		wake, unsub := t.rt.svc.subscribe(t.rt.appName, t.userID(), t.ID())
		if wake == nil {
			return
		}
		defer unsub()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-wake:
			}
			if !emit(buildEvents(t.ID(), t.events(ctx))) {
				return
			}
		}
	}()
	stop = func() {
		select {
		case <-done:
		default:
			close(done)
		}
		cancel()
	}
	return out, stop
}

func (t Thread) get() (session.Session, error) {
	resp, err := t.rt.svc.Get(context.Background(), &session.GetRequest{
		AppName: t.rt.appName, UserID: t.userID(), SessionID: t.ID(),
	})
	if err != nil {
		return nil, err
	}
	return resp.Session, nil
}

func (t Thread) events(ctx context.Context) []*session.Event {
	resp, err := t.rt.svc.Get(ctx, &session.GetRequest{
		AppName: t.rt.appName, UserID: t.userID(), SessionID: t.ID(),
	})
	if err != nil {
		return nil
	}
	return drainEvents(resp.Session)
}

func countRuns(evs []*session.Event) int {
	seen := map[string]bool{}
	for _, ev := range evs {
		if ev == nil {
			continue
		}
		for k := range ev.Actions.StateDelta {
			if runID, field, ok := splitMarkerKey(k); ok && field == "started" {
				seen[runID] = true
			}
		}
	}
	return len(seen)
}

// Snapshot is one folded read of a thread.
type Snapshot struct {
	Generating  bool
	Runs        int
	Latest      string
	LastOutcome string
	LastError   string
	LastRunID   string
}
