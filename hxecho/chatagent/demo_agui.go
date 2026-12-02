package chatagent

import (
	"context"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/joyboydata/kit/agui"
)

// DemoAgui is a simulated Agui for trying the widget UX with no backend
// to run: NewDemoAgui plus Register is a working chat. Every SendInput
// plays one of five canned scripts, picked at random — each one tours a
// different widget capability (streaming, tool frames, reasoning, error)
// rather than answering anything real. In-memory only: restart wipes
// every thread, by design.
type DemoAgui struct {
	hub *eventHub
}

// NewDemoAgui returns a simulated Agui with an empty log.
func NewDemoAgui() *DemoAgui {
	return &DemoAgui{hub: newEventHub()}
}

// SendInput opens the run, appends the user turn, and plays a random
// script async. It returns before the run finishes; the stream carries
// the outcome.
func (d *DemoAgui) SendInput(ctx context.Context, in agui.RunInput) error {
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
	sent := drainInto(d.hub, in.ThreadID, runLog, 0)
	script := demoScripts[rand.IntN(len(demoScripts))]
	go runAsync(d.hub, ctx, in, em, runLog, sent, script)
	return nil
}

// Transcript returns the thread's entire event log, oldest first.
func (d *DemoAgui) Transcript(threadID string) []agui.Event {
	return d.hub.list(threadID)
}

// Stream yields the log snapshot first, then realtime updates, closing
// at the run terminal (or when ctx ends on disconnect).
func (d *DemoAgui) Stream(ctx context.Context, threadID string) (<-chan agui.Event, error) {
	return d.hub.stream(ctx, threadID)
}

// demoScript is one canned capability tour: text deltas, tool frames,
// reasoning, or a failure.
type demoScript func(ctx context.Context, in agui.RunInput, em *agui.Emitter) error

var demoScripts = []demoScript{
	demoEcho,     // short text in word-chunks: progressive rendering
	demoStory,    // long multi-chunk answer: sustained streaming
	demoTools,    // text + streamed tool call + closing text: tool frames
	demoThinking, // reasoning block, then the answer: reasoning fold
	demoOops,     // mid-run failure: error region + retry
}

func demoSleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func demoWriteChunks(ctx context.Context, em *agui.Emitter, id, text string) error {
	for _, w := range strings.Split(text, " ") {
		if err := demoSleep(ctx, 30*time.Millisecond); err != nil {
			return err
		}
		if err := em.WriteText(id, w+" "); err != nil {
			return err
		}
	}
	return nil
}

func demoEcho(ctx context.Context, in agui.RunInput, em *agui.Emitter) error {
	mid := "m-" + in.RunID
	if err := em.StartText(mid, "assistant"); err != nil {
		return err
	}
	if err := demoWriteChunks(ctx, em, mid, "echo: "+in.Message.Text); err != nil {
		return err
	}
	if err := em.EndText(mid); err != nil {
		return err
	}
	return em.FinishRun(nil, "demo")
}

func demoStory(ctx context.Context, in agui.RunInput, em *agui.Emitter) error {
	mid := "m-" + in.RunID
	if err := em.StartText(mid, "assistant"); err != nil {
		return err
	}
	const story = "here is the longer answer you asked about, streamed chunk by chunk " +
		"so the live regions keep swapping while the run is still open and " +
		"the composer stays locked until the terminal frame lands"
	for _, w := range strings.Split(story, " ") {
		if err := demoSleep(ctx, 60*time.Millisecond); err != nil {
			return err
		}
		if err := em.WriteText(mid, w+" "); err != nil {
			return err
		}
	}
	if err := em.EndText(mid); err != nil {
		return err
	}
	return em.FinishRun(nil, "demo")
}

func demoTools(ctx context.Context, in agui.RunInput, em *agui.Emitter) error {
	mid := "m-" + in.RunID
	tid := "t-" + in.RunID
	if err := em.StartText(mid, "assistant"); err != nil {
		return err
	}
	if err := demoWriteChunks(ctx, em, mid, "let me look that up for you"); err != nil {
		return err
	}
	if err := em.StartTool(mid, tid, "read_file"); err != nil {
		return err
	}
	for _, arg := range []string{`{"path":`, ` "notes.txt"}`} {
		if err := demoSleep(ctx, 80*time.Millisecond); err != nil {
			return err
		}
		if err := em.WriteArgs(tid, arg); err != nil {
			return err
		}
	}
	if err := em.EndTool(tid); err != nil {
		return err
	}
	if err := em.ToolResult(mid, tid, "notes.txt says hello back"); err != nil {
		return err
	}
	if err := demoWriteChunks(ctx, em, mid, "and that is what the file said"); err != nil {
		return err
	}
	if err := em.EndText(mid); err != nil {
		return err
	}
	return em.FinishRun(nil, "demo")
}

