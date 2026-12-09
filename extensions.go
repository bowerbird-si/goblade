package goblade

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/render"
	"github.com/bowerbird-si/goblade/internal/span"
	"github.com/bowerbird-si/goblade/internal/value"
)

// Span locates compiled source bytes. Start is inclusive and End exclusive.
type Span = span.Span

// DirectiveArgument keeps one evaluated argument, with an optional label and source span.
type DirectiveArgument struct {
	Label string
	Value any
	Span  Span
}

// OrderedEntry is one entry from an ordered directive argument, for example
// OrderedEntry{Key: "name", Value: "Ada"}.
type OrderedEntry struct {
	Key, Value any
}

// RenderBody renders a callback's body on demand. Call it synchronously. Each
// call reevaluates the body with the active budget and render state.
type RenderBody func() (HTML, error)

// Directive runs an inline directive. Use WithDirective("name", implementation).
type Directive interface {
	RenderDirective(*DirectiveContext) (HTML, error)
}

// DirectiveFunc adapts a function to Directive.
type DirectiveFunc func(*DirectiveContext) (HTML, error)

// RenderDirective calls f with the current directive's context.
func (f DirectiveFunc) RenderDirective(ctx *DirectiveContext) (HTML, error) { return f(ctx) }

// BlockDirective handles an already-rendered block, for example to wrap its body.
type BlockDirective func(*DirectiveContext, HTML) (HTML, error)

// LazyBlockDirective decides whether and how often to execute a block.
type LazyBlockDirective func(*DirectiveContext, RenderBody) (HTML, error)

type directiveRegistration struct {
	regionHandler RegionHandler
	inline        Directive
	eager         BlockDirective
	lazy          LazyBlockDirective
	region        bool
	early         bool
	end           string
}

// WithDirective registers an inline implementation such as WithDirective("badge", badge).
func WithDirective(name string, d Directive) Option {
	return registerDirective(name, directiveRegistration{inline: d})
}

// WithDirectiveFunc registers a callback, such as WithDirectiveFunc("badge", badge).
func WithDirectiveFunc(name string, d DirectiveFunc) Option { return WithDirective(name, d) }

// WithBlockDirective registers a paired directive such as WithBlockDirective("panel", "endpanel", panel).
func WithBlockDirective(name, end string, d BlockDirective) Option {
	return registerDirective(name, directiveRegistration{end: strings.ToLower(end), eager: d})
}

// WithLazyBlockDirective registers a pair whose body can be skipped or repeated.
func WithLazyBlockDirective(name, end string, d LazyBlockDirective) Option {
	return registerDirective(name, directiveRegistration{end: strings.ToLower(end), lazy: d})
}

func registerDirective(name string, d directiveRegistration) Option {
	return func(c *config) {
		if c.directives == nil {
			c.directives = make(map[string]directiveRegistration)
		}
		c.directives[strings.ToLower(name)] = d
	}
}

// Condition tests the operands of a registered conditional directive.
type Condition func(*DirectiveContext) (bool, error)

// WithCondition registers Blade's conditional family, for example
// WithCondition("weekend", isWeekend) enables @weekend, @unlessweekend,
// @elseweekend, and @endweekend.
func WithCondition(name string, condition Condition) Option {
	return func(c *config) {
		if c.conditions == nil {
			c.conditions = make(map[string]Condition)
		}
		c.conditions[strings.ToLower(name)] = condition
	}
}

func (e *Engine) condition(name string) (Condition, bool) {
	if predicate := e.cfg.conditions[name]; predicate != nil {
		return predicate, false
	}
	if name, ok := strings.CutPrefix(name, "unless"); ok {
		return e.cfg.conditions[name], true
	}
	if name, ok := strings.CutPrefix(name, "else"); ok {
		return e.cfg.conditions[name], false
	}
	return nil, false
}

func (e *Engine) hasCondition(name string) bool {
	c, _ := e.condition(name)
	return c != nil
}

