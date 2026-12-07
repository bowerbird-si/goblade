// Package eval executes Goblade syntax using only render-local state.
package eval

import (
	"context"
	"reflect"
	"time"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
	"github.com/bowerbird-si/goblade/translate"
)

// HelperFunc is a named adapter. It receives the current context and the same
// budget used by the rest of the render.
type HelperFunc func(context.Context, *budget.Budget, []value.Value) (value.Value, error)

// Namespace contains helpers such as str.lower. Registrations are immutable
// during evaluation and may be shared by independent renders.
type Namespace map[string]HelperFunc

// Options supplies the state to share throughout one synchronous render.
type Options struct {
	Context               context.Context
	Budget                *budget.Budget
	StrictMissingKeys     bool
	WithoutDoubleEncoding bool
	Namespaces            map[string]Namespace
	Clock                 time.Time
	BuiltinNamespaces     bool
	Translate             TranslationLookup
	TranslateValue        TranslationValueLookup
	// Repanic exposes unexpected evaluator panics in tests.
	Repanic bool
}

type inlineBinding struct {
	name string
	b    binding
}

// Scope is one lexical frame. Children share the context, budget and
// registrations. Like the budget, a scope belongs to a single render.
type Scope struct {
	state                *state
	parent               *Scope
	locals               map[string]*binding
	small                [4]inlineBinding
	smallLen             int
	data                 map[string]any
	loopIndex, loopCount int
	loopParent           LoopRef

	loop        any
	loopFactory LoopFactory
	loopBinding *binding
}

type state struct {
	Options
	syntaxDepth     int
	clockNamespaces map[string]Namespace
	langReplace     []translate.Replacement
	at              spanStack
}

type binding struct {
	v     value.Value
	unset bool
}

// NewScope starts a render. View data is borrowed read-only. Independent renders
// may share it if the application does not mutate it concurrently.
func NewScope(data map[string]any, o Options) *Scope {
	if o.Context == nil {
		o.Context = context.Background()
	}
	if o.Budget == nil {
		o.Budget = budget.New(budget.Limits{})
	}
	o.Budget.SetContext(o.Context)
	return &Scope{state: &state{Options: o}, data: data}
}

// Child creates a lexical frame for a nested template block.
func (s *Scope) Child() *Scope { return &Scope{state: s.state, parent: s} }

func (s *Scope) localCell(name string) *binding {
	if s.locals != nil {
		return s.locals[name]
	}
	for i := 0; i < s.smallLen; i++ {
		if s.small[i].name == name {
			return &s.small[i].b
		}
	}
	return nil
}

func (s *Scope) promoteLocals() {
	s.locals = make(map[string]*binding, len(s.small)+4)
	for i := 0; i < s.smallLen; i++ {
		s.locals[s.small[i].name] = &s.small[i].b
	}
}

func (s *Scope) localCount() int {
	if s.locals != nil {
		return len(s.locals)
	}
	return s.smallLen
}

func (s *Scope) copyLocals(dst *Scope) {
	if s.locals != nil {
		for k, b := range s.locals {
			if b.unset {
				dst.Unbind(k)
			} else {
				dst.Bind(k, b.v)
			}
		}
		return
	}
	for i := 0; i < s.smallLen; i++ {
		if s.small[i].b.unset {
			dst.Unbind(s.small[i].name)
		} else {
			dst.Bind(s.small[i].name, s.small[i].b.v)
		}
	}
}

// Bind creates or replaces a binding in the current lexical frame. It is
// intended for renderer-provided bindings such as foreach variables.
func (s *Scope) Bind(name string, v value.Value) {
	if name == "_" {
		return
	}
	if name == "loop" && s.loopCount != 0 {
		if s.loopBinding == nil {
			s.loopBinding = &binding{}
		}
		s.loopBinding.v, s.loopBinding.unset = v, false
		return
	}
	if s.locals != nil {
		if b := s.locals[name]; b != nil {
			b.v, b.unset = v, false
		} else {
			s.locals[name] = &binding{v: v}
		}
		return
	}
	for i := 0; i < s.smallLen; i++ {
		if s.small[i].name == name {
			s.small[i].b.v, s.small[i].b.unset = v, false
			return
		}
	}
	if s.smallLen < len(s.small) {
		s.small[s.smallLen] = inlineBinding{name: name, b: binding{v: v}}
		s.smallLen++
		return
	}
	s.promoteLocals()
	s.locals[name] = &binding{v: v}
}

// Lookup resolves a view or lexical binding without exposing a writable cell.
func (s *Scope) Lookup(name string) (value.Value, bool) {
	v, _, ok := s.lookup(name)
	return v, ok
}

