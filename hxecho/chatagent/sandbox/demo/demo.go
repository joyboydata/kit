// Package demo builds the chatagent sandbox mount: one page route over the
// widget resource (single + double mount), a scripted runner (fail /
// slow / echo by message text), and reseedable seeds. The serve binary
// and the sandbox test share it so the browser rows and the Go gate
// can never drift apart.
package demo

import (
	"context"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"

	"github.com/joyboydata/kit/agui"
	"github.com/joyboydata/kit/hxecho/chatagent"
	"github.com/joyboydata/kit/hxecho/rest"
	sandbox "github.com/joyboydata/kit/sandbox"
)

// MemStore is an in-memory Store with Reset for reseed.
type MemStore struct {
	mu     sync.Mutex
	events map[string][]agui.Event
	subs   map[string]map[chan struct{}]struct{}
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore {
	return &MemStore{events: map[string][]agui.Event{}, subs: map[string]map[chan struct{}]struct{}{}}
}

// Reset wipes all threads. The Chat keeps the pointer, so seeds reset
// without rebuilding the mount.
func (s *MemStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = map[string][]agui.Event{}
}

// Append stores the event and signals subscribers non-blockingly.
func (s *MemStore) Append(threadID string, e agui.Event) (agui.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.ThreadID = threadID
	e.Seq = int64(len(s.events[threadID])) + 1
	s.events[threadID] = append(s.events[threadID], e)
	for ch := range s.subs[threadID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return e, nil
}

// List returns the thread log in Seq order.
func (s *MemStore) List(threadID string) []agui.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agui.Event(nil), s.events[threadID]...)
}

// Subscribe returns a channel signaled on every Append.
func (s *MemStore) Subscribe(threadID string) (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan struct{}, 8)
	if s.subs[threadID] == nil {
		s.subs[threadID] = map[chan struct{}]struct{}{}
	}
	s.subs[threadID][ch] = struct{}{}
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs[threadID], ch)
	}
}

// ScriptRunner picks behavior by message text: "fail" fails the run,
// "slow ..." streams three chunks over ~1s, anything else echoes fast.
type ScriptRunner struct{}

// Run executes one scripted turn.
func (ScriptRunner) Run(ctx context.Context, in agui.RunInput, em *agui.Emitter) error {
	mid := "m-" + in.RunID
	if in.Message.Text == "fail" || strings.HasPrefix(in.Message.Text, "fail ") {
		return em.FailRun("model blew up", "E_MODEL")
	}
	if err := em.StartText(mid, "assistant"); err != nil {
		return err
	}
	if strings.HasPrefix(in.Message.Text, "slow") {
		for _, chunk := range []string{"one ", "two ", "three"} {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
			if err := em.WriteText(mid, chunk); err != nil {
				return err
			}
		}
	} else if err := em.WriteText(mid, "echo: "+in.Message.Text); err != nil {
		return err
	}
	if err := em.EndText(mid); err != nil {
		return err
	}
	return em.FinishRun(nil, "stub")
}

// SeedTurn appends one finished user/assistant turn to the thread.
func SeedTurn(s *MemStore, thread, user, assistant string) {
	l := agui.NewLog(thread)
	em := agui.NewEmitter(l)
	_ = em.StartRun(agui.RunInput{ThreadID: thread, RunID: "r-seed", Message: agui.Message{ID: "m-seed-u", Role: "user", Text: user}})
	_ = em.StartText("m-seed-u", "user")
	_ = em.WriteText("m-seed-u", user)
	_ = em.EndText("m-seed-u")
	_ = em.StartText("m-seed-a", "assistant")
	_ = em.WriteText("m-seed-a", assistant)
	_ = em.EndText("m-seed-a")
	_ = em.FinishRun(nil, "stub")
	for _, e := range l.List() {
		_, _ = s.Append(thread, e)
	}
}

// SeedFailed appends history plus a RUN_ERROR terminal.
func SeedFailed(s *MemStore, thread string) {
	SeedTurn(s, thread, "hey", "hello back")
	l := agui.NewLog(thread)
	em := agui.NewEmitter(l)
	_ = em.StartRun(agui.RunInput{ThreadID: thread, RunID: "r-bad", Message: agui.Message{ID: "m-bad", Role: "user", Text: "boom"}})
	_ = em.FailRun("model blew up", "E_MODEL")
	for _, e := range l.List() {
		if e.Type == agui.EventRunStarted || e.Type == agui.EventRunError {
			_, _ = s.Append(thread, e)
		}
	}
}

// Backend serves the widget trio over a MemStore: SendInput opens the
// run and executes the script async, Transcript reads the log, Stream
// replays the snapshot first and then live events, closing at the run
// terminal.
type Backend struct{ store *MemStore }

