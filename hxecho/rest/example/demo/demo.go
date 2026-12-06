// Package demo builds the rest sandbox mount: a notes app touring the
// framework — named views, an EmbedOnly dialog, mutations returning
// SwapWith/Hold/RedirectTo, error shapes, and a two-region stream —
// plus reseedable seeds. The serve binary and the sandbox test share
// it so the browser rows and the Go gate can never drift apart.
package demo

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"

	"github.com/joyboydata/kit/hxecho/rest"
	sandbox "github.com/joyboydata/kit/sandbox"
)

// Note is one demo row.
type Note struct {
	ID   string
	Text string
}

// MemStore is an in-memory note list with broadcast for streams.
type MemStore struct {
	mu    sync.Mutex
	notes []Note
	next  int
	subs  map[chan struct{}]struct{}
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore {
	return &MemStore{subs: map[chan struct{}]struct{}{}}
}

// Reset wipes the notes. Seeds reset without rebuilding the mount.
func (s *MemStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes = nil
	s.next = 0
}

// Add appends a note and wakes stream subscribers.
func (s *MemStore) Add(text string) Note {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	n := Note{ID: fmt.Sprintf("n%d", s.next), Text: text}
	s.notes = append(s.notes, n)
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return n
}

// Delete removes a note by ID and wakes stream subscribers.
func (s *MemStore) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.notes[:0]
	for _, n := range s.notes {
		if n.ID != id {
			kept = append(kept, n)
		}
	}
	s.notes = kept
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// List returns the notes in insertion order.
func (s *MemStore) List() []Note {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Note(nil), s.notes...)
}

// Subscribe returns a channel signaled on every Add/Delete.
func (s *MemStore) Subscribe() (wake <-chan struct{}, cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan struct{}, 8)
	s.subs[ch] = struct{}{}
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, ch)
	}
}

