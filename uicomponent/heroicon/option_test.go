package heroicon

import (
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
)

func render(t *testing.T, c templ.Component) string {
	t.Helper()
	var b strings.Builder
	if err := c.Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Default render preserves the old wire exactly, plus explicit 24px
// sizing and the decorative aria-hidden default.
func TestDefaultRender(t *testing.T) {
	out := render(t, Bell(WithClass("nav-icon")))
	for _, want := range []string{`class="nav-icon"`, `width="24"`, `height="24"`, `aria-hidden="true"`, `<path`} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "role=") || strings.Contains(out, "<title>") {
		t.Fatalf("default render should carry no accessible name:\n%s", out)
	}
	if got := render(t, Bell()); !strings.Contains(got, `class=""`) {
		t.Fatalf("empty class should render an empty class attribute:\n%s", got)
	}
}

// Options compose: size, appended classes, stroke, and label.
func TestOptions(t *testing.T) {
	out := render(t, Bell(WithClass("base", "extra"), WithSize(SizeMD), WithStrokeWidth(2), WithLabel("Notifications")))
	for _, want := range []string{`class="base extra"`, `width="20"`, `height="20"`, `stroke-width="2"`, `role="img"`, `<title>Notifications</title>`} {
		if !strings.Contains(out, want) {
			t.Fatalf("option render missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "aria-hidden") {
		t.Fatalf("labelled icon should not be aria-hidden:\n%s", out)
	}
}

// resolve defaults: 24px, 1.5 stroke, no label; invalid values fall back.
func TestResolve(t *testing.T) {
	r := resolve(nil)
	if r.Size() != "24" || r.Stroke() != "1.5" || r.HasLabel() || r.HasClass() {
		t.Fatalf("zero resolve = %+v, want 24/1.5/unlabelled/classless", r)
	}
	r = resolve([]Option{WithSize(0), WithStrokeWidth(-1)})
	if r.Size() != "24" || r.Stroke() != "1.5" {
		t.Fatalf("invalid values should fall back, got %+v", r)
	}
}
