package eval

import (
	"errors"
	"fmt"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/runtimeerr"
	"github.com/bowerbird-si/goblade/internal/span"
	"github.com/bowerbird-si/goblade/internal/value"
)

// Error adds an original source range to a classified evaluator failure.
// The renderer can resolve the span in its source map and add the view stack.
type Error struct {
	Kind  error
	Span  span.Span
	Cause error
}

func (e *Error) Error() string      { return fmt.Sprintf("%s: %s", e.Kind, e.Cause) }
func (e *Error) Is(kind error) bool { return kind == e.Kind }
func (e *Error) Unwrap() error      { return e.Cause }

func located(at span.Span, err error) error {
	if err == nil {
		return nil
	}
	var located *Error
	if errors.As(err, &located) {
		return err
	}
	kind := runtimeerr.ErrRender
	var lim *budget.Error
	switch {
	case errors.As(err, &lim) && lim.Kind == budget.KindLimit,
		errors.Is(err, runtimeerr.ErrLimit), errors.Is(err, encode.ErrDepth), errors.Is(err, encode.ErrOutputLimit):
		kind = runtimeerr.ErrLimit
	case errors.Is(err, runtimeerr.ErrMissingKey):
		kind = runtimeerr.ErrMissingKey
	case errors.Is(err, runtimeerr.ErrType):
		kind = runtimeerr.ErrType
	}
	return &Error{Kind: kind, Span: at, Cause: err}
}

func typeError(msg string, args ...any) error {
	return &classified{runtimeerr.ErrType, fmt.Sprintf(msg, args...)}
}

type classified struct {
	kind    error
	message string
}

func (e *classified) Error() string      { return e.message }
func (e *classified) Is(kind error) bool { return kind == e.kind }

// spanStack remembers the innermost active node if stack unwinding was due to
// a panic. Error returns already carry the span of the failing operation.
type spanStack struct {
	active    span.Span
	panicking span.Span
	captured  bool
}

func (r *state) step() error {
	if err := r.Budget.CheckContext(r.Context); err != nil {
		return err
	}
	return r.Budget.ChargeWork(1)
}

// The parser bounds syntax nesting independently of MaxDepth, which counts
// render/callback frames. This backstop also bounds malformed internal trees.
const maxSyntaxDepth = 1024

func (r *state) enterSyntax(at span.Span) (span.Span, error) {
	if err := r.step(); err != nil {
		return span.Span{}, located(at, err)
	}
	if r.syntaxDepth >= maxSyntaxDepth {
		return span.Span{}, located(at, &budget.Error{Kind: budget.KindLimit, Resource: "evaluation syntax depth"})
	}
	r.syntaxDepth++
	previous := r.at.active
	r.at.active = at
	return previous, nil
}

func (r *state) leaveSyntax(previous span.Span, finished *bool) {
	if !*finished && !r.at.captured {
		r.at.panicking = r.at.active
		r.at.captured = true
	}
	r.at.active = previous
	r.syntaxDepth--
}

// recoverBoundary must be deferred by an entry point. Do not format panic
// payloads, which could contain application data or invoke user methods.
func (s *Scope) recoverBoundary(at span.Span, err *error) {
	if p := recover(); p != nil {
		if s != nil && s.state != nil && s.state.Options.Repanic {
			panic(p)
		}
		if s != nil && s.state != nil && s.state.at.captured {
			at = s.state.at.panicking
		}
		*err = located(at, errors.New("evaluation panicked"))
	}
	if s != nil && s.state != nil {
		s.state.at.captured = false
	}
}

// EvalWithRecover evaluates one expression and defaults an untyped result.
func (s *Scope) EvalWithRecover(x *ast.Expr) (v value.Value, err error) {
	at := span.Span{}
	if x != nil {
		at = x.Span
	}
	defer s.recoverBoundary(at, &err)
	if s == nil || s.state == nil {
		return value.Value{}, located(at, errors.New("uninitialized evaluation scope"))
	}
	v, err = s.evalValue(x)
	return v, located(at, err)
}

// Echo evaluates an expression and reserves its escaped or raw output.
func (s *Scope) Echo(x *ast.Expr, raw bool) (out string, err error) {
	at := span.Span{}
	if x != nil {
		at = x.Span
	}
	defer s.recoverBoundary(at, &err)
	v, err := s.EvalWithRecover(x)
	if err != nil {
		return "", err
	}
	return s.echo(v, at, raw, !s.state.WithoutDoubleEncoding)
}

// EchoTriple uses the legacy triple-brace behavior, which always double-encodes.
func (s *Scope) EchoTriple(x *ast.Expr) (string, error) {
	v, err := s.EvalWithRecover(x)
	if err != nil {
		return "", err
	}
	return s.echo(v, exprSpan(x), false, true)
}

func (s *Scope) echo(v value.Value, at span.Span, raw, double bool) (string, error) {
	out, err := value.EchoWithEncoding(v, s.state.Budget, raw, double)
	return out, located(at, err)
}

// Exec executes an @code or @let region directly in the containing template
// scope. Nested branches and closure invocations get independent frames.
func (s *Scope) Exec(steps []*ast.Stmt) (err error) {
	var at span.Span
	if len(steps) != 0 && steps[0] != nil {
		at = steps[0].Span
	}
	defer s.recoverBoundary(at, &err)
	if s == nil || s.state == nil {
		return located(at, errors.New("uninitialized evaluation scope"))
	}
	if err = s.state.Budget.CheckContext(s.state.Context); err != nil {
		return located(at, err)
	}
	_, err = s.block(steps, flowContext{})
	return err
}

// Probe evaluates a lookup while permitting missing values, as in isset.
func (s *Scope) Probe(x *ast.Expr) (v value.Value, err error) {
	at := exprSpan(x)
	defer s.recoverBoundary(at, &err)
	d, err := s.eval(x, true)
	if err != nil {
		return v, located(at, err)
	}
	v, err = d.materialize(nil)
	return v, located(at, err)
}

// Test evaluates a bool expression without applying PHP-style coercion.
func (s *Scope) Test(x *ast.Expr) (ok bool, err error) {
	defer s.recoverBoundary(exprSpan(x), &err)
	return s.test(x)
}

// Matches compares a switch operand to a case, retaining untyped constants.
func (s *Scope) Matches(current value.Value, x *ast.Expr) (ok bool, err error) {
	defer s.recoverBoundary(exprSpan(x), &err)
	d, err := s.eval(x, false)
	if err != nil {
		return false, err
	}
	eq, err := binary(datum{v: current}, d, "==", s.state.Budget)
	if err != nil {
		return false, located(exprSpan(x), err)
	}
	return condition(eq)
}
