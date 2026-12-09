package check

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"math/big"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/span"
)

type walker struct {
	a              *analyzer
	source         *source
	htmlInput      htmlContext
	ancestors      []map[string]term
	echoValues     map[int]term
	pendingLayouts []*ast.Node
	fields         map[types.Type]map[string]term
	closures       map[*ast.Expr]bool
	closureTerms   []term
	queuedClosures map[*ast.Expr]bool
	calledClosures map[*ast.Expr]bool
}

func (w *walker) note(at span.Span, o Outcome, code, msg, help string) {
	w.a.add(w.source, at, o, code, msg, help)
}
func (w *walker) err(at span.Span, code, msg string, args ...any) term {
	w.note(at, OutcomeInvalid, code, fmt.Sprintf(msg, args...), "")
	return invalid
}
func (w *walker) deferSite(at span.Span, code, msg string) term {
	w.note(at, OutcomeDynamic, code, msg, "")
	return dynamic
}
func (w *walker) valid(at span.Span, code, msg string) { w.note(at, OutcomeValid, code, msg, "") }
func (w *walker) expr(s *scope, x *ast.Expr) term      { return w.expression(s, x, false, false) }
func (w *walker) expression(s *scope, x *ast.Expr, probe, callee bool) term {
	if x == nil {
		return invalid
	}
	start := w.a.issues
	v := w.dispatch(s, x, probe, callee)
	switch {
	case v.bad:
	case v.isDynamic():
		w.note(x.Span, OutcomeDynamic, "expression-dynamic", "expression type depends on runtime data", "")
	default:
		if start == w.a.issues {
			w.valid(x.Span, "expression", "checked expression")
		}
	}
	return v
}
func (w *walker) dispatch(s *scope, x *ast.Expr, probe, callee bool) term {
	at := x.Span
	switch x.Kind {
	case ast.Literal:
		v := literal(x)
		if v.bad {
			return w.err(at, "constant", "invalid or oversized literal")
		}
		return v
	case ast.Ident:
		if x.Value == "_" {
			return w.err(at, "binding", "blank identifier cannot be read")
		}
		h := w.builtin(x.Value)
		namespace := isNamespace(x.Value)
		errors := x.Value == "errors" && w.a.cfg.Laravel
		var assumed *term
		for frame := s; frame != nil; frame = frame.parent {
			if b, ok := frame.names[x.Value]; ok {
				return b.value
			}
			if frame.assumedFallback {
				assumed = frame.fallback
				continue
			}
			if frame.fallback != nil {
				// An unknown key can override any lower-priority binding,
				// including an installed helper or namespace.
				if _, shadow := frame.parent.exact(x.Value); shadow || h != nil || namespace || errors {
					return dynamic
				}
				return *frame.fallback
			}
		}
		if h != nil {
			if x.Value == "js" {
				return term{fn: h, tag: "namespace", ns: "js", fields: namespaceMembers("js")}
			}
			return term{fn: h}
		}
		if namespace {
			return term{tag: "namespace", fields: namespaceMembers(x.Value), ns: x.Value}
		}
		if errors {
			return errorBag()
		}
		if assumed != nil {
			return *assumed
		}
		if probe {
			return nilTerm
		}
		return w.err(at, "binding", "unknown binding %q", x.Value)
	case ast.Group:
		return w.expression(s, x.X, probe, callee)
	case ast.Unary:
		v := w.expr(s, x.X)
		if v.bad || v.isDynamic() {
			return v
		}
		switch x.Op {
		case "!":
			if !boollike(v) {
				return w.err(at, "operator", "! requires bool, got %s", v)
			}
			if v.c != nil {
				v.c = constant.UnaryOp(token.NOT, v.c, 0)
			}
		case "+", "-":
			if !number(v) {
				return w.err(at, "operator", "%s requires a real number, got %s", x.Op, v)
			}
			if v.c != nil && x.Op == "-" {
				v.c = constant.UnaryOp(token.SUB, v.c, 0)
			}
		}
		v.addr = false
		return v
	case ast.Binary:
		l := w.expression(s, x.X, x.Op == "??", false)
		r := w.expr(s, x.Y)
		if x.Op == "??" {
			if l.nilValue {
				return r
			}
			return w.unify(at, l, r)
		}
		return w.binary(at, x.Op, l, r)
	case ast.Ternary:
		cond := w.expr(s, x.X)
		ok := w.condition(x.X.Span, cond)
		left := cond
		if x.Y != nil {
			left = w.expression(s, x.Y, probe, false)
		}
		right := w.expression(s, x.Z, probe, false)
		result := w.unify(at, left, right)
		if !ok {
			return invalid
		}
		if !result.bad && cond.c != nil && cond.c.Kind() == constant.Bool {
			if constant.BoolVal(cond.c) {
				return left
			}
			return right
		}
		return result
	case ast.Select:
		r := w.expression(s, x.X, probe || x.Op == "?.", false)
		return w.selectMember(at, r, x.Value, probe || x.Op == "?.", callee)
	case ast.Index, ast.Slice:
		return w.index(s, x, probe || x.Op == "?.")
	case ast.Call:
		fn := w.expression(s, x.X, probe, true)
		if fn.nilValue && (probe || optionalCallee(x.X)) {
			return nilTerm
		}
		args := make([]term, 0, len(x.Args))
		for _, arg := range x.Args {
			probeArg := fn.fn != nil && (fn.fn.name == "empty" || fn.fn.name == "isset")
			args = append(args, w.expression(s, arg, probeArg, false))
		}
		return w.invoke(at, fn, args)
	case ast.List:
		items := make([]term, 0, len(x.Args))
		bad := false
		for _, arg := range x.Args {
			v := w.expr(s, arg)
			bad = bad || w.materialize(arg.Span, v).bad
			items = append(items, v)
		}
		if bad {
			return invalid
		}
		return term{t: types.NewSlice(anyType), items: items}
	case ast.Map:
		v := term{tag: "object", fields: map[string]term{}}
		keys := []term{}
		for _, e := range x.Entries {
			var k term
			if !e.Computed && e.Key.Kind == ast.Ident {
				k = str(e.Key.Value)
			} else {
				k = w.expr(s, e.Key)
			}
			if k.bad {
				v.bad = true
			}
			if !k.isDynamic() && !k.bad && !stringlike(k) && !intlike(k) {
				w.err(e.Key.Span, "map-key", "object key must be a string or integer")
				v.bad = true
			}
			value := w.materialize(e.Value.Span, w.expr(s, e.Value))
			v.bad = v.bad || value.bad
			keys = append(keys, k)
			v.items = append(v.items, value)
			if id, ok := k.str(); ok {
				v.fields[id] = value
			} else {
				v.open = true
			}
		}
		k, el := common(keys), common(v.items)
		v.key, v.elem = &k, &el
		return v
	case ast.Closure:
		seen := map[string]bool{}
		for _, p := range x.Params {
			if p == "_" {
				continue
			}
			if seen[p] {
				return w.err(at, "closure", "duplicate closure parameter %q", p)
			}
			seen[p] = true
		}
		f := term{closure: x, capture: s}
		if !w.queuedClosures[x] {
			w.closureTerms = append(w.closureTerms, f)
			w.queuedClosures[x] = true
		}
		return f
	}
	return w.deferSite(at, "expression-dynamic", "unsupported expression shape")
}

