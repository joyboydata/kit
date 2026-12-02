# heroicon

Outline SVG icon set (Heroicons style) as templ components. No CSS
framework, no JS — one opaque class string per icon, stamped verbatim
onto the `<svg>`.

## Usage

```go
heroicon.Squares2x2(heroicon.WithClass("nav-icon"))
heroicon.Bell() // empty class attribute
heroicon.Bell(heroicon.WithClass("nav-icon"),
    heroicon.WithSize(heroicon.SizeMD),
    heroicon.WithLabel("Notifications"))
```

325 functions share one signature — `func Name(opts ...Option)
templ.Component` — covering the outline set end to end
(`ArrowRight`, `CheckCircle`, `MagnifyingGlass`, `Trash`, `XMark`,
…). Everything is an option; no required arguments.

The set carries no styling. Tailwind utilities, your own classes, or
nothing at all: `currentColor` stroke inherits text color by default.
No options renders an empty class attribute — useful when the
wrapper owns the styling.

## Options

| Option | What it does |
|---|---|
| `WithClass(extra)` | appends classes (conditional composition without concat) |
| `WithSize(px)` | explicit `width`/`height` — framework-free sizing that works with zero CSS |
| `WithStrokeWidth(w)` | overrides the 1.5 outline (default) |
| `WithLabel(label)` | `role="img"` + `<title>` — an accessible name for meaningful icons |

Without `WithLabel` the icon renders `aria-hidden="true":
decoration next to a text label stays silent for assistive tech.
Size presets avoid magic numbers: `SizeSM` (16), `SizeMD` (20),
`SizeLG` (24, the default, matching the viewBox).

## Sources

`icon.templ` is the source; the generated `icon_templ.go` is checked in. After editing a `.templ` file:

```bash
go generate ./...
```