// DirectiveContext exposes the invocation and request-local state. Its runtime
// methods and body callback are synchronous and expire when the callback returns.
type DirectiveContext struct {
	Context context.Context
	State   *RenderState
	Span    Span
	Args    []DirectiveArgument
	// Site is an opaque identifier stable across renders of this exact opener revision.
	Site string
	gate *callbackGate
}

type callbackGate struct {
	op        *ir.Op
	component *componentFrame
	mu        sync.Mutex
	active    bool
	v         *viewRun
	frame     render.Frame
	complete  *activeRegion
	credits   map[*captureCredit]render.Capture
}

type captureCredit struct{ _ byte }

func (g *callbackGate) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = false
	g.v = nil
	g.op = nil
	g.component = nil
	g.frame = render.Frame{}
	g.complete = nil
	g.credits = nil
}

func (g *callbackGate) use(fn func() error) error {
	if g == nil || !g.mu.TryLock() {
		return fmt.Errorf("callback is not active or is already rendering a body")
	}
	defer g.mu.Unlock()
	if !g.active {
		return fmt.Errorf("callback has expired")
	}
	return fn()
}

// Entries snapshots an ordered argument such as a map literal in template
// order. Use ctx.Entries(0) for the first argument. It returns an error for a
// missing or unordered argument and must be called during the callback.
func (d *DirectiveContext) Entries(arg int) ([]OrderedEntry, error) {
	var out []OrderedEntry
	err := d.gate.use(func() error {
		if arg < 0 || arg >= len(d.Args) {
			return badType("directive argument index out of range")
		}
		entries, ok := d.Args[arg].Value.(value.Ordered)
		if !ok {
			return badType("expected an ordered directive argument")
		}
		b := d.gate.v.b
		n := entries.Len()
		if err := budget.CheckSlots(n, 32); err != nil {
			return err
		}
		if err := b.ChargeExpansion(n); err != nil {
			return err
		}
		if err := b.ChargeWork(n); err != nil {
			return err
		}
		out = make([]OrderedEntry, n)
		for i := range out {
			if err := b.CheckCancellation(); err != nil {
				out = nil
				return err
			}
			k, v := entries.At(i)
			out[i] = OrderedEntry{Key: k.Unwrap(), Value: v.Unwrap()}
		}
		return nil
	})
	return out, err
}

// ChargeExpansion accounts for extra generated entries, for example ctx.ChargeExpansion(len(rows)).
func (d *DirectiveContext) ChargeExpansion(n int) error {
	return d.gate.use(func() error { return d.gate.v.b.ChargeExpansion(n) })
}

// ChargeWork accounts for extra extension work, for example ctx.ChargeWork(len(input)).
func (d *DirectiveContext) ChargeWork(n int) error {
	return d.gate.use(func() error { return d.gate.v.b.ChargeWork(n) })
}

// RemainingOutput reports output headroom before additional writes. A
// callback may use it to cap temporary growth. It returns zero after expiry.
func (d *DirectiveContext) RemainingOutput() int {
	n := 0
	_ = d.gate.use(func() error { n = d.gate.v.b.RemainingOutput(); return nil })
	return n
}

// CompleteRegion ends the current opted-in region after this callback. It is
// valid only on that region's direct output, not within a capture.
func (d *DirectiveContext) CompleteRegion() error {
	return d.gate.use(func() error {
		r := d.gate.complete
		if r == nil || !r.early || r.output != d.gate.frame.Output {
			return &Error{Kind: ErrRender, Message: "early completion requires direct output in an opted-in region"}
		}
		r.complete = true
		return nil
	})
}

