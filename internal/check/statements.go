package check

import (
	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/span"
)

type flow struct {
	loop, breakable bool
	returns         *[]term
}

func (w *walker) steps(s *scope, steps []*ast.Stmt, f flow) {
	for _, q := range steps {
		w.statement(s, q, f)
	}
}
func (w *walker) statement(s *scope, q *ast.Stmt, f flow) {
	if q == nil {
		return
	}
	at := q.Span
	start := w.a.issues
	switch q.Op {
	case "expr":
		w.materialize(at, w.expr(s, q.Right[0]))
	case "return":
		if f.returns == nil || len(q.Right) > 1 {
			w.err(at, "return", "return requires a closure and at most one result")
			return
		}
		v := nilTerm
		if len(q.Right) == 1 {
			v = w.expr(s, q.Right[0])
		}
		*f.returns = append(*f.returns, v)
	case "break", "continue":
		if q.Op == "break" && !f.breakable || q.Op == "continue" && !f.loop {
			w.err(at, "control-flow", "%s has no enclosing control construct", q.Op)
			return
		}
	case "if", "switch":
		setup := child(s)
		w.statement(setup, q.Init, f)
		test := boolean
		if q.Test != nil {
			test = w.expr(setup, q.Test)
		}
		if q.Op == "if" {
			w.condition(q.Test.Span, test)
			w.steps(child(setup), q.Body, f)
			w.steps(child(setup), q.Else, f)
		} else {
			f.breakable = true
			for _, arm := range q.Cases {
				for _, x := range arm.Tests {
					w.binary(x.Span, "==", test, w.expr(setup, x))
				}
				w.steps(child(setup), arm.Body, f)
			}
		}
	case "for", "range":
		w.loopStatement(s, q, f, nil)
	default:
		vals := make([]term, 0, len(q.Right))
		for _, x := range q.Right {
			vals = append(vals, w.expr(s, x))
		}
		switch q.Op {
		case ":=", "=":
			w.assign(s, at, q.Left, vals, q.Op == ":=")
		case "++", "--", "+=", "-=", "*=", "/=", "%=":
			if len(q.Left) != 1 || q.Left[0].Kind != ast.Ident || q.Left[0].Value == "_" {
				w.err(at, "assignment", "compound assignment needs one writable local identifier")
				return
			}
			b, ok := s.exact(q.Left[0].Value)
			if !ok || !b.writable {
				w.err(at, "assignment", "%q is not a writable render-local binding", q.Left[0].Value)
				return
			}
			var r term
			if q.Op == "++" || q.Op == "--" {
				r = intConst(1)
				if !b.value.bad && !b.value.isDynamic() && !number(b.value) {
					w.err(at, "assignment", "increment and decrement require a number")
					return
				}
			} else {
				if len(vals) != 1 {
					w.err(at, "assignment", "compound assignment needs one right operand")
					return
				}
				r = vals[0]
			}
			w.assign(s, at, q.Left, []term{w.binary(at, q.Op[:1], b.value, r)}, false)
		}
	}
	if start == w.a.issues {
		w.valid(at, "statement", "checked statement")
	}
}
func (w *walker) assign(s *scope, at span.Span, left []*ast.Expr, right []term, declare bool) {
	if len(left) != len(right) {
		w.err(at, "assignment", "assignment has %d targets and %d values", len(left), len(right))
		return
	}
	fresh := false
	seen := map[string]bool{}
	for i, x := range left {
		v := right[i]
		if x.Kind != ast.Ident {
			if !declare && x.Kind == ast.Index {
				w.expr(s, x)
				w.materialize(at, v)
				w.note(x.Span, OutcomeDynamic, "collection-write", "indexed assignment writes a render-scoped collection handle at runtime", "")
				continue
			}
			w.err(x.Span, "assignment", "only a render-local identifier is writable")
			continue
		}
		n := x.Value
		if n == "_" {
			w.materialize(at, v)
			continue
		}
		b, ok := s.names[n]
		if !declare {
			b, ok = s.exact(n)
		}
		if declare && seen[n] {
			w.err(x.Span, "assignment", "duplicate declaration of %q", n)
			continue
		}
		seen[n] = true
		if declare && (!ok || !b.writable) {
			fresh = true
			v = w.materialize(x.Span, v)
			v.addr = false
			s.set(n, v, true)
			if v.isDynamic() {
				w.deferSite(x.Span, "binding-dynamic", "local type depends on runtime data")
			} else if !v.bad {
				w.valid(x.Span, "binding", "declared "+n)
			}
			continue
		}
		if !ok || !b.writable {
			w.err(x.Span, "assignment", "%q is not a writable render-local binding", n)
			continue
		}
		if v.bad || b.value.bad {
			continue
		}
		dst := b.value
		if dst.t != nil {
			switch assignable(v, dst.t) {
			case OutcomeInvalid:
				w.err(x.Span, "assignment", "cannot assign %s to local %s of type %s", v, n, dst)
			case OutcomeDynamic:
				w.deferSite(x.Span, "assignment-dynamic", "assignment depends on runtime type")
			default:
				w.valid(x.Span, "assignment", "checked assignment to "+n)
			}
		} else if !dst.isDynamic() && !dst.nilValue && !same(v, dst) && !v.isDynamic() && !(v.nilValue && nilable(dst)) {
			w.err(x.Span, "assignment", "cannot assign %s to local %s of type %s", v, n, dst)
		}
		// Invalidate refined aggregate shapes in the owning scope after a
		// write, including conditional writes. The Go type is unchanged.
		frame := s
		for {
			if _, exists := frame.names[n]; exists {
				break
			}
			frame = frame.parent
		}
		dst.items, dst.fields, dst.elem, dst.key = nil, nil, nil, nil
		if dst.nilValue || dst.closure != nil {
			dst = dynamic
		}
		if dst.tag == "object" {
			dst.open = true
			dst.key, dst.elem = &dynamic, &dynamic
		}
		frame.set(n, dst, true)
	}
	if declare && !fresh {
		w.err(at, "assignment", "short declaration requires a new binding")
	}
}

