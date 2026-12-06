package example_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/joyboydata/kit/hxecho/rest/example/demo"
	sandbox "github.com/joyboydata/kit/sandbox"
)

// TestServeWiring boots the real serve mount and asserts the tour:
// full page on direct visits, fragments on HTMX, dialog embed-only,
// add/swap, delete/hold, publish/redirect duality, error shapes, and
// a replaying stream.
func TestServeWiring(t *testing.T) {
	store := demo.NewMemStore()
	mount, seeds := demo.Build(store)
	env, err := sandbox.Start(mount,
		sandbox.WithSeeds(seeds, "full"),
		sandbox.WithDumpStateFn(func() any {
			return map[string]int{"notes": len(store.List())}
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	client := env.WebClient()

	get := func(target string, htmx bool) (int, string, http.Header) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, env.BaseURL+target, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body), resp.Header
	}

	post := func(target string, form url.Values, htmx bool) (int, string, http.Header) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, env.BaseURL+target, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body), resp.Header
	}

	// Direct visit: full page with shell, seeded notes, stream refs.
	code, body, _ := get("/notes", false)
	if code != http.StatusOK {
		t.Fatalf("GET /notes = %d", code)
	}
	for _, want := range []string{"<html>", "first note", `sse-connect="/notes/events"`, `sse-swap="clock"`, `hx-post="/notes/add"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("direct page missing %q", want)
		}
	}

	// HTMX visit: bare fragment, no shell.
	if code, body, _ := get("/notes?view=cards", true); code != http.StatusOK || strings.Contains(body, "<html>") {
		t.Fatalf("cards fragment = %d, shell leak = %v", code, strings.Contains(body, "<html>"))
	}

	// Unknown view 404s.
	if code, _, _ := get("/notes?view=bogus", true); code != http.StatusNotFound {
		t.Fatalf("bogus view = %d, want 404", code)
	}

	// Dialog is embed-only.
	if code, _, _ := get("/notes?view=dialog", false); code != http.StatusNotFound {
		t.Fatalf("dialog direct = %d, want 404", code)
	}
	if code, body, _ := get("/notes?view=dialog", true); code != http.StatusOK || !strings.Contains(body, `role="dialog"`) {
		t.Fatalf("dialog fragment = %d", code)
	}

	// Add swaps the updated list.
	if code, body, _ := post("/notes/add", url.Values{"text": {"fourth"}}, true); code != http.StatusOK || !strings.Contains(body, "fourth") {
		t.Fatalf("add = %d %q", code, body)
	}

	// Delete holds with an empty body.
	if code, body, _ := post("/notes/delete/n1", nil, true); code != http.StatusOK || body != "" {
		t.Fatalf("delete = %d %q, want empty Hold", code, body)
	}

	// Publish: HTMX gets HX-Redirect, direct gets 303.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, env.BaseURL+"/notes/publish", http.NoBody)
	req.Header.Set("HX-Request", "true")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.Header.Get("HX-Redirect") != "/notes?view=cards" {
		t.Fatalf("publish HTMX redirect = %q", resp.Header.Get("HX-Redirect"))
	}
	// Direct publish 303s; the shared client follows redirects, so check
	// with redirect following disabled.
	directOnly := *client
	directOnly.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	reqDirect, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, env.BaseURL+"/notes/publish", http.NoBody)
	respDirect, err := directOnly.Do(reqDirect)
	if err != nil {
		t.Fatal(err)
	}
	_ = respDirect.Body.Close()
	if respDirect.StatusCode != http.StatusSeeOther {
		t.Fatalf("publish direct = %d, want 303", respDirect.StatusCode)
	}

	// Locked is a 402 login redirect; boom is a 500 toast trigger.
	if code, _, _ := post("/notes/locked", nil, true); code != http.StatusPaymentRequired {
		t.Fatalf("locked = %d, want 402", code)
	}
	code, _, h := post("/notes/boom", nil, true)
	if code != http.StatusInternalServerError || !strings.Contains(h.Get("HX-Trigger"), "toast") {
		t.Fatalf("boom = %d trigger %q, want 500 + toast", code, h.Get("HX-Trigger"))
	}

	// Stream replays current state on connect.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, env.BaseURL+"/notes/events", http.NoBody)
	sse, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sse.Body.Close() }()
	buf := make([]byte, 4096)
	n, _ := sse.Body.Read(buf)
	out := string(buf[:n])
	if !strings.Contains(out, "event: clock") || !strings.Contains(out, "event: count") {
		t.Fatalf("stream replay missing regions: %q", out)
	}
	if !strings.Contains(out, "notes") {
		t.Fatalf("stream replay missing count frame: %q", out)
	}
}