func demoThinking(ctx context.Context, in agui.RunInput, em *agui.Emitter) error {
	mid := "m-" + in.RunID
	rid := "r-" + in.RunID
	if err := em.StartReasoning(rid); err != nil {
		return err
	}
	for _, w := range strings.Split("considering the question from every angle", " ") {
		if err := demoSleep(ctx, 70*time.Millisecond); err != nil {
			return err
		}
		if err := em.WriteReasoning(rid, w+" "); err != nil {
			return err
		}
	}
	if err := em.EndReasoning(rid); err != nil {
		return err
	}
	if err := em.StartText(mid, "assistant"); err != nil {
		return err
	}
	if err := demoWriteChunks(ctx, em, mid, "thought about it, and the answer is yes"); err != nil {
		return err
	}
	if err := em.EndText(mid); err != nil {
		return err
	}
	return em.FinishRun(nil, "demo")
}

func demoOops(ctx context.Context, in agui.RunInput, em *agui.Emitter) error {
	mid := "m-" + in.RunID
	if err := em.StartText(mid, "assistant"); err != nil {
		return err
	}
	if err := demoWriteChunks(ctx, em, mid, "this one is about to fall over"); err != nil {
		return err
	}
	return em.FailRun("demo blew up on purpose — hit retry", "E_DEMO")
}

// eventHub is an in-memory agui event log with broadcast: the shared
// mechanics behind Transcript (list) and Stream (snapshot-first, then
// live, closing at the run terminal).
type eventHub struct {
	mu     sync.Mutex
	events map[string][]agui.Event
	subs   map[string]map[chan struct{}]struct{}
}

func newEventHub() *eventHub {
	return &eventHub{events: map[string][]agui.Event{}, subs: map[string]map[chan struct{}]struct{}{}}
}

func (h *eventHub) append(threadID string, e agui.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e.ThreadID = threadID
	e.Seq = int64(len(h.events[threadID])) + 1
	h.events[threadID] = append(h.events[threadID], e)
	for ch := range h.subs[threadID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (h *eventHub) list(threadID string) []agui.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]agui.Event(nil), h.events[threadID]...)
}

func (h *eventHub) stream(ctx context.Context, threadID string) (<-chan agui.Event, error) {
	h.mu.Lock()
	ch := make(chan struct{}, 8)
	if h.subs[threadID] == nil {
		h.subs[threadID] = map[chan struct{}]struct{}{}
	}
	h.subs[threadID][ch] = struct{}{}
	snap := append([]agui.Event(nil), h.events[threadID]...)
	h.mu.Unlock()

	unsub := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs[threadID], ch)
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
				h.mu.Lock()
				evs := h.events[threadID]
				var fresh []agui.Event
				if sent < len(evs) {
					fresh = append([]agui.Event(nil), evs[sent:]...)
					sent = len(evs)
				}
				term := isTerminal(evs)
				h.mu.Unlock()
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

// runAsync drains the opening writes, then executes the script while
// forwarding its log into the hub. A returned error becomes FailRun
// when the script left the run open, so every run ends terminal.
func runAsync(h *eventHub, ctx context.Context, in agui.RunInput, em *agui.Emitter, runLog *agui.Log, sent int, script demoScript) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		flush := func() {
			sent = drainInto(h, in.ThreadID, runLog, sent)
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
	}()
	if err := script(ctx, in, em); err != nil {
		_ = em.FailRun(err.Error(), "E_RUNNER")
	}
	close(done)
	wg.Wait()
	drainInto(h, in.ThreadID, runLog, sent)
}

func drainInto(h *eventHub, threadID string, runLog *agui.Log, sent int) int {
	evs := runLog.List()
	if sent > len(evs) {
		sent = len(evs)
	}
	for _, e := range evs[sent:] {
		h.append(threadID, e)
		sent++
	}
	return sent
}

func isTerminal(evs []agui.Event) bool {
	if len(evs) == 0 {
		return false
	}
	last := evs[len(evs)-1].Type
	return last == agui.EventRunFinished || last == agui.EventRunError
}
