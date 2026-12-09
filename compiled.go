package goblade

import (
	"context"
	"crypto/sha256"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/render"
	"github.com/bowerbird-si/goblade/internal/span"
	"github.com/bowerbird-si/goblade/internal/value"
)

// CompiledTemplate is the interface implemented by goblade build. Register a
// generated catalog with WithCompiled(viewsgen.Templates()...).
type CompiledTemplate interface {
	View() string
	Fingerprint() string
	CompiledSource() CompiledSource
	RenderCompiled(*CompiledRuntime) error
}

// CompiledSource supplies generated metadata. Its schema is versioned together
// with goblade build. Regenerate the catalog when upgrading Goblade.
type CompiledSource struct {
	Schema, ParseDepth   int
	SameText             bool
	File, Original, Text string
	Grammar, Program     string
	Anchors              []CompiledAnchor
	VerifyTransforms     bool
	// Blocks are nested entry points in preorder, after the root.
	Blocks []func(*CompiledRuntime) error
	// Diagnostic describes a source intentionally built in diagnostic mode.
	Diagnostic *CompiledDiagnostic
}

// CompiledAnchor maps a transformed byte run back to its original position.
type CompiledAnchor struct {
	Generated, Original int
	Fixed               bool
}

// CompiledDiagnostic records an ahead-of-time source error.
type CompiledDiagnostic struct {
	Offset        int
	Message, Help string
	Limit         bool
}

// CompiledStats records what executed during one render. For example, pass
// WithCompiledStats(&stats) to check that stats.FastOps is nonzero. Use a
// separate destination for each concurrent render.
type CompiledStats struct {
	CompiledViews, FastOps, FallbackOps, InterpreterFallbacks int
}

// WithCompiledStats resets dst at the start of a render and records execution in it.
func WithCompiledStats(dst *CompiledStats) RenderOption {
	return func(c *renderConfig) { c.compiledStats = dst }
}

// WithCompiled registers trusted generated views. For example, use
// New(viewsgen.Option(), WithLoader(dynamicViews)). Duplicate names are
// resolved last-wins. Runtime precompilers normally disable compiled entries.
func WithCompiled(templates ...CompiledTemplate) Option {
	owned := append([]CompiledTemplate(nil), templates...)
	return func(c *config) {
		if c.templates == nil {
			c.templates = make(map[string]CompiledTemplate)
		}
		for _, t := range owned {
			if t == nil || reflect.ValueOf(t).Kind() == reflect.Pointer && reflect.ValueOf(t).IsNil() {
				c.err = &Error{Kind: ErrSyntax, Message: "nil compiled template"}
				continue
			}
			if err := ValidateViewName(t.View()); err != nil {
				c.err = err
				continue
			}
			c.templates[t.View()] = t
		}
	}
}

// CompiledSchema is the generated catalog format accepted by this runtime.
const CompiledSchema = 2

type artifact struct {
	metadata   CompiledSource
	view       *compiledView
	compatible bool
}

// canReuse reparses limit diagnostics under the active limits rather than
// treating a build-time failure as proof that the runtime source is invalid.
func (a *artifact) canReuse(maxParseDepth int) bool {
	return a.compatible && a.metadata.ParseDepth <= maxParseDepth &&
		(a.metadata.Diagnostic == nil || !a.metadata.Diagnostic.Limit)
}

type compiledBlock struct {
	ops []ir.Op
	run func(*CompiledRuntime) error
}