// NewBackend wraps the demo store as a chatagent Backend.
func NewBackend(store *MemStore) *Backend { return &Backend{store: store} }

// SendInput opens the run, appends the user turn, and executes the
// script async. The POST returns before the run finishes.
func (b *Backend) SendInput(ctx context.Context, in agui.RunInput) error {
	runLog := agui.NewLog(in.ThreadID)
	em := agui.NewEmitter(runLog)
	if err := em.StartRun(in); err != nil {
		return err
	}
	if err := em.StartText(in.Message.ID, "user"); err != nil {
		return err
	}
	if err := em.WriteText(in.Message.ID, in.Message.Text); err != nil {
		return err
	}
	if err := em.EndText(in.Message.ID); err != nil {
		return err
	}
	sent := b.drain(in.ThreadID, runLog, 0)
	go b.execute(ctx, in, em, runLog, sent)
	return nil
}

// Transcript returns the thread's entire log, oldest first.
func (b *Backend) Transcript(threadID string) []agui.Event {
	return b.store.List(threadID)
}

// Stream yields the snapshot first, then realtime updates, closing at
// the run terminal. Snapshot and subscribe happen under one lock, so
// no event falls between them.
func (b *Backend) Stream(ctx context.Context, threadID string) (<-chan agui.Event, error) {
	s := b.store
	s.mu.Lock()
	ch := make(chan struct{}, 8)
	if s.subs[threadID] == nil {
		s.subs[threadID] = map[chan struct{}]struct{}{}
	}
	s.subs[threadID][ch] = struct{}{}
	snap := append([]agui.Event(nil), s.events[threadID]...)
	s.mu.Unlock()

	unsub := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs[threadID], ch)
	}
	out := make(chan agui.Event, len(snap)+16)
	for _, e := range snap {
		out <- e
	}
	if isTerminal(snap) {
		close(out)
		unsub()
		return out, nil
	}
	go func() {
		defer close(out)
		defer unsub()
		sent := len(snap)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ch:
				s.mu.Lock()
				evs := s.events[threadID]
				var fresh []agui.Event
				if sent < len(evs) {
					fresh = append([]agui.Event(nil), evs[sent:]...)
					sent = len(evs)
				}
				term := isTerminal(evs)
				s.mu.Unlock()
				for _, e := range fresh {
					select {
					case out <- e:
					case <-ctx.Done():
						return
					}
				}
				if term {
					return
				}
			}
		}
	}()
	return out, nil
}

func isTerminal(evs []agui.Event) bool {
	if len(evs) == 0 {
		return false
	}
	last := evs[len(evs)-1].Type
	return last == agui.EventRunFinished || last == agui.EventRunError
}

func (b *Backend) execute(ctx context.Context, in agui.RunInput, em *agui.Emitter, runLog *agui.Log, sent int) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		b.forward(in.ThreadID, runLog, done, sent)
	}()
	if err := (ScriptRunner{}).Run(ctx, in, em); err != nil {
		_ = em.FailRun(err.Error(), "E_RUNNER")
	}
	close(done)
	wg.Wait()
}

func (b *Backend) drain(threadID string, runLog *agui.Log, sent int) int {
	evs := runLog.List()
	if sent > len(evs) {
		sent = len(evs)
	}
	for _, e := range evs[sent:] {
		_, _ = b.store.Append(threadID, e)
		sent++
	}
	return sent
}

func (b *Backend) forward(threadID string, runLog *agui.Log, done <-chan struct{}, sent int) {
	flush := func() {
		sent = b.drain(threadID, runLog, sent)
	}
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-done:
			flush()
			return
		case <-t.C:
			flush()
		}
	}
}

