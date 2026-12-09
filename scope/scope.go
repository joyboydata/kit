package scope

import (
	"fmt"
	"strings"
)

// Segment is a scope level name. The frozen vocabulary below covers the
// canonical path; custom levels stay possible via Segment("...") but
// cross-subsystem identity must stick to the frozen four.
type Segment string

// Stable segment types: the frozen vocabulary. Use these instead of
// string literals so a rename breaks the build instead of the data.
const (
	KeyUser    Segment = "user"
	KeyApp     Segment = "app"
	KeyAgent   Segment = "agent"
	KeySession Segment = "session"
)

// Scope builds key paths by chaining typed segments. Each segment is
// encoded as "type=id" (e.g. "user=u1/app=app1/") so the key is
// self-describing and the resource type of every level is explicit.
//
// A scope is always a prefix ending with "/". Resource IDs must not
// contain "/" — the separator is reserved for the hierarchy, which lets
// stores tell a direct child (leaf) apart from a descendant by counting
// segments.
//
// Canonical vocabulary (frozen): user → app → agent → session. user is
// the root of all user-owned data; ownerless globals (catalogs,
// allowlists) live at Root(). Runtimes validate the segments they
// require and fail closed on missing ones; see Require.
//
// Example:
//
//	scope := ForUser("u1")           // "user=u1/"
//	scope.Enter("app", "app456")    // "user=u1/app=app456/"
type Scope struct {
	prefix string
}

// ForUser creates a scope rooted at the given user. The user segment is
// the root of every user-owned path; it always exists.
func ForUser(userID string) Scope {
	return Scope{prefix: string(KeyUser) + "=" + userID + "/"}
}

// Root returns an empty scope for ownerless, global resources
// (catalogs, allowlists). Everything else roots at a user.
func Root() Scope {
	return Scope{prefix: ""}
}

// Enter creates a child scope by entering a sub-resource.
// The child scope is the parent context for the next level down.
func (s Scope) Enter(resourceType Segment, id string) Scope {
	return Scope{prefix: s.prefix + string(resourceType) + "=" + id + "/"}
}

// Parent returns the scope with the last segment removed.
// It is the inverse of Enter for one level.
//
//	ForUser("u1").Enter("app", "a1").Parent() == ForUser("u1")
func (s Scope) Parent() Scope {
	trimmed := strings.TrimSuffix(s.prefix, "/")
	if trimmed == "" {
		return Scope{}
	}
	i := strings.LastIndex(trimmed, "/")
	if i < 0 {
		return Scope{}
	}
	return Scope{prefix: trimmed[:i+1]}
}

// ID returns the value of the last segment (the part after "type=").
//
//	ForUser("u1").Enter("app", "a1").ID() == "a1"
func (s Scope) ID() string {
	trimmed := strings.TrimSuffix(s.prefix, "/")
	if trimmed == "" {
		return ""
	}
	i := strings.LastIndex(trimmed, "/")
	_, id, _ := strings.Cut(trimmed[i+1:], "=")
	return id
}

// Type returns the type name of the last segment (the part before "type=").
//
//	ForUser("u1").Enter("app", "a1").Type() == "app"
func (s Scope) Type() Segment {
	trimmed := strings.TrimSuffix(s.prefix, "/")
	if trimmed == "" {
		return ""
	}
	i := strings.LastIndex(trimmed, "/")
	t, _, _ := strings.Cut(trimmed[i+1:], "=")
	return Segment(t)
}

// Get returns the id of the nearest segment with the given type,
// scanning from the leaf up. ok is false when no such segment exists.
//
//	s := ForUser("u1").Enter("app", "a1")
//	s.Get("user") // "u1", true
func (s Scope) Get(resourceType Segment) (id string, ok bool) {
	trimmed := strings.TrimSuffix(s.prefix, "/")
	if trimmed == "" {
		return "", false
	}
	segs := strings.Split(trimmed, "/")
	for i := len(segs) - 1; i >= 0; i-- {
		if t, v, found := strings.Cut(segs[i], "="); found && Segment(t) == resourceType {
			return v, true
		}
	}
	return "", false
}

// Require reports the first missing mandatory segment type, or nil when
// every named type is present. Runtimes fail closed with this error
// instead of running under a scope that cannot identify the resource.
//
//	scope.Require("user", "app", "agent", "session")
func (s Scope) Require(resourceTypes ...Segment) error {
	for _, t := range resourceTypes {
		if _, ok := s.Get(t); !ok {
			return fmt.Errorf("scope: missing %q segment in %q", string(t), s.prefix)
		}
	}
	return nil
}

// Set returns the scope with the given segment pinned to id. An existing
// segment of that type is replaced in place (the last occurrence wins,
// matching Get); a missing one is appended. Runtimes use this to enforce
// their invariants on known keys while carrying caller segments through.
func (s Scope) Set(resourceType Segment, id string) Scope {
	trimmed := strings.TrimSuffix(s.prefix, "/")
	if trimmed == "" {
		return s.Enter(resourceType, id)
	}
	segs := strings.Split(trimmed, "/")
	idx := -1
	for i := range segs {
		if t, _, found := strings.Cut(segs[i], "="); found && Segment(t) == resourceType {
			idx = i
		}
	}
	if idx < 0 {
		return s.Enter(resourceType, id)
	}
	segs[idx] = string(resourceType) + "=" + id
	return Scope{prefix: strings.Join(segs, "/") + "/"}
}

// Parse rebuilds a scope from its encoded prefix (see String). Every
// segment must be a non-empty "type=id" pair; resource IDs must not
// contain "/" (see Enter). An empty prefix parses as Root.
func Parse(prefix string) (Scope, error) {
	if prefix == "" {
		return Root(), nil
	}
	if !strings.HasSuffix(prefix, "/") {
		return Scope{}, fmt.Errorf("scope: prefix %q must end with \"/\"", prefix)
	}
	for _, seg := range strings.Split(strings.TrimSuffix(prefix, "/"), "/") {
		t, v, found := strings.Cut(seg, "=")
		if !found || t == "" || v == "" {
			return Scope{}, fmt.Errorf("scope: malformed segment %q in %q", seg, prefix)
		}
	}
	return Scope{prefix: prefix}, nil
}

// Level is one decoded scope segment: its type and its id.
type Level struct {
	Type Segment
	ID   string
}

// Levels decodes the scope into its segments, root first. Malformed
// segments are skipped; Parse validates strictly.
func (s Scope) Levels() []Level {
	trimmed := strings.TrimSuffix(s.prefix, "/")
	if trimmed == "" {
		return nil
	}
	var out []Level
	for _, seg := range strings.Split(trimmed, "/") {
		t, v, found := strings.Cut(seg, "=")
		if !found || t == "" || v == "" {
			continue
		}
		out = append(out, Level{Type: Segment(t), ID: v})
	}
	return out
}

// String returns the raw scope prefix (ends with "/", or "" for root).
// Parse rebuilds it; the two round-trip.
func (s Scope) String() string { return s.prefix }