func (w *walker) loopStatement(s *scope, q *ast.Stmt, f flow, body func(*scope, flow)) {
	local := child(s)
	if q.Op == "range" {
		input := q.Right
		if q.Init != nil {
			input = q.Init.Right
		}
		if len(input) != 1 {
			w.err(q.Span, "range", "range requires one iterable")
			return
		}
		v := w.materialize(input[0].Span, w.expr(s, input[0]))
		key, item, one := w.iterable(input[0].Span, v, true)
		if body != nil && one {
			key = w.err(input[0].Span, "range", "template @for cannot iterate an integer; use a classic @for header or a range expression")
			item = invalid
			one = false
		}
		if q.Init != nil {
			n := len(q.Init.Left)
			if n > 2 || one && n > 1 {
				w.err(q.Init.Span, "range", "too many range bindings")
			} else {
				w.assign(local, q.Init.Span, q.Init.Left, []term{key, item}[:n], q.Init.Op == ":= range")
			}
		}
	} else {
		w.statement(local, q.Init, f)
		if q.Test != nil {
			w.condition(q.Test.Span, w.expr(local, q.Test))
		}
	}
	f.loop, f.breakable = true, true
	if body != nil {
		body(local, f)
	} else {
		w.steps(child(local), q.Body, f)
	}
	if q.Op != "range" {
		w.statement(local, q.Post, flow{})
	}
}

func (w *walker) callClosure(at span.Span, fn term, args []term, optional bool) term {
	x := fn.closure
	w.calledClosures[x] = true
	if len(args) < len(x.Params) || !optional && len(args) != len(x.Params) {
		return w.err(at, "arity", "closure requires %d arguments, got %d", len(x.Params), len(args))
	}
	if w.closures[x] {
		return w.deferSite(at, "closure-dynamic", "recursive closure result depends on runtime flow")
	}
	w.closures[x] = true
	defer delete(w.closures, x)
	s := child(fn.capture)
	for i, n := range x.Params {
		v := w.materialize(at, args[i])
		v.addr = false
		s.set(n, v, true)
	}
	if x.X != nil {
		return w.expr(s, x.X)
	}
	var outcomes []term
	w.steps(s, x.Body, flow{returns: &outcomes})
	if len(outcomes) == 0 {
		return nilTerm
	}
	v := outcomes[0]
	for _, next := range outcomes[1:] {
		v = w.unify(at, v, next)
	}
	if !returns(x.Body) && !v.nilValue && !nilable(v) && !v.bad {
		return w.deferSite(at, "closure-dynamic", "closure can fall through without returning a value")
	}
	return v
}
func returns(steps []*ast.Stmt) bool {
	for _, s := range steps {
		if s.Op == "return" || s.Op == "if" && returns(s.Body) && returns(s.Else) {
			return true
		}
	}
	return false
}