// RenderView renders another view with explicit data, sharing the request
// budget and state, for example ctx.RenderView("partials.badge", data).
func (d *DirectiveContext) RenderView(name string, data map[string]any) (h HTML, err error) {
	err = d.gate.use(func() error {
		g := d.gate
		bindings, err := snapshotData(g.v.b, data)
		if err != nil {
			return err
		}
		c, err := g.v.view(name, g.v.globals, bindings, nil)
		if err != nil {
			return err
		}
		h = g.credit(c)
		return nil
	})
	return
}

// IncludeView renders a view with inherited bindings and explicit overrides.
// For example, an include alias can return ctx.IncludeView("row", rowData).
func (d *DirectiveContext) IncludeView(name string, data map[string]any) (h HTML, err error) {
	err = d.gate.use(func() error {
		g := d.gate
		bindings, err := snapshotData(g.v.b, data)
		if err != nil {
			return err
		}
		c, err := g.v.view(name, g.frame.Scope, bindings, g.component)
		if err == nil {
			h = g.credit(c)
		}
		return err
	})
	return
}

func (g *callbackGate) credit(c render.Capture) HTML {
	id := new(captureCredit)
	if g.credits == nil {
		g.credits = make(map[*captureCredit]render.Capture)
	}
	g.credits[id] = c
	return HTML{raw: c.Text, credit: id}
}

func (g *callbackGate) result(h HTML) (render.Capture, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = false
	if c, ok := g.credits[h.credit]; ok {
		return c, true
	}
	return render.Capture{Text: h.String()}, false
}

func (v *viewRun) callback(op *ir.Op, f render.Frame, args []DirectiveArgument) *DirectiveContext {
	h := sha256.New()
	h.Write([]byte("goblade:site:v1\x00"))
	h.Write([]byte(strconv.Itoa(len(v.p.key.view)) + ":" + v.p.key.view))
	h.Write(v.p.key.hash[:])
	h.Write([]byte(strconv.Itoa(op.Open.Start)))
	return &DirectiveContext{Context: v.ctx, State: v.state, Span: op.Open, Args: args, Site: hex.EncodeToString(h.Sum(nil)),
		gate: &callbackGate{active: true, v: v, op: op, frame: f, complete: v.region}}
}

func (v *viewRun) directiveArgs(op *ir.Op, f render.Frame) ([]DirectiveArgument, error) {
	if err := v.b.ChargeWork(len(op.Args)); err != nil {
		return nil, err
	}
	args := make([]DirectiveArgument, len(op.Args))
	for i, x := range op.Args {
		h, err := f.Scope.EvalWithRecover(x)
		if err != nil {
			return nil, err
		}
		a := DirectiveArgument{Value: h.Unwrap(), Span: x.Span}
		if i < len(op.Labels) {
			a.Label, a.Span = op.Labels[i], op.ArgSpans[i]
		}
		args[i] = a
	}
	return args, nil
}

func (v *viewRun) extension(op *ir.Op, f render.Frame, d directiveRegistration) error {
	if err := v.enter(); err != nil {
		return err
	}
	defer v.b.PopDepth()
	args, err := v.directiveArgs(op, f)
	if err != nil {
		return err
	}
	ctx := v.callback(op, f, args)
	defer ctx.gate.close()
	var h HTML
	var bodyFlow error
	body := func() (out HTML, err error) {
		g := ctx.gate
		err = g.use(func() error {
			if bodyFlow != nil || g.complete != nil && g.complete.complete {
				return fmt.Errorf("region already completed")
			}
			if err := g.v.enter(); err != nil {
				return err
			}
			defer g.v.b.PopDepth()
			c, err := g.v.body(g.op, g.frame)
			if render.IsTransfer(err) {
				bodyFlow, err = err, nil
			}
			if err != nil {
				return err
			}
			out = g.credit(c)
			return nil
		})
		return
	}
	switch {
	case d.eager != nil:
		var b HTML
		b, err = body()
		if err == nil {
			h, err = d.eager(ctx, b)
		}
	case d.lazy != nil:
		h, err = d.lazy(ctx, body)
	case d.inline != nil:
		h, err = d.inline.RenderDirective(ctx)
	}
	if err != nil {
		return err
	}
	if err = v.b.CheckCancellation(); err != nil {
		return err
	}
	c, charged := ctx.gate.result(h)
	if err = f.Output.Append(c, charged); err != nil {
		return err
	}
	return bodyFlow
}

