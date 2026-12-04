// Package demo builds the chatagent sandbox mount: one page route over the
// widget resource (single + double mount), a scripted agent (fail /
// slow / echo by message text), and reseedable seeds. The serve binary
// and the sandbox test share it so the browser rows and the Go gate
// can never drift apart.
package demo

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"iter"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/joyboydata/kit/adkruntime"
	"github.com/joyboydata/kit/agui"
	"github.com/joyboydata/kit/hxecho/chatagent"
	"github.com/joyboydata/kit/hxecho/rest"
	sandbox "github.com/joyboydata/kit/sandbox"
	"github.com/joyboydata/kit/scope"
)

const (
	// DemoUser is the single stamped user behind the demo mount. The
	// widget resolves it per request via Options.UserID; seeds build
	// the same scope so setup and serving read the same thread.
	DemoUser = "demo"
	// DemoAgent is the scripted agent mounted in the demo runtime.
	DemoAgent = "script"
)

// scriptRun answers from the invocation's user text: "fail" fails the
// run, "slow ..." streams three chunks over ~1s, anything else echoes
// fast. Behavior by composer text is the demo's whole contract (see
// example/cases.yaml), so the script keeps it verbatim.
func scriptRun(ictx agent.InvocationContext) iter.Seq2[*session.Event, error] {
	text := promptText(ictx.UserContent())
	return func(yield func(*session.Event, error) bool) {
		if text == "fail" || strings.HasPrefix(text, "fail ") {
			yield(nil, errors.New("model blew up"))
			return
		}
		if strings.HasPrefix(text, "slow") {
			for _, chunk := range []string{"one ", "two ", "three"} {
				select {
				case <-ictx.Done():
					return
				case <-time.After(300 * time.Millisecond):
				}
				if !yield(textEvent(ictx, "script", chunk), nil) {
					return
				}
			}
			return
		}
		yield(textEvent(ictx, "script", "echo: "+text), nil)
	}
}

