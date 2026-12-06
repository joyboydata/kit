package chatagent_test

import (
	"context"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/joyboydata/kit/adkruntime"
	"github.com/joyboydata/kit/agui"
	"github.com/joyboydata/kit/hxecho/chatagent"
)

// exampleChat builds a throwaway runtime chat. The examples below only
// exercise construction (Resource paths, Tag/Head markup, StreamURL),
// so the stub agent never runs.
func exampleChat() *chatagent.Chat {
	a, err := agent.New(agent.Config{
		Name: "echo",
		Run: func(ictx agent.InvocationContext) iter.Seq2[*session.Event, error] {
			return func(yield func(*session.Event, error) bool) {
				ev := session.NewEvent(ictx, ictx.InvocationID())
				ev.Author = "echo"
				ev.Content = &genai.Content{Role: "model", Parts: []*genai.Part{{Text: "hi"}}}
				yield(ev, nil)
			}
		},
	})
	if err != nil {
		panic(err)
	}
	rt, err := adkruntime.New(adkruntime.Config{AppName: "test", Agents: map[string]agent.Agent{"echo": a}})
	if err != nil {
		panic(err)
	}
	return chatagent.New(rt, "echo", chatagent.Options{
		Path:   "/chat/:thread",
		UserID: func(c *echo.Context) string { return "u1" },
	})
}

func ExampleNew() {
	h := exampleChat()
	for _, r := range h.Resource() {
		fmt.Println(r.Path)
	}
	// Output:
	// /chat/:thread
	// /hxchat/:file
}

func ExampleChat_Tag() {
	h := exampleChat()
	e := echo.New()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/chat/abc", http.NoBody)
	ec := e.NewContext(req, httptest.NewRecorder())
	var b strings.Builder
	if err := h.Tag(ec, "abc").Render(context.Background(), &b); err != nil {
		panic(err)
	}
	fmt.Println(b.String()[:78])
	// Output:
	// <chat-thread thread="abc" prefix="abc" src="?view=thread" stream="abc/stream"
}

func ExampleChat_Head() {
	h := exampleChat()
	var b strings.Builder
	if err := h.Head().Render(context.Background(), &b); err != nil {
		panic(err)
	}
	fmt.Println(b.String())
	// Output:
	// <link rel="stylesheet" href="/hxchat/element.css"><script src="/hxchat/element.js" defer></script>
}

func ExampleChat_StreamURL() {
	h := exampleChat()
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