func optionalCallee(x *ast.Expr) bool {
	for x != nil {
		if (x.Kind == ast.Select || x.Kind == ast.Index || x.Kind == ast.Slice) && x.Op == "?." {
			return true
		}
		switch x.Kind {
		case ast.Group, ast.Select, ast.Index, ast.Slice, ast.Call:
			x = x.X
		default:
			return false
		}
	}
	return false
}

func literal(x *ast.Expr) term {
	s := x.Value
	switch s {
	case "nil":
		return nilTerm
	case "true", "false":
		v := boolean
		v.c = constant.MakeBool(s == "true")
		return v
	case "":
		return invalid
	}
	if strings.ContainsRune("'\x22`", rune(s[0])) {
		if strVal, ok := eval.LiteralString(x); ok {
			return str(strVal)
		}
		return invalid
	}
	if len(s) > 4096 {
		return invalid
	}
	flags := ".eE"
	exponents := "eE"
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		flags = ".pP"
		exponents = "pP"
	}
	if strings.ContainsAny(s, flags) {
		if i := strings.IndexAny(s, exponents); i >= 0 {
			n, err := strconv.ParseInt(strings.ReplaceAll(s[i+1:], "_", ""), 10, 32)
			if err != nil || n < -16384 || n > 16384 {
				return invalid
			}
		}
		v := floating
		v.c = constant.MakeFromLiteral(s, token.FLOAT, 0)
		if v.c.Kind() != constant.Unknown {
			return v
		}
	} else {
		v := integer
		v.c = constant.MakeFromLiteral(s, token.INT, 0)
		if v.c.Kind() != constant.Unknown {
			return v
		}
	}
	return invalid
}

