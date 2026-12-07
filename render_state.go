package goblade

import (
	"slices"
	"sync"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/render"
)

const maxSharedSections = 4096

// RenderState stores extension values and optional shared sections across
// renders in one request. Pass a state created with NewRenderState via
// WithRenderState. Extension callbacks may call StateSet and StateGet from goroutines.
type RenderState struct {
	mu                sync.RWMutex
	values            map[any]any
	sharedSections    bool
	sections          map[string]render.Capture
	sectionOrder      []string
	totalSectionBytes int
}

// RenderStateOption configures a RenderState created with NewRenderState.
type RenderStateOption func(*RenderState)

// WithSharedSections opts into sharing completed Blade sections across renders
// that reuse the same RenderState via WithRenderState. Sections remain
// render-local by default.
func WithSharedSections() RenderStateOption {
	return func(s *RenderState) { s.sharedSections = true }
}

// NewRenderState creates a request-scoped RenderState, for example
// NewRenderState(WithSharedSections()) to share completed sections across renders.
func NewRenderState(opts ...RenderStateOption) *RenderState {
	s := &RenderState{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func (s *RenderState) getSection(name string) (render.Capture, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.sections[name]
	if !ok {
		return render.Capture{}, false
	}
	if len(c.Parents) > 0 {
		c.Parents = slices.Clone(c.Parents)
	}
	return c, true
}

func (s *RenderState) updateSection(name string, maxBytes int, fn func(prior render.Capture, exists bool) (render.Capture, error)) (render.Capture, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prior, exists := s.sections[name]
	if exists && len(prior.Parents) > 0 {
		prior.Parents = slices.Clone(prior.Parents)
	}
	next, err := fn(prior, exists)
	if err != nil {
		return render.Capture{}, err
	}
	if !exists && len(s.sections) >= maxSharedSections {
		return render.Capture{}, &budget.Error{Kind: budget.KindLimit, Resource: "shared sections"}
	}
	delta := len(next.Text) - len(prior.Text)
	if !exists {
		delta += len(name)
	}
	if maxBytes > 0 && delta > 0 && delta > maxBytes-s.totalSectionBytes {
		return render.Capture{}, &budget.Error{Kind: budget.KindLimit, Resource: "shared section bytes"}
	}
	if s.sections == nil {
		s.sections = make(map[string]render.Capture)
	}
	if !exists {
		s.sectionOrder = append(s.sectionOrder, name)
	}
	stored := next
	if len(stored.Parents) > 0 {
		stored.Parents = slices.Clone(stored.Parents)
	}
	s.sections[name] = stored
	s.totalSectionBytes += delta
	return next, nil
}

func (s *RenderState) snapshotSections(b *budget.Budget) (map[string]string, []Section, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := b.ChargeWork(len(s.sectionOrder) + s.totalSectionBytes); err != nil {
		return nil, nil, err
	}
	if err := b.CheckOutput(s.totalSectionBytes); err != nil {
		return nil, nil, err
	}
	byName := make(map[string]string, len(s.sections))
	ordered := make([]Section, 0, len(s.sectionOrder))
	for _, k := range s.sectionOrder {
		text := s.sections[k].Text
		byName[k] = text
		ordered = append(ordered, Section{Name: k, Text: text})
	}
	return byName, ordered, nil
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