// shell is the demo Layout: full document with the documented client
// contract — htmx plus the SSE extension, a toast container, and the
// responseError listener. Fragments skip all of it.
func shell(c *echo.Context, body templ.Component) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		if _, err := io.WriteString(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><title>rest demo</title>`+
			`<script src="https://unpkg.com/htmx.org@2.0.8/dist/htmx.min.js"></script>`+
			`<script src="https://cdn.jsdelivr.net/npm/htmx-ext-sse@2.2.4"></script>`+
			`</head><body><div id="toast-container"></div><nav><a href="/notes">Notes</a></nav><main id="main">`); err != nil {
			return err
		}
		if err := body.Render(ctx, w); err != nil {
			return err
		}
		_, err := io.WriteString(w, `</main><script>
document.body.addEventListener('htmx:responseError', function (evt) {
	showToast('Something failed (' + evt.detail.xhr.status + '). Try again.', 'error');
	evt.detail.elt.closest('form')?.querySelectorAll('textarea,button,input').forEach(function (el) { el.disabled = false; });
});
function showToast(message, type) {
	var t = document.createElement('div');
	t.className = 'toast toast--' + (type || 'info');
	t.textContent = message;
	document.getElementById('toast-container').appendChild(t);
	setTimeout(function () { t.remove(); }, 4000);
}
document.body.addEventListener('htmx:trigger', function (evt) {
	try { var d = JSON.parse(evt.detail.value); if (d.toast) showToast(d.toast, 'error'); } catch (e) {}
});
</script></body></html>`)
		return err
	})
}

func text(s string) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w, html.EscapeString(s))
		return err
	})
}

func listBody(notes []Note) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		var b strings.Builder
		b.WriteString(`<div id="notes-list" hx-ext="sse" sse-connect="/notes/events">`)
		b.WriteString(`<div id="notes-clock" sse-swap="clock"></div>`)
		b.WriteString(`<div id="notes-count" sse-swap="count"></div>`)
		b.WriteString(`<ul>`)
		for _, n := range notes {
			b.WriteString(`<li id="note-` + html.EscapeString(n.ID) + `">` + html.EscapeString(n.Text) +
				` <button hx-post="/notes/delete/` + html.EscapeString(n.ID) + `" hx-swap="delete">delete</button></li>`)
		}
		b.WriteString(`</ul>`)
		b.WriteString(`<form hx-post="/notes/add" hx-target="#notes-list" hx-swap="outerHTML">` +
			`<input name="text" placeholder="new note"><button>Add</button></form>`)
		b.WriteString(`<button hx-post="/notes/publish">Publish</button>`)
		b.WriteString(`</div>`)
		_, err := io.WriteString(w, b.String())
		return err
	})
}

func cardsBody(notes []Note) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		var b strings.Builder
		b.WriteString(`<div id="notes-cards">`)
		for _, n := range notes {
			b.WriteString(`<section class="card"><h2>` + html.EscapeString(n.Text) + `</h2></section>`)
		}
		b.WriteString(`</div>`)
		_, err := io.WriteString(w, b.String())
		return err
	})
}

func dialogBody() templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w, `<div id="note-dialog" role="dialog">`+
			`<form hx-post="/notes/add" hx-target="#notes-list" hx-swap="outerHTML">`+
			`<input name="text" placeholder="new note"><button>Add</button></form></div>`)
		return err
	})
}

// Build returns the sandbox mount plus seeds. The page is plain rest:
// representations for list/cards/dialog, mutations for add/delete/
// publish, error shapes on locked/boom, and a clock+count stream.
func Build(store *MemStore) (mount sandbox.Mount, seeds map[string]func(ctx context.Context) error) {
	notes := rest.Resource{
		Path: "/notes",
		Representations: []rest.Representation{
			{Name: "", Handler: func(c *echo.Context) (templ.Component, error) {
				return listBody(store.List()), nil
			}},
			{Name: "cards", Handler: func(c *echo.Context) (templ.Component, error) {
				return cardsBody(store.List()), nil
			}},
			{Name: "dialog", EmbedOnly: true, Handler: func(c *echo.Context) (templ.Component, error) {
				return dialogBody(), nil
			}},
		},
		Mutations: []rest.Mutation{
			{Path: "add", Handler: func(c *echo.Context) (templ.Component, error) {
				text := strings.TrimSpace(c.FormValue("text"))
				if text == "" {
					return nil, rest.E(http.StatusBadRequest, "text is required")
				}
				store.Add(text)
				return rest.SwapWith(listBody(store.List())), nil
			}},
			{Path: "delete/:id", Handler: func(c *echo.Context) (templ.Component, error) {
				store.Delete(c.Param("id"))
				return rest.Hold(), nil
			}},
			{Path: "publish", Handler: func(c *echo.Context) (templ.Component, error) {
				return rest.RedirectTo("/notes?view=cards"), nil
			}},
			{Path: "locked", Handler: func(c *echo.Context) (templ.Component, error) {
				return nil, rest.E(http.StatusPaymentRequired, "plus only")
			}},
			{Path: "boom", Handler: func(c *echo.Context) (templ.Component, error) {
				return nil, rest.E(http.StatusInternalServerError, "boom")
			}},
		},
		Streams: []rest.Stream{
			{
				Path:   "events",
				Replay: true,
				Events: []rest.Event{
					{
						Name: "clock",
						Subscribe: func(c *echo.Context) (<-chan struct{}, func()) {
							ch := make(chan struct{}, 1)
							done := make(chan struct{})
							t := time.NewTicker(time.Second)
							go func() {
								defer t.Stop()
								for {
									select {
									case <-done:
										return
									case <-t.C:
										select {
										case ch <- struct{}{}:
										default:
										}
									}
								}
							}()
							return ch, func() { close(done) }
						},
						Resolve: func(c *echo.Context) []rest.Fired {
							return []rest.Fired{{Name: "clock", Component: text(time.Now().Format("15:04:05"))}}
						},
					},
					{
						Name:      "count",
						Subscribe: func(c *echo.Context) (<-chan struct{}, func()) { return store.Subscribe() },
						Resolve: func(c *echo.Context) []rest.Fired {
							return []rest.Fired{{Name: "count", Component: text(fmt.Sprintf("%d notes", len(store.List())))}}
						},
					},
				},
			},
		},
	}

	seeds = map[string]func(ctx context.Context) error{
		"full": func(context.Context) error {
			store.Reset()
			store.Add("first note")
			store.Add("second note")
			store.Add("third note")
			return nil
		},
		"empty": func(context.Context) error {
			store.Reset()
			return nil
		},
	}
	return sandbox.Mount{App: rest.App{Layout: shell, Resources: []rest.Resource{notes}}}, seeds
}