func (w *walker) materialize(at span.Span, v term) term {
	if v.c != nil && !fits(v.c, v.t) {
		return w.err(at, "constant", "constant does not fit %s", v)
	}
	v.c = nil
	return v
}
func (w *walker) condition(at span.Span, v term) bool {
	if v.bad {
		return false
	}
	if !v.isDynamic() && !boollike(v) {
		w.err(at, "condition", "condition must be bool, got %s", v)
		return false
	}
	return true
}
func (w *walker) unify(at span.Span, l, r term) term {
	switch {
	case l.bad || r.bad:
		return invalid
	case l.isDynamic() || r.isDynamic():
		return dynamic
	case same(l, r):
		return mergeRefinements(l, r)
	case l.nilValue && nilable(r), r.nilValue && nilable(l):
		// A possibly nil value cannot carry evidence about an aggregate.
		if l.nilValue {
			l = r
		}
		if l.tag == "object" {
			return term{tag: "object", open: true, key: &dynamic, elem: &dynamic}
		}
		return term{t: l.t, tag: l.tag, ns: l.ns}
	case l.c != nil && r.c != nil && number(l) && number(r):
		return floating
	case l.c != nil && fits(l.c, r.t):
		r.c = nil
		r.addr = false
		return r
	case r.c != nil && fits(r.c, l.t):
		l.c = nil
		l.addr = false
		return l
	}
	return w.err(at, "branch-type", "incompatible branch types %s and %s", l, r)
}

var tokens = map[string]token.Token{"+": token.ADD, "-": token.SUB, "*": token.MUL, "/": token.QUO, "%": token.REM, "<": token.LSS, "<=": token.LEQ, ">": token.GTR, ">=": token.GEQ, "==": token.EQL, "!=": token.NEQ}

func magnitude(c constant.Value) int {
	switch n := constant.Val(c).(type) {
	case *big.Int:
		return n.BitLen()
	case *big.Rat:
		return n.Num().BitLen() + n.Denom().BitLen()
	case *big.Float:
		return int(n.Prec())
	}
	return 64
}
func (w *walker) binary(at span.Span, op string, l, r term) term {
	if l.bad || r.bad {
		return invalid
	}
	if op == ".." {
		return w.rangeValue(at, []term{l, r})
	}
	if op == "&&" || op == "||" {
		if !w.condition(at, l) || !w.condition(at, r) {
			return invalid
		}
		if l.isDynamic() || r.isDynamic() {
			return dynamic
		}
		res := w.unify(at, l, r)
		if l.c != nil && r.c != nil {
			left, right := constant.BoolVal(l.c), constant.BoolVal(r.c)
			res.c = constant.MakeBool(op == "&&" && left && right || op == "||" && (left || right))
		}
		return res
	}
	equality := op == "==" || op == "!="
	ordering := op == "<" || op == "<=" || op == ">" || op == ">="
	fail := func() term { return w.err(at, "operator", "operator %s does not accept %s and %s", op, l, r) }
	if l.isDynamic() || r.isDynamic() {
		known := r
		if r.isDynamic() {
			known = l
		}
		if !known.isDynamic() && !equality && !(number(known) || ((op == "+" || ordering) && stringlike(known))) {
			return fail()
		}
		return dynamic
	}
	if equality {
		if l.nilValue || r.nilValue {
			other := r
			if r.nilValue {
				other = l
			}
			if !nilable(other) {
				return fail()
			}
			return boolean
		}
		if l.t == nil || r.t == nil || !types.Comparable(l.t) || !types.Comparable(r.t) || special(l) == "object" || special(r) == "object" {
			// Ordered objects and collections are pointer values at runtime.
			if !same(l, r) || special(l) != "collection" && special(l) != "object" {
				return fail()
			}
		}
		if l.t != nil && r.t != nil && (dynamicEquality(l.t, map[types.Type]bool{}) || dynamicEquality(r.t, map[types.Type]bool{})) {
			return dynamic
		}
	} else if !(number(l) && number(r) || (op == "+" || ordering) && stringlike(l) && stringlike(r)) ||
		op == "%" && (!intlike(l) || !intlike(r)) {
		return fail()
	}
	if l.c != nil && r.c != nil {
		t := tokens[op]
		if (op == "/" || op == "%") && constant.Sign(r.c) == 0 {
			return w.err(at, "operator", "division by zero")
		}
		if number(l) && number(r) && magnitude(l.c)+magnitude(r.c) > 16384 {
			return w.err(at, "constant", "numeric constant size limit exceeded")
		}
		if equality || ordering {
			if l.c.Kind() != r.c.Kind() && !(number(l) && number(r)) {
				return fail()
			}
			v := boolean
			v.c = constant.MakeBool(constant.Compare(l.c, t, r.c))
			return v
		}
		v := l
		if number(l) && number(r) && (!intlike(l) || !intlike(r)) {
			v = floating
		}
		if op == "/" && intlike(l) && intlike(r) {
			t = token.QUO_ASSIGN
		}
		v.c = constant.BinaryOp(l.c, t, r.c)
		return v
	}
	if !same(l, r) {
		if l.c != nil && fits(l.c, r.t) {
			l = r
		} else if r.c == nil || !fits(r.c, l.t) {
			return fail()
		}
	}
	if equality || ordering {
		return boolean
	}
	if (op == "/" || op == "%") && r.c != nil && constant.Sign(r.c) == 0 {
		return w.err(at, "operator", "division by zero")
	}
	l.c = nil
	l.addr = false
	return l
}

