# adkruntime

`adkruntime` is an ADK runtime that hosts multiple agents on one shared
session service and one shared memory service, so one app can offer
several specialized agents against a single user memory (e.g. a support
agent, a sales agent, and a scheduler that all remember the same user).
It exists to control running agents: every run is tracked in the session log, so an
interrupted agent resumes where it left off after a service restart. It
adopts the AGUI spec as its agent-to-UI protocol: the event model and
patterns (lifecycle, streaming triads, snapshot-delta folds,
interrupt-resume shapes) with no custom wire types: `Transcript`
returns `[]agui.Message`, `Subscribe` streams `agui.Event`, errors map
to `RUN_ERROR` / `ErrBusy`. There is no wire transport here, by design:
AGUI's HTTP+SSE / Protobuf bindings will never live in this package.
The host app owns the wire.

Built for server-rendered architecture: the server controls and renders
the UI and sends UI representation across the wire (HTML fragments over
SSE, e.g. `hxecho`/`chatagent`). That differs from stock AGUI, which
transfers AGUI events across the wire to a client SDK. Here AGUI events
travel in-process through Go channels. `Subscribe` yields them to the
server renderer, which folds and frames them, and only rendered UI
crosses the network.

```go
import "github.com/joyboydata/kit/scope"

rt, _ := adkruntime.New(adkruntime.Config{
  AppName: "myapp",
  Agents:  map[string]agent.Agent{"support": supportAgent, "sales": salesAgent},
  Sessions: svc, // nil = in-memory (dev only)
})
defer rt.Close()

th, _ := rt.CreateThread(ctx, scope.ForUser("user-1").Enter(scope.KeyAgent, "support"))
runID, err := th.SendInput(ctx, agui.RunInput{
  Message: agui.Message{Role: "user", Text: "hello"},
}) // async: returns at dispatch, terminal lands later
if errors.Is(err, adkruntime.ErrBusy) { /* composer locked, retry later */ }

snap, _ := th.Snapshot(ctx)   // {Generating, Runs, Latest, LastOutcome, LastError}
msgs, _ := th.Transcript(ctx) // []agui.Message, folded AGUI thread view

events, stop := th.Subscribe(ctx, 0) // singles, snapshot-first, closes at terminal
defer stop()
for e := range events { render(e) }

threads, _ := rt.Resume(ctx) // boot recovery: threads with open runs
for _, th := range threads { th.Resume(ctx) }
_ = runID
```

## Identity is a Scope

Every call takes a `scope.Scope` (`user → app → agent → session`).
`CreateThread` needs user+agent (session minted, app from the runtime);
`CreateThreadWithID` and `OpenThread` need the full scope. Segments are
`scope.Key*` constants, missing segments and app or agent mismatches
fail closed, and `Thread.Scope()` returns the identity back.
`Runtime.AppName()` exposes the app segment for scope builders.

Extension segments ride along: the thread keeps every non-frozen
caller segment (e.g. `scope.Segment("workspace")`) after the frozen
four, in caller order, on all three entry points. Validation constrains
the known keys and carries the rest — nothing is dropped. The scope is
snapshotted into session state at creation, so `Resume` rehydrates the
same scope after a restart (sessions predating the snapshot fall back
to the frozen rebuild). Every dispatch (`SendInput`, `Thread.Resume`)
pins the thread scope onto the run context; agents and tools read it
with `adkruntime.ScopeFrom(ctx)` — no re-derivation from IDs.

## Why not ADK `Runner` or `launcher`?

