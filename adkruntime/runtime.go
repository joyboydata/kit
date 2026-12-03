package adkruntime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/google/uuid"
	"github.com/joyboydata/kit/agui"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/memory"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// agentBinding is the session-state key pinning a thread to its agent.
const agentBinding = "agent_name"

// ErrBusy reports a dispatch on a thread with an open run. Map to
// 423 Locked / retry: the composer stays locked via ActiveRuns.
var ErrBusy = errors.New("adkruntime: thread busy")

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

// CreateThread mints one stable conversation pinned to agentName.
func (r *Runtime) CreateThread(ctx context.Context, agentName, userID string) (Thread, error) {
	if _, ok := r.runners[agentName]; !ok {
		return Thread{}, fmt.Errorf("adkruntime: unknown agent %q", agentName)
	}
	if userID == "" {
		return Thread{}, fmt.Errorf("adkruntime: userID is required")
	}
	id := uuid.NewString()
	if _, err := r.svc.Create(ctx, &session.CreateRequest{
		AppName: r.appName, UserID: userID, SessionID: id,
		State: map[string]any{agentBinding: agentName},
	}); err != nil {
		return Thread{}, err
	}
	return Thread{rt: r, userID: userID, threadID: id, agentName: agentName}, nil
}

// OpenThread resolves a known conversation and its pinned agent.
// Fail-closed: unknown IDs error, never auto-create.
func (r *Runtime) OpenThread(ctx context.Context, agentName, userID, threadID string) (Thread, error) {
	if agentName == "" || userID == "" || threadID == "" {
		return Thread{}, fmt.Errorf("adkruntime: agentName, userID and threadID are required")
	}
	if _, ok := r.runners[agentName]; !ok {
		return Thread{}, fmt.Errorf("adkruntime: unknown agent %q", agentName)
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
	return Thread{rt: r, userID: userID, threadID: threadID, agentName: name}, nil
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
		out = append(out, Thread{rt: r, userID: s.UserID(), threadID: s.ID(), agentName: name})
	}
	return out, nil
}

// NotifyRuns wakes on run-lifecycle transitions (dispatch + terminal).
func (r *Runtime) NotifyRuns() (wake <-chan struct{}, cancel func()) {
	return r.svc.subscribeRuns()
}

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

// Thread is one stable conversation pinned to one agent.
type Thread struct {
	rt        *Runtime
	userID    string
	threadID  string
	agentName string
}

// ID returns the conversation identifier.
func (t Thread) ID() string { return t.threadID }

// AgentName returns the pinned agent.
func (t Thread) AgentName() string { return t.agentName }

func (t Thread) runner() (*runner.Runner, error) {
	if t.rt == nil {
		return nil, fmt.Errorf("adkruntime: nil runtime")
	}
	r, ok := t.rt.runners[t.agentName]
	if !ok {
		return nil, fmt.Errorf("adkruntime: unknown agent %q", t.agentName)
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
	rt, userID, threadID := t.rt, t.userID, t.threadID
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
		ThreadID: t.threadID, RunID: runID,
		Message: in.Message, Messages: in.Messages, Resume: in.Resume,
	})
	go func() {
		runCtx := context.WithoutCancel(ctx)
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
	lk := t.rt.lockFor(t.userID, t.threadID)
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
		for ev, err := range r.Run(ctx, t.userID, t.threadID, msg, agent.RunConfig{}) {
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
		if m, ok := parseMarker(ev); ok {
			snap.LastOutcome = m.outcome
			snap.LastError = ""
			snap.Latest = "completed"
			if m.outcome == outcomeError {
				snap.LastError = m.message
				snap.Latest = "error"
			}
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
			Type: agui.EventRunStarted, ThreadID: t.threadID, RunID: r.runID,
		})
	}
	return out, nil
}

// Transcript returns the thread's messages in AGUI protocol types.
func (t Thread) Transcript(ctx context.Context) ([]agui.Message, error) {
	return agui.Fold(buildEvents(t.threadID, t.events(ctx))), nil
}

// Subscribe streams AGUI events, snapshot first then realtime, closing at
// the run terminal (or when ctx ends). fromSeq is the number of events
// already seen; the stream replays from there, so a fresh connection
// converges without waiting. Single events, in log order.
func (t Thread) Subscribe(ctx context.Context, fromSeq int64) (<-chan agui.Event, func()) {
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
		if !emit(buildEvents(t.threadID, t.events(ctx))) {
			return
		}
		if t.rt == nil {
			return
		}
		wake, unsub := t.rt.svc.subscribe(t.rt.appName, t.userID, t.threadID)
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
			if !emit(buildEvents(t.threadID, t.events(ctx))) {
				return
			}
		}
	}()
	stop := func() {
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
		AppName: t.rt.appName, UserID: t.userID, SessionID: t.threadID,
	})
	if err != nil {
		return nil, err
	}
	return resp.Session, nil
}

func (t Thread) events(ctx context.Context) []*session.Event {
	resp, err := t.rt.svc.Get(ctx, &session.GetRequest{
		AppName: t.rt.appName, UserID: t.userID, SessionID: t.threadID,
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
}