func dynamicEquality(t types.Type, seen map[types.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch v := under(t).(type) {
	case *types.Interface:
		return true
	case *types.Array:
		return dynamicEquality(v.Elem(), seen)
	case *types.Struct:
		for i := 0; i < v.NumFields(); i++ {
			if v.Field(i).Name() != "_" && dynamicEquality(v.Field(i).Type(), seen) {
				return true
			}
		}
	}
	return false
}

func common(terms []term) term {
	if len(terms) == 0 {
		return dynamic
	}
	v := terms[0]
	for _, other := range terms[1:] {
		v = mergeRefinements(v, other)
	}
	v.c = nil
	v.addr = false
	return v
}

// mergeRefinements keeps only facts shared by two possible values. An absent
// object key is known missing only if neither arm could supply it.
func mergeRefinements(l, r term) term {
	remaining := 4096
	out := mergeShape(l, r, &remaining)
	if remaining < 0 {
		return dynamic
	}
	return out
}

func mergeShape(l, r term, remaining *int) term {
	// Shapes can share subtrees (for example {a: prev, b: prev}).
	// Bound expansion of recursively shared terms.
	if *remaining <= 0 {
		*remaining = -1
		return dynamic
	}
	*remaining -= 1
	if !same(l, r) {
		if l.nilValue && r.nilValue {
			return nilTerm
		}
		return dynamic
	}
	out := term{t: l.t, tag: l.tag, ns: l.ns, open: l.open || r.open}
	if l.c != nil && r.c != nil && l.c.Kind() == r.c.Kind() && l.c.ExactString() == r.c.ExactString() {
		out.c = l.c
	}
	if l.fields != nil && r.fields != nil {
		out.fields = make(map[string]term)
		for name, left := range l.fields {
			if right, ok := r.fields[name]; ok {
				out.fields[name] = mergeShape(left, right, remaining)
			}
		}
	}
	if l.tag == "object" && (len(l.fields) != len(out.fields) || len(r.fields) != len(out.fields)) {
		out.open = true
	}
	if l.items != nil && r.items != nil && len(l.items) == len(r.items) {
		out.items = make([]term, len(l.items))
		for i, left := range l.items {
			out.items[i] = mergeShape(left, r.items[i], remaining)
		}
	}
	if l.key != nil && r.key != nil {
		k := mergeShape(*l.key, *r.key, remaining)
		out.key = &k
	}
	if l.elem != nil && r.elem != nil {
		e := mergeShape(*l.elem, *r.elem, remaining)
		out.elem = &e
	}
	return out
}
