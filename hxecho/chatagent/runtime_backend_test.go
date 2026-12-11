package chatagent_test

import (
	"iter"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/joyboydata/kit/adkruntime"
	"github.com/joyboydata/kit/hxecho/chatagent"
	"github.com/joyboydata/kit/scope"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// Runtime backend: the widget runs on adkruntime with a fixed agent and a
// stubbed user, end to end over HTTP.
func newRuntimeChat(t *testing.T) *chatagent.Chat {
	t.Helper()
	a, err := agent.New(agent.Config{
		Name: "echo",
		Run: func(ictx agent.InvocationContext) iter.Seq2[*session.Event, error] {
			return func(yield func(*session.Event, error) bool) {
				ev := session.NewEvent(ictx, ictx.InvocationID())
				ev.Author = "echo"
				ev.Content = &genai.Content{Role: "model", Parts: []*genai.Part{{Text: "runtime hi"}}}
				yield(ev, nil)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := adkruntime.New(adkruntime.Config{
		AppName: "test", Agents: map[string]agent.Agent{"echo": a},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	return chatagent.New(rt, "echo", chatagent.Options{
		Path:   "/chat/:thread",
		UserID: func(c *echo.Context) string { return "u1" },
	})
}

func TestRuntimeBackendRoundTrip(t *testing.T) {
	srv := serve(t, newRuntimeChat(t))

	if code, _ := postForm(t, srv, "/chat/th-1/messages", url.Values{"text": {"hello"}}, true); code != 200 {
		t.Fatalf("POST status = %d, want 200", code)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, _, body := get(t, srv, "/chat/th-1?view=thread", true)
		if strings.Contains(body, "runtime hi") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("thread view never showed model text:\n%s", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRuntimeBackendBusyLocksComposer(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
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
	rt, err := adkruntime.New(adkruntime.Config{
		AppName: "test", Agents: map[string]agent.Agent{"block": a},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	h := chatagent.New(rt, "block", chatagent.Options{
		Path:   "/chat/:thread",
		UserID: func(c *echo.Context) string { return "u1" },
	})
	srv := serve(t, h)

	if code, _ := postForm(t, srv, "/chat/t1/messages", url.Values{"text": {"hi"}}, true); code != 200 {
		t.Fatalf("POST status = %d, want 200", code)
	}
	// The run stays open behind release: composer locked, second POST held.
	_, _, locked := get(t, srv, "/chat/t1?view=thread", true)
	mustContain(t, locked, `disabled`)
	if code, _ := postForm(t, srv, "/chat/t1/messages", url.Values{"text": {"again"}}, true); code != 200 {
		t.Fatalf("second POST status = %d, want 200 (held, not failed)", code)
	}
}

func TestExtendScopeRidesThread(t *testing.T) {
	a, err := agent.New(agent.Config{
		Name: "echo",
		Run: func(ictx agent.InvocationContext) iter.Seq2[*session.Event, error] {
			return func(yield func(*session.Event, error) bool) {
				if s, ok := adkruntime.ScopeFrom(ictx); ok {
					if id, ok := s.Get(scope.Segment("workspace")); !ok || id != "w1" {
						t.Errorf("in-run workspace = %q %v", id, ok)
					}
				} else {
					t.Error("no scope in run")
				}
				ev := session.NewEvent(ictx, ictx.InvocationID())
				ev.Author = "echo"
				ev.Content = &genai.Content{Role: "model", Parts: []*genai.Part{{Text: "hi"}}}
				yield(ev, nil)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := adkruntime.New(adkruntime.Config{
		AppName: "test", Agents: map[string]agent.Agent{"echo": a},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	c := chatagent.New(rt, "echo", chatagent.Options{
		Path:   "/chat/:thread",
		UserID: func(c *echo.Context) string { return "u1" },
		ExtendScope: func(c *echo.Context, threadID string, s scope.Scope) scope.Scope {
			return s.Enter(scope.Segment("workspace"), "w1")
		},
	})
	srv := serve(t, c)

	if code, _ := postForm(t, srv, "/chat/th-1/messages", url.Values{"text": {"hello"}}, true); code != 200 {
		t.Fatalf("POST status = %d, want 200", code)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, _, body := get(t, srv, "/chat/th-1?view=thread", true)
		if strings.Contains(body, "hi") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for reply")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
