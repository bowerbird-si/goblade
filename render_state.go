package goblade

import "sync"

// RenderState stores extension values shared inside one render only. A
// directive can pass its State to StateSet and StateGet, including from goroutines.
type RenderState struct {
	mu     sync.RWMutex
	values map[any]any
}

type stateIdentity struct{ _ byte }

// StateKey is an opaque key for a typed value. Use NewStateKey[int]() to allocate one.
type StateKey[T any] struct{ id *stateIdentity }

// NewStateKey returns a unique key, for example NewStateKey[bool]().
func NewStateKey[T any]() StateKey[T] { return StateKey[T]{new(stateIdentity)} }

type stateValue[T any] struct{ data T }

// StateGet loads a typed value, as in StateGet(ctx.State, countKey).
func StateGet[T any](s *RenderState, key StateKey[T]) (T, bool) {
	var zero T
	if s == nil || key.id == nil {
		return zero, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.values[key.id].(stateValue[T])
	return v.data, ok
}

// StateSet stores a value, as in StateSet(ctx.State, countKey, 1).
func StateSet[T any](s *RenderState, key StateKey[T], v T) {
	if s == nil || key.id == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = make(map[any]any)
	}
	s.values[key.id] = stateValue[T]{v}
}