// ViewContext identifies the view being created or composed.
type ViewContext struct {
	Context context.Context
	View    string
	State   *RenderState
	lookup  func(string) (any, bool)
}

// Lookup reads a binding available to the hook, for example Lookup("user").
func (v ViewContext) Lookup(name string) (any, bool) {
	if v.lookup == nil {
		return nil, false
	}
	return v.lookup(name)
}

// ViewHook returns view-local overlays. Returning nil keeps the existing data.
type ViewHook func(ViewContext) (map[string]any, error)

type viewHook struct {
	pattern string
	fn      ViewHook
}

// WithCreator runs a callback before composers for matching views, as in WithCreator("layouts.*", create).
func WithCreator(pattern string, hook ViewHook) Option {
	return func(c *config) { c.creators = append(c.creators, viewHook{pattern, hook}) }
}

// WithComposer runs a callback before rendering matching views, as in WithComposer("*", compose).
func WithComposer(pattern string, hook ViewHook) Option {
	return func(c *config) { c.composers = append(c.composers, viewHook{pattern, hook}) }
}

func (v *viewRun) hooks(s *eval.Scope, data map[string]any) (*eval.Scope, error) {
	if len(data) != 0 {
		s = s.Overlay(data)
	}
	if len(v.engine.cfg.creators) == 0 && len(v.engine.cfg.composers) == 0 {
		return s, nil
	}
	for _, hooks := range [2][]viewHook{v.engine.cfg.creators, v.engine.cfg.composers} {
		for _, hook := range hooks {
			if err := v.b.ChargeWork(len(hook.pattern) + len(v.p.key.view)); err != nil {
				return nil, err
			}
			match := hook.pattern == v.p.key.view || hook.pattern == "*"
			if !match {
				match, _ = path.Match(hook.pattern, v.p.key.view)
			}
			if !match || hook.fn == nil {
				continue
			}
			if err := v.enter(); err != nil {
				return nil, err
			}
			overlay, err := func() (map[string]any, error) {
				defer v.b.PopDepth()
				gate := &callbackGate{active: true, frame: render.Frame{Scope: s}}
				defer gate.close()
				lookup := func(name string) (out any, ok bool) {
					_ = gate.use(func() error { x, exists := gate.frame.Scope.Lookup(name); out, ok = x.Unwrap(), exists; return nil })
					return
				}
				return hook.fn(ViewContext{Context: v.ctx, View: v.p.key.view, State: v.state, lookup: lookup})
			}()
			if err != nil {
				return nil, err
			}
			if err = v.b.CheckCancellation(); err != nil {
				return nil, err
			}
			if len(overlay) != 0 {
				x, err := snapshotData(v.b, overlay)
				if err != nil {
					return nil, err
				}
				s = s.Overlay(x)
			}
		}
	}
	return s.Child(), nil
}

func (e *Engine) classifyDirective(name string) (bool, bool) {
	d, ok := e.cfg.directives[name]
	// Built-in region is also configurable for early completion.
	return ok, d.region
}

