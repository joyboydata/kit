# uicomponent

Shared UI components as templ building blocks — no CSS framework, no
JS, no opinions beyond the markup. Each package stands alone; import
only what you render.

## Packages

| Package | What it is |
|---|---|
| `heroicon` | Outline SVG icon set (Heroicons style) as templ components. |

## heroicon

One function per icon — an opaque class string stamped verbatim onto
the `<svg>`, with optional configs behind it:

```go
heroicon.Squares2x2(heroicon.WithClass("nav-icon"))
heroicon.Bell(heroicon.WithClass("nav-icon"),
    heroicon.WithSize(heroicon.SizeMD),
    heroicon.WithLabel("Notifications"))
```

The set carries no styling: Tailwind utilities, your own classes, or
nothing at all. `currentColor` stroke means icons inherit text color
by default. Options (`WithSize`, `WithClass`, `WithStrokeWidth`,
`WithLabel`) configure sizing, classes, stroke, and accessible names
— see the `heroicon` package README for the table. Unlabelled icons
render `aria-hidden="true"`; presets `SizeSM`/`SizeMD`/`SizeLG` avoid
magic numbers.

`icon.templ` is the source; the generated
`*_templ.go` files are checked in. After editing a `.templ` file:

```bash
go generate ./...
```
