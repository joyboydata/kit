package adkruntime

import (
	"context"
	"errors"
	"iter"
	"testing"
	"time"

	"github.com/joyboydata/kit/agui"
	"github.com/joyboydata/kit/scope"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func echoAgent(t *testing.T, name string) agent.Agent {
	t.Helper()
	a, err := agent.New(agent.Config{
		Name: name,
		Run: func(ictx agent.InvocationContext) iter.Seq2[*session.Event, error] {
			return func(yield func(*session.Event, error) bool) {
				ev := session.NewEvent(ictx, ictx.InvocationID())
				ev.Author = name
				ev.Content = &genai.Content{
					Role:  "model",
					Parts: []*genai.Part{{Text: "hi from " + name}},
				}
				yield(ev, nil)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func testRuntime(t *testing.T) *Runtime {
	t.Helper()
	rt, err := New(Config{
		AppName: "test",
		Agents: map[string]agent.Agent{
			"echo":  echoAgent(t, "echo"),
			"other": echoAgent(t, "other"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

func echoScope(agentName, user string) scope.Scope {
	return scope.ForUser(user).Enter(scope.KeyAgent, agentName)
}

func waitTerminal(t *testing.T, th Thread) Snapshot {
	t.Helper()
	for i := 0; i < 200; i++ {
		snap, err := th.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !snap.Generating && snap.LastOutcome != "" {
			return snap
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for terminal marker")
	return Snapshot{}
}

func TestSendInputRoundTrip(t *testing.T) {
	ctx := context.Background()
	rt := testRuntime(t)
	th, err := rt.CreateThread(ctx, echoScope("echo", "u1"))
	if err != nil {
		t.Fatal(err)
	}
	if th.AgentName() != "echo" {
		t.Fatalf("agent=%q", th.AgentName())
	}
	if got := th.Scope().String(); got == "" {
		t.Fatal("empty scope")
	}
	runID, err := th.SendInput(ctx, agui.RunInput{
		Message: agui.Message{Role: "user", Text: "hello"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if runID == "" {
		t.Fatal("empty runID")
	}
	snap := waitTerminal(t, th)
	if snap.Runs != 1 || snap.LastOutcome != "success" {
		t.Fatalf("snap=%+v", snap)
	}
	transcript, err := th.Transcript(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(transcript) == 0 {
		t.Fatal("empty transcript")
	}
	reopened, err := rt.OpenThread(ctx, th.Scope())
	if err != nil {
		t.Fatal(err)
	}
	if reopened.AgentName() != "echo" {
		t.Fatalf("reopened agent=%q", reopened.AgentName())
	}
}

func TestScopeValidation(t *testing.T) {
	ctx := context.Background()
	rt := testRuntime(t)
	if _, err := rt.CreateThread(ctx, scope.ForUser("u1")); err == nil {
		t.Fatal("create without agent should fail")
	}
	otherApp := scope.ForUser("u1").Enter(scope.KeyApp, "other").Enter(scope.KeyAgent, "echo")
	if _, err := rt.CreateThread(ctx, otherApp); err == nil {
		t.Fatal("create with wrong app should fail")
	}
	th, err := rt.CreateThread(ctx, echoScope("echo", "u1"))
	if err != nil {
		t.Fatal(err)
	}
	wrongAgent := scope.ForUser("u1").Enter(scope.KeyAgent, "other").Enter(scope.KeySession, th.ID())
	if _, err := rt.OpenThread(ctx, wrongAgent); err == nil {
		t.Fatal("open with wrong agent should fail")
	}
	if _, err := rt.OpenThread(ctx, scope.ForUser("u1").Enter(scope.KeyAgent, "missing").Enter(scope.KeySession, "nope")); err == nil {
		t.Fatal("expected error")
	}
}

func TestThreadsAreAgentIsolated(t *testing.T) {
	ctx := context.Background()
	rt := testRuntime(t)
	a, err := rt.CreateThread(ctx, echoScope("echo", "u1"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := rt.CreateThread(ctx, echoScope("other", "u1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SendInput(ctx, agui.RunInput{Message: agui.Message{Role: "user", Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, a)
	snap, err := b.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Runs != 0 {
		t.Fatalf("cross-agent leak: %+v", snap)
	}
}

func TestRuntimeResumeEmpty(t *testing.T) {
	ctx := context.Background()
	rt := testRuntime(t)
	if _, err := rt.CreateThread(ctx, echoScope("echo", "u1")); err != nil {
		t.Fatal(err)
	}
	out, err := rt.Resume(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 0 {
		t.Fatalf("expected no resumes, got %d", len(out))
	}
}

func blockingAgent(t *testing.T, release chan struct{}) agent.Agent {
	t.Helper()
	a, err := agent.New(agent.Config{
		Name: "block",
		Run: func(ictx agent.InvocationContext) iter.Seq2[*session.Event, error] {
			return func(yield func(*session.Event, error) bool) {
				select {
				case <-release:
				case <-ictx.Done():
					return
				}
				ev := session.NewEvent(ictx, ictx.InvocationID())
				ev.Author = "block"
				ev.Content = &genai.Content{Role: "model", Parts: []*genai.Part{{Text: "done"}}}
				yield(ev, nil)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestOverlapRejected(t *testing.T) {
	ctx := context.Background()
	release := make(chan struct{})
	rt, err := New(Config{AppName: "test", Agents: map[string]agent.Agent{"block": blockingAgent(t, release)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	defer close(release)
	th, err := rt.CreateThread(ctx, scope.ForUser("u1").Enter(scope.KeyAgent, "block"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := th.SendInput(ctx, agui.RunInput{Message: agui.Message{Role: "user", Text: "one"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := th.SendInput(ctx, agui.RunInput{Message: agui.Message{Role: "user", Text: "two"}}); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected ErrBusy, got %v", err)
	}
}

func TestScopeExtensionsSurviveThread(t *testing.T) {
	ctx := context.Background()
	rt := testRuntime(t)
	in := scope.ForUser("u1").Enter(scope.KeyAgent, "echo").Enter(scope.Segment("workspace"), "w1")
	th, err := rt.CreateThread(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := th.Scope().Get(scope.Segment("workspace")); !ok || id != "w1" {
		t.Fatalf("workspace = %q %v, scope %q", id, ok, th.Scope())
	}
	reopened, err := rt.OpenThread(ctx, th.Scope())
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := reopened.Scope().Get(scope.Segment("workspace")); !ok || id != "w1" {
		t.Fatalf("reopened workspace = %q %v, scope %q", id, ok, reopened.Scope())
	}
}

func TestRestoreScopeFallsBackWithoutSnapshot(t *testing.T) {
	ctx := context.Background()
	rt := testRuntime(t)
	sess, err := rt.svc.Create(ctx, &session.CreateRequest{
		AppName: "test", UserID: "u1", SessionID: "s-old",
		State: map[string]any{agentBinding: "echo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = sess
	resp, err := rt.svc.Get(ctx, &session.GetRequest{
		AppName: "test", UserID: "u1", SessionID: "s-old",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := rt.restoreScope(resp.Session, "u1", "echo", "s-old")
	if want := "user=u1/app=test/agent=echo/session=s-old/"; got.String() != want {
		t.Fatalf("fallback scope = %q, want %q", got.String(), want)
	}
}

func TestScopeForwardedToRun(t *testing.T) {
	ctx := context.Background()
	seen := make(chan scope.Scope, 1)
	a, err := agent.New(agent.Config{
		Name: "scoped",
		Run: func(ictx agent.InvocationContext) iter.Seq2[*session.Event, error] {
			return func(yield func(*session.Event, error) bool) {
				if s, ok := ScopeFrom(ictx); ok {
					seen <- s
				}
				ev := session.NewEvent(ictx, ictx.InvocationID())
				ev.Author = "scoped"
				ev.Content = &genai.Content{
					Role:  "model",
					Parts: []*genai.Part{{Text: "ok"}},
				}
				yield(ev, nil)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(Config{AppName: "test", Agents: map[string]agent.Agent{"scoped": a}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	in := scope.ForUser("u1").Enter(scope.KeyAgent, "scoped").Enter(scope.Segment("workspace"), "w9")
	th, err := rt.CreateThread(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := th.SendInput(ctx, agui.RunInput{
		Message: agui.Message{Role: "user", Text: "hello"},
	}); err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, th)
	select {
	case s := <-seen:
		if id, ok := s.Get(scope.Segment("workspace")); !ok || id != "w9" {
			t.Fatalf("in-run workspace = %q %v, scope %q", id, ok, s)
		}
		if id, _ := s.Get(scope.KeyUser); id != "u1" {
			t.Fatalf("in-run user = %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("agent never saw a scope")
	}
}
