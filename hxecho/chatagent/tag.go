package chatagent

import (
	"context"
	"html"
	"io"
	"net/url"
	"strings"

	"github.com/a-h/templ"

	agui "github.com/joyboydata/kit/agui"
)

// TagOption configures one Tag placement. The thread ID is the only
// required argument; everything else is an option.
type TagOption func(*tagConfig)

type tagConfig struct {
	prefix string
	theme  string
}

// WithPrefix scopes the mount's region IDs. Needed only when two mounts
// share one thread on a page. Defaults to the sanitized thread ID.
func WithPrefix(prefix string) TagOption {
	return func(c *tagConfig) { c.prefix = prefix }
}

// WithTheme sets the element's CSS hook. Defaults to Options.Theme;
// empty means stock styling.
func WithTheme(theme string) TagOption {
	return func(c *tagConfig) { c.theme = theme }
}

func (c *Chat) tagMount(threadID string, opts []TagOption) Mount {
	var cfg tagConfig
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.prefix == "" {
		cfg.prefix = SanitizePrefix(threadID)
	}
	if cfg.theme == "" {
		cfg.theme = c.opts.Theme
	}
	return Mount{ThreadID: threadID, Prefix: cfg.prefix, Theme: cfg.theme}
}

// Tag renders one placement: a <chat-thread> carrying the thread,
// prefix, theme, and relative src/stream/post URLs, with the current
// thread HTML as its light-DOM children for pre-JS paint. Render it on
// a page served from Options.Path so the relative URLs resolve.
func (c *Chat) Tag(threadID string, opts ...TagOption) templ.Component {
	m := c.tagMount(threadID, opts)
	backend := c.backend
	render := func(ctx context.Context, w io.Writer, m Mount, msgs []agui.Message) error {
		return c.renderThread(m, msgs, false, RunState{Phase: PhaseIdle}, nil).Render(ctx, w)
	}
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		msgs := agui.Fold(backend.Transcript(m.ThreadID))
		var b strings.Builder
		b.WriteString(`<chat-thread thread="`)
		b.WriteString(html.EscapeString(m.ThreadID))
		b.WriteString(`" prefix="`)
		b.WriteString(html.EscapeString(m.Prefix))
		b.WriteString(`"`)
		if m.Theme != "" {
			b.WriteString(` theme="`)
			b.WriteString(html.EscapeString(m.Theme))
			b.WriteString(`"`)
		}
		b.WriteString(` src="?view=thread" stream="`)
		b.WriteString(html.EscapeString(streamRef(m)))
		b.WriteString(`" post="`)
		b.WriteString(html.EscapeString(postRef(m)))
		b.WriteString(`">`)
		if _, err := io.WriteString(w, b.String()); err != nil {
			return err
		}
		if err := render(ctx, w, m, msgs); err != nil {
			return err
		}
		_, err := io.WriteString(w, `</chat-thread>`)
		return err
	})
}

// Head renders the one-time asset includes: the stylesheet and the
// element definition. Emit once per page, typically beside the layout
// head; Tag instances share it.
func (c *Chat) Head() templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w,
			`<link rel="stylesheet" href="`+assetCSS+`">`+
				`<script src="`+assetJS+`" defer></script>`)
		return err
	})
}

// StreamURL returns the stream URL relative to the page, matching the
// stream attribute Tag renders. The element appends ?hxchatns= per
// instance for frame isolation.
func (c *Chat) StreamURL(threadID string, opts ...TagOption) string {
	return streamRef(c.tagMount(threadID, opts))
}

// streamRef and postRef re-anchor the thread segment so the refs resolve
// to the resource path from the canonical page URL (see postAction).
func streamRef(m Mount) string {
	if m.ThreadID == "" {
		return "stream"
	}
	return url.PathEscape(m.ThreadID) + "/stream"
}

func postRef(m Mount) string {
	if m.ThreadID == "" {
		return "messages"
	}
	return url.PathEscape(m.ThreadID) + "/messages"
}