* [`runner.Runner`](https://pkg.go.dev/google.golang.org/adk/v2/runner) ([runtime docs](https://adk.dev/runtime/)): ADK's programmatic engine. You build `runner.New(Config{Agent, SessionService, ...})` and call `Run`/`RunLive` per request: one root agent + one store per instance, thread bookkeeping left to you.
* [`cmd/launcher`](https://adk.dev/runtime/api-server/) ([CLI](https://adk.dev/runtime/command-line/)): ADK's deployable host: console / web / API sublaunchers that load agents, build a `Runner` per request, and serve REST/SSE. You adopt its transport and session choices wholesale.
* `adkruntime`: the library middle. Same `Runner` underneath, owned long-lived, multi-agent, with thread handles, status folds, live tails, and restart recovery. Your app owns transport.

## Use cases

### Configure with ADK primitives

Agents are plain [ADK agents](https://adk.dev/agents/): start with
[simple agents](https://adk.dev/agents/llm-agents/) ([`agent.New`](https://pkg.go.dev/google.golang.org/adk/v2/agent))
and graduate to [custom agents](https://adk.dev/agents/custom-agents/)
when needed. Tools live on the agent, not on the runtime.
Sessions and memory are plain ADK services, shared by every agent.

```go
import (
  "iter"

  "github.com/joyboydata/kit/adkruntime"
  "google.golang.org/adk/v2/agent"
  "google.golang.org/adk/v2/memory"
  "google.golang.org/adk/v2/session"
  "google.golang.org/genai"
)

// One sample agent built from ADK primitives: answers every turn.
echo, _ := agent.New(agent.Config{
  Name: "support",
  Run: func(ictx agent.InvocationContext) iter.Seq2[*session.Event, error] {
    return func(yield func(*session.Event, error) bool) {
      ev := session.NewEvent(ictx, ictx.InvocationID())
      ev.Author = "support"
      ev.Content = &genai.Content{Role: "model", Parts: []*genai.Part{{Text: "noted"}}}
      yield(ev, nil)
    }
  },
})

rt, err := adkruntime.New(adkruntime.Config{
  AppName:  "myapp",
  Agents:   map[string]agent.Agent{"support": echo},
  Sessions: session.InMemoryService(), // dev; prod: database / bbolt / VertexAI
  Memory:   memory.InMemoryService(), // optional; nil disables recall
})
defer rt.Close()
```

### Create a thread, send a message, render the chat

```go
// Open the conversation (one scope, one agent, one user).
buy := scope.ForUser(userID).Enter(scope.KeyAgent, "support")
th, err := rt.CreateThread(ctx, buy)
// ...later, or on another request:
// th, err := rt.OpenThread(ctx, buy.Enter(scope.KeySession, threadID))

// Dispatch. Async: returns at dispatch; the turn finishes in the background.
runID, err := th.SendInput(ctx, agui.RunInput{
  Message: agui.Message{Role: "user", Text: prompt},
})
if errors.Is(err, adkruntime.ErrBusy) {
  // composer stays locked, tell the UI to retry when ActiveRuns clears
}

// First paint: folded messages.
msgs, _ := th.Transcript(ctx) // []agui.Message
renderThread(msgs)

// Composer lock + status badge.
snap, _ := th.Snapshot(ctx)
renderStatus(snap.Generating, snap.Latest, snap.LastError)

// Live updates: snapshot-first singles, closes at RUN_FINISHED / RUN_ERROR.
events, stop := th.Subscribe(ctx, 0)
defer stop()
for e := range events {
  renderEvent(e) // TEXT / TOOL / REASONING frames; terminal closes the loop
}
_ = runID
```

### Graceful shutdown and resume on restart

```go
// Shutdown: stop accepting input; in-flight turns own a detached context
// and run to their terminal markers. Then release the store.
quit := make(chan os.Signal, 1)
signal.Notify(quit, syscall.SIGTERM, syscall.SIGINT)
<-quit
srv.Shutdown(shutdownCtx) // stop HTTP first
rt.Close()                // then release Sessions (e.g. close the bbolt file)

// Boot with the SAME store (same file/DSN): open runs are still open.
rt2, _ := adkruntime.New(adkruntime.Config{
  AppName: "myapp", Agents: agents, Sessions: openStore(dataDir),
})
defer rt2.Close()

// Find every thread that died mid-run and redispatch its prompt.
threads, _ := rt2.Resume(ctx)
for _, th := range threads {
  go th.Resume(ctx) // each replays its dispatch-time prompt, then terminal
}
```

In-flight-at-crash replays the dispatch-time user text; a run that already
closed is skipped (`Resume` only sees started-without-outcome).