// promptText concatenates the text parts of the invocation's user content.
func promptText(c *genai.Content) string {
	var b strings.Builder
	if c == nil {
		return ""
	}
	for _, p := range c.Parts {
		if p != nil {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// textEvent wraps one model text chunk as a session event.
func textEvent(ictx agent.InvocationContext, author, text string) *session.Event {
	ev := session.NewEvent(ictx, ictx.InvocationID())
	ev.Author = author
	ev.Content = &genai.Content{Role: "model", Parts: []*genai.Part{{Text: text}}}
	return ev
}

// Demo is the sandbox mount over a scripted runtime: seeds drive real
// runs through the widget's own backend, so setup and serving can never
// drift apart.
type Demo struct {
	RT    *adkruntime.Runtime
	svc   session.Service
	chat  *chatagent.Chat
	Mount sandbox.Mount
	Seeds map[string]func(ctx context.Context) error
}

// New builds the demo runtime, widget mount, and seeds.
func New() (*Demo, error) {
	a, err := agent.New(agent.Config{Name: DemoAgent, Run: scriptRun})
	if err != nil {
		return nil, err
	}
	svc := session.InMemoryService()
	rt, err := adkruntime.New(adkruntime.Config{
		AppName: "demo", Agents: map[string]agent.Agent{DemoAgent: a}, Sessions: svc,
	})
	if err != nil {
		return nil, err
	}
	h := chatagent.New(rt, DemoAgent, chatagent.Options{
		Path:   "/chat/:thread",
		UserID: func(c *echo.Context) string { return DemoUser },
	})
	d := &Demo{RT: rt, svc: svc, chat: h}
	d.Mount, d.Seeds = d.build()
	return d, nil
}

// threadScope is the demo's fixed identity for a thread: the stamped
// demo user, the demo app, the script agent, the named session.
func (d *Demo) threadScope(thread string) scope.Scope {
	return scope.ForUser(DemoUser).
		Enter(scope.KeyApp, d.RT.AppName()).
		Enter(scope.KeyAgent, DemoAgent).
		Enter(scope.KeySession, thread)
}

// reset wipes one thread. The runtime auto-vivifies it on next touch,
// so an "empty" seed is a delete, not a rebuild. Deleting a thread
// that was never touched is a no-op.
func (d *Demo) reset(ctx context.Context, thread string) error {
	err := d.svc.Delete(ctx, &session.DeleteRequest{AppName: d.RT.AppName(), UserID: DemoUser, SessionID: thread})
	if errors.Is(err, session.ErrNotFound) {
		return nil
	}
	return err
}

// run posts one user turn through the real backend and waits for the
// terminal, so seeds converge exactly like a browser would. Threads
// auto-vivify on first touch, like the widget itself.
func (d *Demo) run(ctx context.Context, thread, text string) error {
	sc := d.threadScope(thread)
	th, err := d.RT.OpenThread(ctx, sc)
	if err != nil {
		th, err = d.RT.CreateThreadWithID(ctx, sc)
		if err != nil {
			return err
		}
	}
	in := newInput(thread, text)
	if _, err := th.SendInput(ctx, in); err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		snap, err := th.Snapshot(ctx)
		if err != nil {
			return err
		}
		if !snap.Generating {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("demo: seed run never finished")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// newInput builds the run input for a seed turn. Seeds mint their own
// IDs, so a reseed that replays the same turns dedupes instead of
// doubling them.
func newInput(thread, text string) agui.RunInput {
	return agui.RunInput{
		ThreadID: thread,
		RunID:    "r-seed-" + mintSuffix(),
		Message:  agui.Message{ID: "m-seed-" + mintSuffix(), Role: "user", Text: text},
	}
}

// mintSuffix mints 8 random hex chars for seed IDs.
func mintSuffix() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("demo: rand: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// MessageCount reports the folded message count for a thread. The serve
// harness and the sandbox test use it for state dumps.
func (d *Demo) MessageCount(ctx context.Context, thread string) (int, error) {
	th, err := d.RT.OpenThread(ctx, d.threadScope(thread))
	if err != nil {
		return 0, err
	}
	msgs, err := th.Transcript(ctx)
	if err != nil {
		return 0, err
	}
	return len(msgs), nil
}

// build wires the page route over the widget resource plus the asset
// sibling, and returns the reseedable seeds.
func (d *Demo) build() (sandbox.Mount, map[string]func(ctx context.Context) error) {
	h := d.chat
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
			if err := h.Tag(c, tid, chatagent.WithTheme("comic")).Render(ctx, w); err != nil {
				return err
			}
			if two {
				if err := h.Tag(c, tid, chatagent.WithTheme("comic"), chatagent.WithPrefix(tid+"-b")).Render(ctx, w); err != nil {
					return err
				}
			}
			// THROWAWAY B-demo only: Enter-to-send (Shift+Enter = newline),
			// mirroring the builder's textarea onkeydown. Stock
			// DefaultComposerView has no key handling, so the production widget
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
		"full": func(ctx context.Context) error {
			if err := d.reset(ctx, "t1"); err != nil {
				return err
			}
			for i := 1; i <= 15; i++ {
				n := strconv.Itoa(i)
				if err := d.run(ctx, "t1", "question "+n+", lorem ipsum dolor sit amet"); err != nil {
					return err
				}
			}
			return nil
		},
		"empty": func(ctx context.Context) error {
			return d.reset(ctx, "t1")
		},
		"history": func(ctx context.Context) error {
			if err := d.reset(ctx, "t1"); err != nil {
				return err
			}
			return d.run(ctx, "t1", "hey")
		},
		"failed": func(ctx context.Context) error {
			if err := d.reset(ctx, "t1"); err != nil {
				return err
			}
			if err := d.run(ctx, "t1", "hey"); err != nil {
				return err
			}
			return d.run(ctx, "t1", "fail now")
		},
	}
	return sandbox.Mount{App: rest.App{Resources: []rest.Resource{res, h.Resource()[1]}}}, seeds
}