func (e *Engine) configureCompiled() {
	if len(e.cfg.templates) == 0 || e.cfg.err != nil {
		return
	}
	e.artifacts = make(map[string]*artifact, len(e.cfg.templates))
	for _, key := range sortedMapKeys(e.cfg.templates) {
		t := e.cfg.templates[key]
		src := t.CompiledSource()
		if src.SameText {
			src.Text = src.Original
		}
		if src.Schema != CompiledSchema || src.ParseDepth <= 0 || src.File == "" || t.Fingerprint() == "" {
			e.cfg.err = &Error{Kind: ErrSyntax, View: key, Message: "incompatible compiled catalog; rerun goblade build"}
			return
		}
		p := &compiledView{sourceBytes: len(src.Text), key: compileKey{view: key, file: src.File, revision: t.Fingerprint(), hash: sha256.Sum256([]byte(src.Original))}}
		anchors := make([]span.Anchor, len(src.Anchors))
		for i, a := range src.Anchors {
			anchors[i] = span.Anchor(a)
		}
		p.source.AddMapped(src.File, src.Original, anchors)
		compatible := src.Grammar == e.table.GrammarKey(src.Text)
		e.artifacts[key] = &artifact{src, p, compatible}
		if !compatible {
			continue
		}
		var tree ast.Template
		if src.Diagnostic == nil {
			if err := decodeCompiledProgram(src.Program, &tree); err != nil {
				e.cfg.err = &Error{Kind: ErrSyntax, View: key, Message: "invalid compiled program; rerun goblade build"}
				return
			}
		}
		if d := src.Diagnostic; d != nil {
			p.programErr = syntaxFailure(p, ast.Diagnostic{Span: span.Span{File: 1, Start: d.Offset}, Message: d.Message, Help: d.Help, Limit: d.Limit})
		} else {
			var ds []ast.Diagnostic
			p.program, ds = ir.Compile(&tree, ir.Settings{Source: src.Text, Custom: e.classifyDirective, Condition: e.hasCondition})
			if len(ds) != 0 {
				e.cfg.err = syntaxFailure(p, ds[0])
				return
			}
			p.blocks = make(map[*ir.Op]compiledBlock)
			p.entry = t.RenderCompiled
			i := 0
			mismatch := false
			p.program.Blocks(func(ops []ir.Op) bool {
				run := p.entry
				if i > 0 {
					if i > len(src.Blocks) || src.Blocks[i-1] == nil {
						mismatch = true
						return false
					}
					run = src.Blocks[i-1]
				}
				p.blocks[&ops[0]] = compiledBlock{ops, run}
				i++
				return true
			})
			if mismatch || max(i-1, 0) != len(src.Blocks) {
				e.cfg.err = &Error{Kind: ErrSyntax, View: key, Message: "invalid compiled blocks; rerun goblade build"}
				return
			}
		}
	}
}

func syntaxFailure(p *compiledView, d ast.Diagnostic) error {
	kind := ErrSyntax
	if d.Limit {
		kind = ErrLimit
	}
	at := p.source.Resolve(d.Span)
	return &Error{Kind: kind, View: p.key.view, File: at.File, Line: at.Line, Col: at.Col, Snippet: at.Snippet, Message: d.Message, Help: d.Help}
}

// CompiledRuntime is the render-local execution bridge for generated Go code.
// It must not be retained or used from another goroutine.
type CompiledRuntime struct {
	v         *viewRun
	frame     render.Frame
	ops       []ir.Op
	at        span.Span
	echoIndex int
}

// Done reports whether an early-completed region stopped the current block.
func (r *CompiledRuntime) Done() bool {
	return r.v.region != nil && r.v.region.output == r.frame.Output && r.v.region.complete
}

func (r *CompiledRuntime) begin(index int) error {
	r.at = r.ops[index].Open
	return r.v.locate(r.at, r.ChargeOp())
}

// RunOp executes a pre-parsed operation using the shared runtime handlers.
// Child blocks still enter generated functions where available.
func (r *CompiledRuntime) RunOp(index int) error {
	if r.Done() {
		return nil
	}
	if r.v.stats != nil {
		r.v.stats.FallbackOps++
	}
	return r.v.machine().RunOp(&r.ops[index], r.frame)
}

// TextOp executes a generated literal-output operation.
func (r *CompiledRuntime) TextOp(index int, text string) error {
	if r.Done() {
		return nil
	}
	if index >= 0 && index < len(r.ops) && r.ops[index].Synthetic && r.frame.PreserveSlots {
		return nil
	}
	if err := r.begin(index); err != nil {
		return err
	}
	r.fast()
	return r.v.locate(r.at, r.WriteText(text))
}