// Build returns the sandbox mount plus seeds. The page representation
// rides the widget resource, so relative Tag URLs resolve; the asset
// sibling mounts beside it with a nil layout.
func Build(store *MemStore) (sandbox.Mount, map[string]func(ctx context.Context) error) {
	h := chatagent.New(NewBackend(store), chatagent.Options{Path: "/chat/:thread"})

	page := rest.Representation{Name: "", Handler: func(c *echo.Context) (templ.Component, error) {
		tid := c.Param("thread")
		two := c.QueryParam("two") != ""
		return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
			if _, err := io.WriteString(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><title>chatagent demo</title>`); err != nil {
				return err
			}
			if err := h.Head().Render(ctx, w); err != nil {
				return err
			}
			// THROWAWAY B-demo only: apliq comic skin over stock markup.
			if _, err := io.WriteString(w, `<link rel="stylesheet" href="http://127.0.0.1:8090/apliq-theme.css">`); err != nil {
				return err
			}
			if _, err := io.WriteString(w, `</head><body>`); err != nil {
				return err
			}
			if err := h.Tag(tid, chatagent.WithTheme("comic")).Render(ctx, w); err != nil {
				return err
			}
			if two {
				if err := h.Tag(tid, chatagent.WithTheme("comic"), chatagent.WithPrefix(tid+"-b")).Render(ctx, w); err != nil {
					return err
				}
			}
			// THROWAWAY B-demo only: Enter-to-send (Shift+Enter = newline),
			// mirroring the builder's textarea onkeydown. Stock
			// DefaultComposerView has no key handling — production widget
			// needs this in element.js or the composer slot.
			if _, err := io.WriteString(w, `<script>document.addEventListener('keydown',function(e){var t=e.target;if(t&&t.name==='text'&&t.tagName==='TEXTAREA'&&e.key==='Enter'&&!e.shiftKey){e.preventDefault();var f=t.closest('form');if(f)f.requestSubmit();}});</script>`); err != nil {
				return err
			}
			// THROWAWAY B-demo only: auto-scroll. Tracks per-thread
			// near-bottom; MutationObserver on frame swaps sticks to bottom
			// only if the user was already there (never yanks them up).
			if _, err := io.WriteString(w, `<script>(function(){var TH=120;document.querySelectorAll('chat-thread').forEach(function(thread){var near=true;function box(){return thread.querySelector('[data-chat-region="messages"]');}thread.addEventListener('scroll',function(e){var b=box();if(b&&e.target===b){near=b.scrollHeight-b.scrollTop-b.clientHeight<TH;}},true);function stick(){var b=box();if(b&&near){b.scrollTop=b.scrollHeight;}}new MutationObserver(stick).observe(thread,{childList:true,subtree:true});requestAnimationFrame(stick);setTimeout(stick,400);});})();</script>`); err != nil {
				return err
			}
			if _, err := io.WriteString(w, `<script>(function(){document.querySelectorAll('chat-thread').forEach(function(thread){thread.addEventListener('submit',function(e){var f=e.target;if(!(f instanceof HTMLFormElement))return;var fd=new FormData(f);var text=(fd.get('text')||'').toString().trim();if(!text)return;var box=thread.querySelector('[data-chat-region="messages"]');if(box){var div=document.createElement('div');div.className='hxchat-msg';div.setAttribute('data-role','user');div.setAttribute('data-pending','');var pa=document.createElement('p');pa.textContent=text;div.appendChild(pa);box.appendChild(div);box.scrollTop=box.scrollHeight;}var ta=f.querySelector('textarea[name="text"]');if(ta)setTimeout(function(){ta.value='';},0);},true);});})();</script>`); err != nil {
				return err
			}
			_, err := io.WriteString(w, `</body></html>`)
			return err
		}), nil
	}}

	widget := h.Resource()[0]
	res := rest.Resource{
		Path:            widget.Path,
		Representations: append([]rest.Representation{page}, widget.Representations...),
		Mutations:       widget.Mutations,
		Streams:         widget.Streams,
	}

	seeds := map[string]func(ctx context.Context) error{
		"full": func(context.Context) error {
			store.Reset()
			for i := 1; i <= 15; i++ {
				n := strconv.Itoa(i)
				l := agui.NewLog("t1")
				em := agui.NewEmitter(l)
				rid, uid, aid := "r-seed-"+n, "m-seed-u-"+n, "m-seed-a-"+n
				_ = em.StartRun(agui.RunInput{ThreadID: "t1", RunID: rid, Message: agui.Message{ID: uid, Role: "user", Text: "question " + n}})
				_ = em.StartText(uid, "user")
				_ = em.WriteText(uid, "question "+n+" — lorem ipsum dolor sit amet")
				_ = em.EndText(uid)
				_ = em.StartText(aid, "assistant")
				_ = em.WriteText(aid, "answer "+n+" — consectetur adipiscing elit, sed do eiusmod tempor")
				_ = em.EndText(aid)
				_ = em.FinishRun(nil, "stub")
				for _, e := range l.List() {
					_, _ = store.Append("t1", e)
				}
			}
			return nil
		},
		"empty": func(context.Context) error {
			store.Reset()
			return nil
		},
		"history": func(context.Context) error {
			store.Reset()
			SeedTurn(store, "t1", "hey", "hello back")
			return nil
		},
		"failed": func(context.Context) error {
			store.Reset()
			SeedFailed(store, "t1")
			return nil
		},
	}
	return sandbox.Mount{App: rest.App{Resources: []rest.Resource{res, h.Resource()[1]}}}, seeds
}
