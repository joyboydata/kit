package adkruntime

import (
	"context"

	"github.com/joyboydata/kit/scope"
)

// scopeKey pins the thread scope onto the run context. Unexported: writers
// are the dispatch paths in this package; readers use ScopeFrom.
type scopeKey struct{}

// WithScope returns the context carrying the given thread scope. Dispatch
// applies it to every run context, so agents and tools read the same
// scope the thread was created or opened with — no re-derivation.
func WithScope(ctx context.Context, s scope.Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, s)
}

// ScopeFrom reads the thread scope back out of a run, agent, or tool
// context. ok is false when the context carries none (outside a
// dispatched run). Fail closed: a missing scope must error, never run
// unscoped.
func ScopeFrom(ctx context.Context) (s scope.Scope, ok bool) {
	s, ok = ctx.Value(scopeKey{}).(scope.Scope)
	return s, ok
}