func (r *CompiledRuntime) fast() {
	if r.v.stats != nil {
		r.v.stats.FastOps++
	}
}

// EchoOp runs generated operand code. A false result uses the cached operand.
func (r *CompiledRuntime) EchoOp(index int, fast func(*CompiledRuntime) (any, bool, error)) (err error) {
	if r.Done() {
		return nil
	}
	if err = r.begin(index); err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			if r.v.repanic {
				panic(p)
			}
			err = r.v.locate(r.at, errors.New("render callback panicked"))
		}
	}()
	op := &r.ops[index]
	r.echoIndex = index
	x := op.Args[0]
	r.at = x.Span
	var data any
	var direct bool
	if fast != nil {
		data, direct, err = fast(r)
	}
	if err != nil {
		return r.v.locate(r.at, err)
	}
	if direct {
		r.fast()
		r.at = x.Span
		err = r.writeValue(data, op.Name == "raw", op.Name == "triple", true)
		return r.v.locate(r.at, err)
	}
	if r.v.stats != nil {
		r.v.stats.FallbackOps++
	}
	var text string
	if op.Name == "triple" {
		text, err = r.frame.Scope.EchoTriple(x)
	} else {
		text, err = r.frame.Scope.Echo(x, op.Name == "raw")
	}
	if err != nil {
		return r.v.locate(op.Open, err)
	}
	return r.v.locate(op.Open, r.frame.Output.WriteCharged(text))
}

// ChargeOp checks cancellation and charges one template operation.
func (r *CompiledRuntime) ChargeOp() error {
	if err := r.CheckDone(); err != nil {
		return err
	}
	return r.ChargeWork(1)
}

// ChargeLoop charges one iteration against the shared iteration limit.
func (r *CompiledRuntime) ChargeLoop() error { return r.v.b.ChargeIteration() }

// CheckDone checks the render's cancellation context.
func (r *CompiledRuntime) CheckDone() error { return r.v.b.CheckCancellation() }

// ChargeWork charges against the shared work limit.
func (r *CompiledRuntime) ChargeWork(n int) error { return r.v.b.ChargeWork(n) }

// ChargeExpansion charges against the shared expansion limit.
func (r *CompiledRuntime) ChargeExpansion(n int) error { return r.v.b.ChargeExpansion(n) }

// ExprStep charges an expression node at the supplied source byte offset.
func (r *CompiledRuntime) ExprStep(offset, work int) error {
	r.at = span.Span{File: 1, Start: offset}
	if err := r.ChargeOp(); err != nil {
		return err
	}
	return r.ChargeWork(work)
}

// WriteText writes a literal template chunk.
func (r *CompiledRuntime) WriteText(s string) error { return r.frame.Output.WriteText(s) }

// Lookup probes a binding without metering. It declines values that would
// require copying an addressable aggregate. Use HasBinding for presence alone.
func (r *CompiledRuntime) Lookup(key string) (any, bool) {
	return r.frame.Scope.CompiledLookup(key)
}

// LookupFieldReceiver is a read-only probe for generated field access. If
// borrowed is true, the returned pointer is the address of a value binding,
// not a pointer binding. Generated code must not mutate through it.
func (r *CompiledRuntime) LookupFieldReceiver(key string) (data any, borrowed, ok bool) {
	return r.frame.Scope.CompiledFieldReceiver(key)
}

// HasBinding reports whether a name is bound, even if Lookup would decline it.
// For example, generated builtin calls use it to detect lexical shadowing.
func (r *CompiledRuntime) HasBinding(key string) bool { return r.frame.Scope.HasBinding(key) }

// Data reads a binding, returning nil if it does not exist.
func (r *CompiledRuntime) Data(key string) any {
	x, _ := r.frame.Scope.Lookup(key)
	return x.Unwrap()
}

// LookupStrict returns a missing-key error when a binding is absent.
func (r *CompiledRuntime) LookupStrict(key string) (any, error) {
	x, ok := r.frame.Scope.Lookup(key)
	if !ok {
		return nil, fmt.Errorf("%w: identifier %q", ErrMissingKey, key)
	}
	return x.Unwrap(), nil
}

