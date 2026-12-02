# heroicon

Outline SVG icon set (Heroicons style) as templ components. No CSS
framework, no JS — one opaque class string per icon, stamped verbatim
onto the `<svg>`.

## Usage

```go
heroicon.Squares2x2("nav-icon") // <svg ... class="nav-icon">...</svg>
heroicon.Bell("")               // no class attribute rendered
```

325 functions share one signature — `func Name(class string)
templ.Component` — covering the outline set end to end
(`ArrowRight`, `CheckCircle`, `MagnifyingGlass`, `Trash`, `XMark`,
…),

The set carries no styling. Tailwind utilities, your own classes, or
nothing at all: `currentColor` stroke inherits text color by default,
and sizing comes from the caller's class or a wrapper. Empty string
means no `class` attribute — useful when the wrapper owns the styling.

## Sources

`icon.templ` is the source; the generated `icon_templ.go` is checked in. After editing a `.templ` file:

```bash
go generate ./...
```
