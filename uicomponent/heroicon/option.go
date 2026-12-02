package heroicon

import (
	"strconv"
	"strings"
)

// Preset icon sizes in px. The default render is SizeLG (24), matching
// the viewBox — explicit width/height so icons size sanely with no CSS
// at all, which bare viewBox SVGs do not.
const (
	SizeSM = 16
	SizeMD = 20
	SizeLG = 24
)

// Option configures one icon render. Options apply in order; later
// WithClass values append.
type Option func(*options)

type options struct {
	classes []string
	size    int
	stroke  float64
	label   string
}

// WithClass appends classes, skipping empties.
func WithClass(classes ...string) Option {
	return func(o *options) {
		for _, class := range classes {
			if class != "" {
				o.classes = append(o.classes, class)
			}
		}
	}
}

// WithSize sets explicit width/height attributes in px. Framework-free
// sizing: works with zero CSS, unlike class-based sizing.
func WithSize(px int) Option {
	return func(o *options) { o.size = px }
}

// WithStrokeWidth overrides the 1.5 outline stroke width.
func WithStrokeWidth(w float64) Option {
	return func(o *options) { o.stroke = w }
}

// WithLabel gives the icon an accessible name (role="img" plus
// <title>). Without it the icon renders aria-hidden="true": decoration
// next to a text label stays silent for assistive tech.
func WithLabel(label string) Option {
	return func(o *options) { o.label = label }
}

// resolved is one icon's computed wire attributes.
type resolved struct {
	class  string
	size   int
	stroke float64
	label  string
}

func resolve(opts []Option) resolved {
	o := options{size: SizeLG, stroke: 1.5}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.size <= 0 {
		o.size = SizeLG
	}
	if o.stroke <= 0 {
		o.stroke = 1.5
	}
	return resolved{
		class:  strings.Join(o.classes, " "),
		size:   o.size,
		stroke: o.stroke,
		label:  o.label,
	}
}

// Class is the merged class string, empty when no classes were given.
func (r resolved) Class() string { return r.class }

// HasClass reports whether any class will render.
func (r resolved) HasClass() bool { return r.class != "" }

// Size is the width/height attribute value.
func (r resolved) Size() string { return strconv.Itoa(r.size) }

// Stroke is the stroke-width attribute value.
func (r resolved) Stroke() string { return strconv.FormatFloat(r.stroke, 'f', -1, 64) }

// HasLabel reports whether the icon carries an accessible name.
func (r resolved) HasLabel() bool { return r.label != "" }

// Label is the accessible name for the <title> element.
func (r resolved) Label() string { return r.label }