// PushScope creates a lexical scope and returns a function to restore it.
func (r *CompiledRuntime) PushScope() func() {
	prior := r.frame
	r.frame.Scope = prior.Scope.Child()
	return func() { r.frame = prior }
}

// Bind sets a renderer-provided local in the current scope.
func (r *CompiledRuntime) Bind(key string, x any) { r.frame.Scope.Bind(key, value.Wrap(x)) }

// Unbind masks a binding in the current scope.
func (r *CompiledRuntime) Unbind(key string) { r.frame.Scope.Unbind(key) }

// EnterLoop installs lazy foreach metadata on a fresh iteration scope.
func (r *CompiledRuntime) EnterLoop(index, count int) {
	r.frame.EnterLoop(index, count)
}

// Loop returns foreach metadata, materializing it on first access.
func (r *CompiledRuntime) Loop() *Loop { l, _ := r.Data("loop").(*Loop); return l }

// EvalExpr evaluates the pre-parsed operand of a generated operation.
func (r *CompiledRuntime) EvalExpr(op, arg int) (any, error) {
	x, err := r.frame.Scope.EvalWithRecover(r.ops[op].Args[arg])
	return x.Unwrap(), err
}

// EvalTruth tests the pre-parsed operand of a generated operation.
func (r *CompiledRuntime) EvalTruth(op, arg int) (bool, error) {
	return r.frame.Scope.Test(r.ops[op].Args[arg])
}

// ExecStmts executes the pre-parsed statements of a generated operation.
func (r *CompiledRuntime) ExecStmts(op int) error { return r.frame.Scope.Exec(r.ops[op].Steps) }

func (e *Engine) prependedOverrides(key string) bool {
	if len(e.cfg.prepended) == 0 {
		return false
	}
	for i := len(e.cfg.prepended) - 1; i >= 0; i-- {
		if e.cfg.prepended[i].Exists(key) {
			return true
		}
	}
	return false
}

func (e *Engine) resolveView(key string, b *budget.Budget) (*compiledView, error) {
	if err := ValidateViewName(key); err != nil {
		return nil, err
	}
	a := e.artifacts[key]
	runtimeTransforms := e.cfg.hasPrecompilers || len(e.cfg.echoTransforms) > 0
	if a != nil && !runtimeTransforms && !e.prependedOverrides(key) {
		if err := b.CheckCancellation(); err != nil {
			return nil, err
		}
		limit := e.cfg.limits.maxSourceBytes
		if len(a.metadata.Original) > limit || len(a.metadata.Text) > limit {
			return nil, sourceLimit(key)
		}
		if err := b.ChargeWork(len(a.metadata.Original)); err != nil {
			return nil, err
		}
		if a.canReuse(e.cfg.limits.maxParseDepth) {
			return a.view, a.view.programErr
		}
		src := Source{Name: a.metadata.File, Text: a.metadata.Text, Revision: a.view.key.revision}
		return e.compileParsed(key, src, compileKey{view: key, file: src.Name, revision: src.Revision, hash: a.view.key.hash}, b, a)
	}
	src, err := e.cfg.loadView(key)
	if errors.Is(err, ErrMissingView) && a != nil {
		src = Source{Name: a.metadata.File, Text: a.metadata.Original, Revision: a.view.key.revision}
	} else if err != nil {
		return nil, err
	}
	return e.compile(key, src, b)
}

func (e *Engine) viewExists(name string) bool {
	if e.artifacts[name] != nil {
		return true
	}
	return e.cfg.loader != nil && e.cfg.loader.Exists(name)
}

func (v *viewRun) runGenerated(block compiledBlock, f render.Frame) error {
	return block.run(&CompiledRuntime{v: v, frame: f, ops: block.ops, at: span.Span{File: 1}})
}

func (v *viewRun) generated(ops []ir.Op, f render.Frame) (bool, error) {
	block, ok := v.p.blocks[&ops[0]]
	if !ok || len(block.ops) != len(ops) {
		return false, nil
	}
	return true, v.runGenerated(block, f)
}

