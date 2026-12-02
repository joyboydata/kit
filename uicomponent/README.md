# uicomponent

Shared UI components as templ building blocks — no CSS framework, no
JS, no opinions beyond the markup. Each package stands alone; import
only what you render.

## Packages

| Package | What it is |
|---|---|
| `heroicon` | Outline SVG icon set (Heroicons style) as templ components. |

## icon

One function per icon, one argument — an opaque class string stamped
verbatim onto the `<svg>`:

```go
heroicon.Squares2x2("nav-icon") // <svg ... class="nav-icon">...</svg>
heroicon.Bell("")               // no class attribute rendered
```

The set carries no styling: Tailwind utilities, your own classes, or
nothing at all. `currentColor` stroke means icons inherit text color
by default; sizing comes from the caller's class or a wrapper.

`icon.templ` is the source; the generated
`*_templ.go` files are checked in. After editing a `.templ` file:

```bash
go generate ./...
```