func (s *Scope) lookup(name string) (value.Value, *binding, bool) {
	for p := s; p != nil; p = p.parent {
		if b := p.localCell(name); b != nil {
			if b.unset {
				return value.Value{}, nil, false
			}
			return b.v, b, true
		}
		if name == "loop" && p.loopCount != 0 {
			b, v := p.loopValue()
			if b.unset {
				return value.Value{}, nil, false
			}
			return v, b, true
		}
		if x, ok := p.data[name]; ok {
			return value.Wrap(x), nil, true
		}
	}
	return value.Value{}, nil, false
}

// Overlay adds a borrowed, read-only view data layer.
func (s *Scope) Overlay(data map[string]any) *Scope {
	return &Scope{state: s.state, parent: s, data: data}
}

// NextIteration copies header-declared cells before a classic for post step.
func (s *Scope) NextIteration() (*Scope, error) {
	n := s.localCount()
	if n == 0 {
		return s, nil
	}
	if err := s.slots(n, 64); err != nil {
		return nil, err
	}
	next := s.parent.Child()
	s.copyLocals(next)
	return next, nil
}

// Unbind removes a local binding, masking inherited values.
func (s *Scope) Unbind(name string) {
	if name == "_" {
		return
	}
	if name == "loop" && s.loopCount != 0 {
		if s.loopBinding == nil {
			s.loopBinding = &binding{}
		}
		s.loopBinding.unset = true
		return
	}
	if s.locals == nil {
		found := false
		for i := 0; i < s.smallLen; i++ {
			if s.small[i].name == name {
				found = true
				break
			}
		}
		if !found && s.smallLen < len(s.small) {
			s.small[s.smallLen] = inlineBinding{name: name, b: binding{unset: true}}
			s.smallLen++
			return
		}
		s.promoteLocals()
	}
	s.locals[name] = &binding{unset: true}
}

// AliasNamespace binds an existing helper namespace without importing code.
func (s *Scope) AliasNamespace(name, alias string) error {
	if ns, ok := s.state.namespace(name); ok {
		s.Bind(alias, value.Wrap(namespaceRef{name, ns}))
		return nil
	}
	if name == "arr" || name == "collection" {
		s.Bind(alias, value.Wrap(collectionNamespace(name)))
		return nil
	}
	if err := s.state.disabledNamespaceErr(name); err != nil {
		return err
	}
	return typeError("unknown helper namespace %q", name)
}

// CompiledLookup borrows a plain host binding without classification, declining
// reflected aggregates that would need a copy before metered evaluation.
func (s *Scope) CompiledLookup(name string) (any, bool) {
	local, scope, host, ok := s.compiledBinding(name)
	if !ok || scope == nil {
		return host, ok
	}
	if local == nil {
		local, _ = scope.loopValue()
	}
	return local.v.Probe()
}

// CompiledFieldReceiver borrows addressable aggregate bindings for read-only
// generated field access, distinguishing the borrowed address from a Go pointer
// value supplied by the caller. Large boxed aggregates are declined before
// metering so generated probes never copy or zero them.
func (s *Scope) CompiledFieldReceiver(name string) (host any, borrowed, ok bool) {
	local, scope, host, ok := s.compiledBinding(name)
	if !ok || scope == nil {
		if !ok || host == nil {
			return host, false, ok
		}
		if rt := reflect.TypeOf(host); rt != nil && (rt.Kind() == reflect.Struct || rt.Kind() == reflect.Array) && rt.Size() > value.MaxBoxedFieldReceiverBytes {
			return nil, false, false
		}
		return host, false, true
	}
	if local == nil {
		local, _ = scope.loopValue()
	}
	return local.v.ProbeFieldReceiver()
}

// HasBinding tests lexical presence without boxing values or creating loop metadata.
func (s *Scope) HasBinding(name string) bool {
	_, _, _, ok := s.compiledBinding(name)
	return ok
}

// compiledBinding returns the owning scope for a local binding. A nil cell
// with an owning scope represents a lazy loop value.
func (s *Scope) compiledBinding(name string) (*binding, *Scope, any, bool) {
	for p := s; p != nil; p = p.parent {
		if b := p.localCell(name); b != nil {
			return b, p, nil, !b.unset
		}
		if name == "loop" && p.loopCount != 0 {
			return p.loopBinding, p, nil, p.loopBinding == nil || !p.loopBinding.unset
		}
		if x, ok := p.data[name]; ok {
			return nil, nil, x, true
		}
	}
	return nil, nil, nil, false
}