// ChargeField accounts for a generated direct field access, including the
// runtime's shared descriptor initialization on first use.
func ChargeField[T any](r *CompiledRuntime, member string, pointer bool) error {
	if err := r.ChargeWork(1); err != nil {
		return err
	}
	if err := r.ChargeWork(len(member)); err != nil {
		return err
	}
	return value.ChargeDirectField(reflect.TypeFor[T](), pointer, r.v.b)
}

// ChargeMethod accounts for a generated direct Go method call, including the
// runtime's shared descriptor initialization on first use.
func ChargeMethod[T any](r *CompiledRuntime, member string, pointer bool) error {
	if err := r.ChargeWork(1); err != nil {
		return err
	}
	if err := r.ChargeWork(len(member)); err != nil {
		return err
	}
	return value.ChargeDirectMethod(reflect.TypeFor[T](), pointer, r.v.b)
}

// Context returns the active render context for direct generated host calls.
func (r *CompiledRuntime) Context() context.Context {
	if r.v.ctx == nil {
		return context.Background()
	}
	return r.v.ctx
}

// EnterCall reserves dispatch, argument work, and recursion depth for a direct
// generated host call. Pair with LeaveCall.
func (r *CompiledRuntime) EnterCall(offset, argc int) error {
	r.ExpressionsAt(offset)
	if err := r.CheckDone(); err != nil {
		return err
	}
	if err := r.ChargeWork(1 + argc); err != nil {
		return err
	}
	return r.v.b.PushDepth()
}

// LeaveCall releases the recursion depth reserved by EnterCall.
func (r *CompiledRuntime) LeaveCall() { r.v.b.PopDepth() }

// ErrNilSelect returns the canonical error for selecting a field or method on nil.
func ErrNilSelect() error { return errors.New("cannot select field through nil") }

// IsNilReceiver reports whether an interface value wraps a nil pointer.
func IsNilReceiver(v any) bool { return value.IsNilReceiver(v) }

// ChargeConcat checks and charges the allocation for generated string addition.
func (r *CompiledRuntime) ChargeConcat(offset int, a, b string) error {
	r.at = span.Span{File: 1, Start: offset}
	if err := r.ChargeWork(1); err != nil {
		return err
	}
	if len(b) > math.MaxInt-len(a) {
		return &budget.Error{Kind: budget.KindLimit, Resource: "string length"}
	}
	n := len(a) + len(b)
	if err := r.v.b.CheckOutput(n); err != nil {
		return err
	}
	return r.ChargeWork(n)
}

// ValidIntOp reports whether the given int operation can execute directly.
func ValidIntOp(a, b int, op byte) bool {
	switch op {
	case '+':
		return !(b > 0 && a > math.MaxInt-b || b < 0 && a < math.MinInt-b)
	case '-':
		return !(b < 0 && a > math.MaxInt+b || b > 0 && a < math.MinInt+b)
	case '*':
		return a == 0 || b == 0 || !(a == math.MinInt && b == -1 || b == math.MinInt && a == -1) && (a*b)/b == a
	case '/':
		return b != 0 && !(a == math.MinInt && b == -1)
	case '%':
		return b != 0
	}
	return false
}

// ExpressionsAt marks a generated operand's diagnostic position, for example
// before charging arithmetic or container traversal work.
func (r *CompiledRuntime) ExpressionsAt(offset int) { r.at = span.Span{File: 1, Start: offset} }

// LenCall charges the dispatch and depth for the generated len/count builtin.
// The caller has already checked that the name is not shadowed.
func (r *CompiledRuntime) LenCall(offset int) error {
	r.ExpressionsAt(offset)
	if err := r.ChargeOp(); err != nil {
		return err
	}
	if err := r.v.b.PushDepth(); err != nil {
		return err
	}
	r.v.b.PopDepth()
	return nil
}

