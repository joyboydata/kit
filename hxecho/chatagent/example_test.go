package chatagent_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/a-h/templ"

	"github.com/joyboydata/kit/agui"
	"github.com/joyboydata/kit/hxecho/chatagent"
)

// stubBackend is a minimal in-memory Backend for the examples.
// SendInput answers inline; Transcript reads the log; Stream is empty.
type stubBackend struct {
	mu     sync.Mutex
	events map[string][]agui.Event
}

func newStubBackend() *stubBackend { return &stubBackend{events: map[string][]agui.Event{}} }

func (s *stubBackend) SendInput(ctx context.Context, in agui.RunInput) error {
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
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events[in.ThreadID] = append(s.events[in.ThreadID], runLog.List()...)
	return nil
}

func (s *stubBackend) Transcript(threadID string) []agui.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agui.Event(nil), s.events[threadID]...)
}

func (s *stubBackend) Stream(ctx context.Context, threadID string) (<-chan agui.Event, error) {
	out := make(chan agui.Event)
	close(out)
	return out, nil
}

func ExampleNew() {
	h := chatagent.New(newStubBackend(), chatagent.Options{Path: "/chat/:thread"})
	for _, r := range h.Resource() {
		fmt.Println(r.Path)
	}
	// Output:
	// /chat/:thread
	// /hxchat/:file
}

func ExampleChat_Tag() {
	h := chatagent.New(newStubBackend(), chatagent.Options{Path: "/chat/:thread"})
	var b strings.Builder
	if err := h.Tag("abc").Render(context.Background(), &b); err != nil {
		panic(err)
	}
	fmt.Println(b.String()[:78])
	// Output:
	// <chat-thread thread="abc" prefix="abc" src="?view=thread" stream="abc/stream"
}

func ExampleChat_Head() {
	h := chatagent.New(newStubBackend(), chatagent.Options{Path: "/chat/:thread"})
	var b strings.Builder
	if err := h.Head().Render(context.Background(), &b); err != nil {
		panic(err)
	}
	fmt.Println(b.String())
	// Output:
	// <link rel="stylesheet" href="/hxchat/element.css"><script src="/hxchat/element.js" defer></script>
}

func ExampleChat_StreamURL() {
	h := chatagent.New(newStubBackend(), chatagent.Options{Path: "/chat/:thread"})
	fmt.Println(h.StreamURL("abc"))
	// Output:
	// abc/stream
}

// ExampleDefaultMessageView_wrap shows the slot override model: decorate
// the Default, never reimplement it. Unset slots stay stock; a set slot
// wraps the stock renderer and the thread picks it up per message.
func ExampleDefaultMessageView_wrap() {
	decorated := func(m chatagent.Mount, msg agui.Message) templ.Component {
		inner := chatagent.DefaultMessageView(m, msg)
		return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
			if _, err := io.WriteString(w, `<section class="wrap">`); err != nil {
				return err
			}
			if err := inner.Render(ctx, w); err != nil {
				return err
			}
			_, err := io.WriteString(w, `</section>`)
			return err
		})
	}
	var b strings.Builder
	msg := agui.Message{ID: "m1", Role: "user", Text: "hi"}
	if err := decorated(chatagent.Mount{ThreadID: "abc"}, msg).Render(context.Background(), &b); err != nil {
		panic(err)
	}
	fmt.Println(b.String())
	// Output:
	// <section class="wrap"><div class="hxchat-msg" data-role="user" data-message-id="m1"><p>hi</p></div></section>
}
