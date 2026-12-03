package adkruntime

import (
	"context"
	"iter"
	"testing"
	"time"

	"github.com/joyboydata/kit/agui"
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
	th, err := rt.CreateThread(ctx, "echo", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if th.AgentName() != "echo" {
		t.Fatalf("agent=%q", th.AgentName())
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
	reopened, err := rt.OpenThread(ctx, "echo", "u1", th.ID())
	if err != nil {
		t.Fatal(err)
	}
	if reopened.AgentName() != "echo" {
		t.Fatalf("reopened agent=%q", reopened.AgentName())
	}
}

func TestUnknownAgentFailsClosed(t *testing.T) {
	ctx := context.Background()
	rt := testRuntime(t)
	if _, err := rt.CreateThread(ctx, "missing", "u1"); err == nil {
		t.Fatal("expected error")
	}
	if _, err := rt.OpenThread(ctx, "echo", "u1", "missing"); err == nil {
		t.Fatal("expected error")
	}
}

func TestThreadsAreAgentIsolated(t *testing.T) {
	ctx := context.Background()
	rt := testRuntime(t)
	a, err := rt.CreateThread(ctx, "echo", "u1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := rt.CreateThread(ctx, "other", "u1")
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
	if _, err := rt.CreateThread(ctx, "echo", "u1"); err != nil {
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
	defer rt.Close()
	defer close(release)
	th, err := rt.CreateThread(ctx, "block", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := th.SendInput(ctx, agui.RunInput{Message: agui.Message{Role: "user", Text: "one"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := th.SendInput(ctx, agui.RunInput{Message: agui.Message{Role: "user", Text: "two"}}); err == nil {
		t.Fatal("expected ErrBusy")
	} else {
		// errors.Is unwraps the %w chain
		found := false
		for e := err; e != nil; e = unwrap(e) {
			if e == ErrBusy {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected ErrBusy, got %v", err)
		}
	}
}

func unwrap(err error) error {
	type causer interface{ Unwrap() error }
	if e, ok := err.(causer); ok {
		return e.Unwrap()
	}
	return nil
}