// IfOp executes a generated two-way branch. Other branch families use RunOp.
func (r *CompiledRuntime) IfOp(index int, cond func(*CompiledRuntime) (any, bool, error)) (err error) {
	if r.Done() {
		return nil
	}
	if err = r.begin(index); err != nil {
		return err
	}
	op := &r.ops[index]
	defer func() {
		if p := recover(); p != nil {
			if r.v.repanic {
				panic(p)
			}
			err = r.v.locate(op.Open, errors.New("render callback panicked"))
		}
	}()
	x, fast, err := cond(r)
	if err != nil {
		return r.v.locate(r.at, err)
	}
	var yes bool
	if fast {
		b, ok := x.(bool)
		if !ok {
			if r.v.stats != nil {
				r.v.stats.FallbackOps++
			}
			yes, err = r.EvalTruth(index, 0)
			if err != nil {
				return r.v.locate(op.Open, err)
			}
		} else {
			yes = b
			r.fast()
		}
	} else {
		if r.v.stats != nil {
			r.v.stats.FallbackOps++
		}
		yes, err = r.EvalTruth(index, 0)
		if err != nil {
			return r.v.locate(op.Open, err)
		}
	}
	f := r.frame
	f.Scope = f.Scope.Child()
	if yes != (op.Name == "unless") {
		return r.v.machine().Run(op.Body, f)
	}
	if len(op.Branches) > 0 {
		return r.v.machine().Run(op.Branches[0].Body, f)
	}
	return nil
}

func decodeCompiledProgram(data string, dst *ast.Template) error {
	if strings.HasPrefix(data, "\x00") {
		return gob.NewDecoder(strings.NewReader(data[1:])).Decode(dst)
	}
	return json.Unmarshal([]byte(data), dst)
}

// StaticInclude executes a generated literal include through the current session.
// Its expression and load charges are the same as those of a dynamic include.
func (r *CompiledRuntime) StaticInclude(index int, name string) (err error) {
	if r.Done() {
		return nil
	}
	if err = r.begin(index); err != nil {
		return err
	}
	op := &r.ops[index]
	defer r.guardOp(op.Open, &err)
	err = r.v.includeNamed(op, r.frame, func(x *ast.Expr) (string, error) {
		if err := r.ExprStep(x.Span.Start, len(x.Value)); err != nil {
			return "", r.v.locate(x.Span, err)
		}
		r.fast()
		return name, nil
	})
	return r.v.locate(op.Open, err)
}

// StaticComponent resolves a generated component's precomputed candidate names.
// Host factories and prefix handlers still take precedence over anonymous views.
func (r *CompiledRuntime) StaticComponent(index int, candidates []string) (err error) {
	if r.Done() {
		return nil
	}
	if err = r.begin(index); err != nil {
		return err
	}
	op := &r.ops[index]
	defer r.guardOp(op.Open, &err)
	return r.v.locate(op.Open, r.v.renderComponentCandidates(op, r.frame, candidates))
}

func (r *CompiledRuntime) guardOp(at span.Span, err *error) {
	if p := recover(); p != nil {
		if r.v.repanic {
			panic(p)
		}
		*err = r.v.locate(at, errors.New("render callback panicked"))
	}
}

// ForeachOp executes a generated foreach or forelse block. Iteration and
// control transfer follow the same rules as interpreted loops.
func (r *CompiledRuntime) ForeachOp(index int, body, empty func(*CompiledRuntime) error) (err error) {
	if r.Done() {
		return nil
	}
	if err = r.begin(index); err != nil {
		return err
	}
	op := &r.ops[index]
	defer r.guardOp(op.Open, &err)
	r.fast()
	if r.v.stats != nil {
		r.v.stats.FallbackOps++
	} // the iterable uses its cached evaluator
	child := func(ops []ir.Op, run func(*CompiledRuntime) error) func(render.Frame) error {
		if run == nil {
			return nil
		}
		return func(f render.Frame) error {
			prior := *r
			r.frame = f
			r.ops = ops
			r.at = span.Span{File: 1}
			err := run(r)
			*r = prior
			return err
		}
	}
	var emptyBody func(render.Frame) error
	if empty != nil {
		emptyBody = child(op.Branches[0].Body, empty)
	}
	return r.v.locate(op.Open, r.v.machine().Foreach(op, r.frame, child(op.Body, body), emptyBody))
}
