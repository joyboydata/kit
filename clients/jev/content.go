package jev

// Content is any JSON value a System One request accepts for state,
// instructions, and criteria: a string, object, or array.
//
// Use Text for the common string case and JSON for structured values.
// Both are identity helpers — they exist so call sites read the same in
// every position, matching the API's string | object | array shape.
type Content = any

// Text wraps a plain-string instruction, criterion, or state.
func Text(s string) Content { return s }

// JSON wraps a structured (object or array) instruction, criterion, or state.
func JSON(v any) Content { return v }
