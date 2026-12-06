package check

import (
	"go/types"
	"maps"
	"slices"
)

type viewContext struct {
	html      htmlContext
	scope     *scope
	ancestors []map[string]term
	hadIssues bool
}

// snapshotScope copies the writable maps. Aggregate terms themselves are
// persistent: analysis replaces terms and does not mutate their contents.
func snapshotScope(s *scope) *scope {
	if s == nil {
		return nil
	}
	return &scope{parent: snapshotScope(s.parent), names: maps.Clone(s.names), fallback: s.fallback, assumedFallback: s.assumedFallback}
}

func equivalentScopes(a, b *scope) bool {
	for a != nil && b != nil {
		if a.assumedFallback != b.assumedFallback || !equivalentTerms(a.fallback, b.fallback, equivalentTerm) || !maps.EqualFunc(a.names, b.names, func(x, y binding) bool {
			return x.writable == y.writable && equivalentTerm(x.value, y.value)
		}) {
			return false
		}
		a, b = a.parent, b.parent
	}
	return a == nil && b == nil
}

func equivalentFrames(a, b []map[string]term) bool {
	return slices.EqualFunc(a, b, func(x, y map[string]term) bool {
		return maps.EqualFunc(x, y, equivalentTerm)
	})
}

func equivalentTerms(a, b *term, eq func(term, term) bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return eq(*a, *b)
}

func equivalentTerm(a, b term) bool {
	remaining := 4096
	return compareTerm(a, b, &remaining)
}

func compareTerm(a, b term, remaining *int) bool {
	// Terms can share subtrees. Stop if proving equivalence is too costly.
	if *remaining <= 0 {
		return false
	}
	*remaining -= 1
	// Captured cells are mutable and can be changed through a closure. Do not
	// suppress analysis based on the spelling or identity of such a closure.
	if a.closure != nil || b.closure != nil {
		return false
	}
	if a.t != b.t && (a.t == nil || b.t == nil || !types.Identical(a.t, b.t)) {
		return false
	}
	if a.c != b.c && (a.c == nil || b.c == nil || a.c.Kind() != b.c.Kind() || a.c.ExactString() != b.c.ExactString()) {
		return false
	}
	eq := func(x, y term) bool { return compareTerm(x, y, remaining) }
	return a.tag == b.tag && a.ns == b.ns && a.addr == b.addr && a.bad == b.bad &&
		a.unknown == b.unknown && a.nilValue == b.nilValue && a.open == b.open &&
		(a.fn == nil && b.fn == nil || a.fn != nil && b.fn != nil && *a.fn == *b.fn) &&
		(a.fields == nil) == (b.fields == nil) && maps.EqualFunc(a.fields, b.fields, eq) &&
		(a.items == nil) == (b.items == nil) && slices.EqualFunc(a.items, b.items, eq) &&
		equivalentTerms(a.key, b.key, eq) && equivalentTerms(a.elem, b.elem, eq)
}