func (e *Engine) configure() {
	if len(e.cfg.prepended) > 0 {
		roots := make([]Loader, 0, len(e.cfg.prepended)+1)
		for i := len(e.cfg.prepended) - 1; i >= 0; i-- {
			roots = append(roots, e.cfg.prepended[i])
		}
		if cl, ok := e.cfg.loader.(chainLoader); ok {
			roots = append(roots, cl.roots...)
			e.cfg.loader = ChainLoader(roots, cl.namespaces)
		} else {
			if e.cfg.loader != nil {
				roots = append(roots, e.cfg.loader)
			}
			e.cfg.loader = ChainLoader(roots, nil)
		}
	}
	setError := func(msg string) {
		if e.cfg.err == nil {
			e.cfg.err = &Error{Kind: ErrSyntax, Message: msg}
		}
	}
	seen := map[string]bool{}
	for _, name := range sortedMapKeys(e.cfg.directives) {
		d := e.cfg.directives[name]
		if name == "region" && d.region && d.end == "endregion" {
			continue
		}
		if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" || d.end != "" && strings.Trim(d.end, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
			setError("invalid custom directive spelling")
			continue
		}
		if seen[name] {
			setError("duplicate directive marker: " + name)
			continue
		}
		seen[name] = true
		if d.end == "" {
			builtin, ok := (*lexer.Table)(nil).Lookup(name)
			// Adapter-only spellings can install an inline implementation.
			if ok && (builtin.Closer || len(builtin.Ends) > 0 || coreDirective(name)) {
				setError("reserved directive: " + name)
				continue
			}
			if d.inline == nil {
				setError("missing directive callback: " + name)
				continue
			}
			e.table.RegisterDirective(name, true)
			continue
		}
		_, builtin := (*lexer.Table)(nil).Lookup(name)
		_, endBuiltin := (*lexer.Table)(nil).Lookup(d.end)
		if builtin || endBuiltin || seen[d.end] || d.end == name {
			setError("reserved or duplicate directive marker: " + name)
			continue
		}
		seen[d.end] = true
		if d.region {
			e.table.RegisterRegion(name, d.end, true)
		} else if d.eager != nil || d.lazy != nil {
			e.table.RegisterBlock(name, d.end, true)
		} else {
			setError("missing block callback: " + name)
		}
	}
	for _, name := range sortedMapKeys(e.cfg.conditions) {
		if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" || e.cfg.conditions[name] == nil {
			setError("invalid custom condition")
			continue
		}
		valid := true
		for _, marker := range []string{name, "unless" + name, "else" + name, "end" + name} {
			if _, found := e.table.Lookup(marker); found {
				setError("reserved or duplicate directive marker: " + marker)
				valid = false
			}
		}
		if valid {
			e.table.RegisterCondition(name)
		}
	}
	for ns, prefix := range e.cfg.namespaces {
		if ns == "x" || strings.HasPrefix(ns, "x-") || !validTagNamespace(ns) || ValidateComponentName(prefix) != nil {
			setError("invalid tag namespace")
			continue
		}
		e.table.RegisterTagNamespace(ns, prefix)
		if e.tagNamespaces == nil {
			e.tagNamespaces = make(map[string]string)
		}
		e.tagNamespaces[ns] = prefix
	}
	for prefix := range e.cfg.prefixes {
		if ValidateComponentName(prefix) != nil {
			setError("invalid component prefix")
			continue
		}
		if _, ok := e.cfg.namespaces[prefix]; !ok && validTagNamespace(prefix) {
			e.table.RegisterTagNamespace(prefix, prefix)
			if e.tagNamespaces == nil {
				e.tagNamespaces = make(map[string]string)
			}
			e.tagNamespaces[prefix] = prefix
		}
	}
	for name := range e.cfg.components {
		if ValidateComponentName(name) != nil {
			setError("invalid component registration")
		}
	}
	for key := range e.cfg.regionViews {
		if ValidateViewName(key) != nil {
			setError("invalid region catalog key")
		}
	}
}

func sortedMapKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func validTagNamespace(ns string) bool {
	if ns == "" || ns == "x" || strings.HasPrefix(ns, "x-") {
		return false
	}
	alpha := func(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }
	if !alpha(ns[0]) {
		return false
	}
	for i := 1; i < len(ns); i++ {
		b := ns[i]
		if !alpha(b) && (b < '0' || b > '9') && b != '-' && b != '_' && b != '.' {
			return false
		}
	}
	return true
}
