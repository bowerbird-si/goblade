package eval

import "github.com/bowerbird-si/goblade/internal/value"

// LoopFactory materializes metadata owned by the renderer. The evaluator
// keeps only a reference until the template reads the binding.
type LoopFactory func(index, count int, parent any) any

// LoopRef names an enclosing iteration without materializing its metadata.
type LoopRef struct {
	scope *Scope
	value any
}

func (r LoopRef) get() any {
	if s := r.scope; s != nil {
		if s.loop == nil {
			s.loop = s.loopFactory(s.loopIndex, s.loopCount, s.loopParent.get())
		}
		return s.loop
	}
	return r.value
}

// EnterLoop installs an iteration binding on a fresh child scope.
func (s *Scope) EnterLoop(index, count int, parent LoopRef, factory LoopFactory) LoopRef {
	s.loopIndex, s.loopCount, s.loopParent, s.loopFactory = index, count, parent, factory
	return LoopRef{scope: s}
}

// EnclosingLoop observes user-provided loop overrides without allocating metadata.
func (s *Scope) EnclosingLoop(fallback LoopRef, isLoop func(any) bool) LoopRef {
	bound := func(b *binding) LoopRef {
		if !b.unset {
			if x := b.v.Unwrap(); isLoop(x) {
				return LoopRef{value: x}
			}
		}
		return fallback
	}
	for p := s; p != nil; p = p.parent {
		if b := p.localCell("loop"); b != nil {
			return bound(b)
		}
		if p.loopCount != 0 {
			if b := p.loopBinding; b != nil {
				return bound(b)
			}
			return LoopRef{scope: p}
		}
		if x, ok := p.data["loop"]; ok {
			if isLoop(x) {
				return LoopRef{value: x}
			}
			return fallback
		}
	}
	return fallback
}

func (s *Scope) loopValue() (*binding, value.Value) {
	if s.loopBinding == nil {
		s.loopBinding = &binding{v: value.Wrap(LoopRef{scope: s}.get())}
	}
	return s.loopBinding, s.loopBinding.v
}
