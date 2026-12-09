package eval

import (
	"fmt"
	"go/constant"
	"reflect"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/value"
)

type flowKind uint8

const (
	normal flowKind = iota
	stopLoop
	nextIteration
	returnValue
)

type flow struct {
	kind   flowKind
	result datum
}
type flowContext struct {
	function, loop, breakable bool
}

func (s *Scope) block(steps []*ast.Stmt, c flowContext) (flow, error) {
	for _, step := range steps {
		f, err := s.stmt(step, c)
		if f.kind != normal || err != nil {
			return f, err
		}
	}
	return flow{}, nil
}

func (s *Scope) stmt(q *ast.Stmt, c flowContext) (flow, error) {
	if q == nil {
		return flow{}, typeError("missing statement")
	}
	previous, err := s.state.enterSyntax(q.Span)
	if err != nil {
		return flow{}, err
	}
	finished := false
	defer s.state.leaveSyntax(previous, &finished)
	f, err := s.statement(q, c)
	finished = true
	return f, located(q.Span, err)
}

func (s *Scope) statement(q *ast.Stmt, c flowContext) (flow, error) {
	switch q.Op {
	case "expr":
		if len(q.Right) != 1 {
			return flow{}, typeError("expected one expression statement")
		}
		_, err := s.evalValue(q.Right[0])
		return flow{}, err
	case ":=", "=", "+=", "-=", "*=", "/=", "%=", "++", "--":
		return flow{}, s.assign(q)
	case "if", "switch":
		return s.branch(q, c)
	case "for":
		return s.forLoop(q, c)
	case "range":
		return s.rangeLoop(q, c)
	case "break":
		if !c.breakable {
			return flow{}, typeError("break outside a loop or switch")
		}
		return flow{kind: stopLoop}, nil
	case "continue":
		if !c.loop {
			return flow{}, typeError("continue outside a loop")
		}
		return flow{kind: nextIteration}, nil
	case "return":
		if !c.function || len(q.Right) > 1 {
			return flow{}, typeError("return requires a closure and at most one result")
		}
		var d datum
		var err error
		if len(q.Right) == 1 {
			d, err = s.eval(q.Right[0], false)
		}
		return flow{kind: returnValue, result: d}, err
	default:
		return flow{}, typeError("unknown statement %q", q.Op)
	}
}

type target struct {
	name string
	cell *binding
	v    value.Value
}

func (s *Scope) targets(q *ast.Stmt, declare bool) ([]target, error) {
	if len(q.Left) == 0 {
		return nil, typeError("no assignment targets")
	}
	if err := s.slots(len(q.Left), 128); err != nil {
		return nil, err
	}
	t := make([]target, len(q.Left))
	var names map[string]bool
	if declare {
		names = make(map[string]bool, len(t))
	}
	fresh, lazyLoop := false, -1
	for i, x := range q.Left {
		if x == nil {
			return nil, typeError("missing assignment target")
		}
		if err := s.state.step(); err != nil {
			return nil, located(x.Span, err)
		}
		if x.Kind != ast.Ident {
			return nil, located(x.Span, typeError("only a render-local identifier is writable"))
		}
		if err := s.state.Budget.ChargeWork(len(x.Value)); err != nil {
			return nil, located(x.Span, err)
		}
		t[i].name = x.Value
		if x.Value == "_" {
			continue
		}
		if declare {
			if names[x.Value] {
				return nil, located(x.Span, typeError("duplicate declaration of %q", x.Value))
			}
			names[x.Value] = true
			t[i].cell = s.localCell(x.Value)
			if x.Value == "loop" && s.loopCount != 0 {
				t[i].cell = s.loopBinding
				if t[i].cell == nil {
					lazyLoop = i
					continue // Declared, but don't materialize it just to reject :=.
				}
			}
			if t[i].cell != nil && t[i].cell.unset {
				t[i].cell = nil
			}
			fresh = fresh || t[i].cell == nil
		} else {
			_, cell, _ := s.lookup(x.Value)
			if cell == nil {
				return nil, located(x.Span, typeError("%q is not a writable render-local binding", x.Value))
			}
			t[i].cell = cell
		}
		if t[i].cell != nil {
			t[i].v = t[i].cell.v
		}
	}
	if declare && !fresh {
		return nil, typeError("short declaration requires a new binding")
	}
	if lazyLoop >= 0 {
		t[lazyLoop].cell, t[lazyLoop].v = s.loopValue()
	}
	return t, nil
}

func assigned(d datum, t reflect.Type, b *budget.Budget) (value.Value, error) {
	v, err := d.materialize(t)
	if err != nil {
		return v, err
	}
	v, err = v.Snapshot(b)
	if t == nil || err != nil {
		return v, err
	}
	r := reflect.ValueOf(v.Unwrap())
	if !r.IsValid() {
		if !nilable(t) {
			return value.Value{}, fmt.Errorf("nil is not assignable to %s", t)
		}
		if t.Kind() == reflect.Interface {
			return value.BoxInterface(v, t), nil
		}
		return value.Wrap(reflect.Zero(t).Interface()), nil
	}
	if !r.Type().AssignableTo(t) {
		return value.Value{}, fmt.Errorf("%s is not assignable to %s", r.Type(), t)
	}
	if t.Kind() == reflect.Interface {
		return value.BoxInterface(v, t), nil
	}
	if r.Type() != t {
		return value.Wrap(r.Convert(t).Interface()), nil
	}
	return v, nil
}

func (s *Scope) commitTargets(t []target) {
	for _, one := range t {
		if one.name == "_" {
			continue
		}
		if one.cell != nil {
			one.cell.v = one.v
		} else {
			s.Bind(one.name, one.v)
		}
	}
}

func (s *Scope) assign(q *ast.Stmt) error {
	if q.Op == "=" && len(q.Left) == 1 && q.Left[0] != nil && q.Left[0].Kind == ast.Index {
		if len(q.Right) != 1 {
			return typeError("assignment has %d targets and %d values", len(q.Left), len(q.Right))
		}
		return s.assignIndex(q.Left[0], q.Right[0])
	}
	declare := q.Op == ":="
	t, err := s.targets(q, declare)
	if err != nil {
		return err
	}
	if q.Op != ":=" && q.Op != "=" {
		if len(t) != 1 || t[0].cell == nil {
			return typeError("compound assignment requires one writable target")
		}
		op := q.Op[:1]
		var rhs datum
		if q.Op == "++" || q.Op == "--" {
			if len(q.Right) != 0 {
				return typeError("increment and decrement take no right operand")
			}
			rhs = datum{c: constant.MakeInt64(1)}
			switch t[0].v.Kind() {
			case value.KindInt, value.KindUint, value.KindFloat:
			default:
				return fmt.Errorf("increment and decrement require a number")
			}
		} else {
			if len(q.Right) != 1 {
				return typeError("compound assignment requires one right operand")
			}
			rhs, err = s.eval(q.Right[0], false)
			if err != nil {
				return err
			}
		}
		out, err := binary(datum{v: t[0].v}, rhs, op, s.state.Budget)
		if err != nil {
			return err
		}
		t[0].v, err = assigned(out, t[0].v.Type(), s.state.Budget)
		if err != nil {
			return err
		}
	} else {
		if len(t) != len(q.Right) {
			return typeError("assignment has %d targets and %d values", len(t), len(q.Right))
		}
		for i, x := range q.Right {
			d, err := s.eval(x, false)
			if err != nil {
				return err
			}
			t[i].v, err = assigned(d, t[i].v.Type(), s.state.Budget)
			if err != nil {
				return located(exprSpan(x), err)
			}
		}
	}
	s.commitTargets(t)
	return nil
}

// assignIndex mutates a render-scoped PHP collection handle reached via an
// index chain (for example c['x'] = 7, a[0]['x'] = 7, or outer['sub']['k'] = 9).
// Caller Go slices, maps, and structs are never mutated.
func (s *Scope) assignIndex(lhs, rhsExpr *ast.Expr) error {
	b := s.state.Budget
	var keyExprs []*ast.Expr
	root := lhs
	for root != nil && root.Kind == ast.Index {
		if err := b.CheckDataDepth(len(keyExprs)); err != nil {
			return located(root.Span, err)
		}
		if err := s.state.step(); err != nil {
			return located(root.Span, err)
		}
		keyExprs = append(keyExprs, root.Y)
		root = root.X
	}
	if root == nil || root.Kind != ast.Ident {
		return located(lhs.Span, typeError("only a render-local identifier or collection handle is writable"))
	}
	// Reverse keys to outer-to-inner order.
	for i, j := 0, len(keyExprs)-1; i < j; i, j = i+1, j-1 {
		keyExprs[i], keyExprs[j] = keyExprs[j], keyExprs[i]
	}
	rootVal, _, exists := s.lookup(root.Value)
	if !exists {
		return located(lhs.Span, typeError("only a render-local identifier or collection handle is writable"))
	}
	keys := make([]value.Value, len(keyExprs))
	for i, kx := range keyExprs {
		kv, err := s.evalValue(kx)
		if err != nil {
			return err
		}
		keys[i] = kv
	}
	rhs, err := s.eval(rhsExpr, false)
	if err != nil {
		return err
	}
	val, err := assigned(rhs, nil, b)
	if err != nil {
		return located(exprSpan(rhsExpr), err)
	}
	cur := rootVal
	for i, kv := range keys {
		if h, ok := cur.Unwrap().(*collections.Handle); ok && h != nil {
			rem := make([]any, len(keys)-i)
			for j := i; j < len(keys); j++ {
				rem[j-i] = keys[j].Unwrap()
			}
			return located(lhs.Span, h.SetPath(rem, val.Unwrap(), false, b))
		}
		if i == len(keys)-1 {
			break
		}
		next, found, err := value.GetIndex(cur, kv, b)
		if err != nil {
			return located(lhs.Span, err)
		}
		if !found {
			return located(lhs.Span, typeError("cannot assign through missing element"))
		}
		cur = next
	}
	return located(lhs.Span, typeError("only a render-local identifier or collection handle is writable"))
}

func (s *Scope) branch(q *ast.Stmt, c flowContext) (flow, error) {
	local := s.Child()
	if q.Init != nil {
		f, err := local.stmt(q.Init, c)
		if err != nil || f.kind != normal {
			return f, err
		}
	}
	if q.Op == "if" {
		t, err := local.test(q.Test)
		if err != nil {
			return flow{}, err
		}
		if t {
			return local.Child().block(q.Body, c)
		}
		return local.Child().block(q.Else, c)
	}
	subject := datum{c: constant.MakeBool(true)}
	if q.Test != nil {
		var err error
		subject, err = local.eval(q.Test, false)
		if err != nil {
			return flow{}, err
		}
	}
	c.breakable = true
	run := func(arm *ast.Case) (flow, error) {
		f, err := local.Child().block(arm.Body, c)
		if f.kind == stopLoop {
			f = flow{}
		}
		return f, err
	}
	var fallback *ast.Case
	for i := range q.Cases {
		arm := &q.Cases[i]
		if err := s.state.step(); err != nil {
			return flow{}, located(arm.Span, err)
		}
		if len(arm.Tests) == 0 {
			fallback = arm
			continue
		}
		for _, x := range arm.Tests {
			d, err := local.eval(x, false)
			if err != nil {
				return flow{}, err
			}
			eq, err := binary(subject, d, "==", s.state.Budget)
			if err != nil {
				return flow{}, located(x.Span, err)
			}
			match, err := condition(eq)
			if err != nil {
				return flow{}, located(x.Span, err)
			}
			if match {
				return run(arm)
			}
		}
	}
	if fallback != nil {
		return run(fallback)
	}
	return flow{}, nil
}

func (s *Scope) test(x *ast.Expr) (bool, error) {
	d, err := s.eval(x, false)
	if err != nil {
		return false, err
	}
	t, err := condition(d)
	return t, located(exprSpan(x), err)
}

func (r *state) iteration() error {
	if err := r.step(); err != nil {
		return err
	}
	return r.Budget.ChargeIteration()
}

func (s *Scope) forLoop(q *ast.Stmt, c flowContext) (flow, error) {
	local := s.Child()
	if q.Init != nil {
		f, err := local.stmt(q.Init, c)
		if err != nil || f.kind != normal {
			return f, err
		}
	}
	c.loop, c.breakable = true, true
	for {
		if q.Test != nil {
			t, err := local.test(q.Test)
			if !t || err != nil {
				return flow{}, err
			}
		}
		if err := s.state.iteration(); err != nil {
			return flow{}, err
		}
		f, err := local.Child().block(q.Body, c)
		if err != nil || f.kind == returnValue {
			return f, err
		}
		if f.kind == stopLoop {
			return flow{}, nil
		}
		// Header-declared bindings are fresh before the post step. Existing
		// outer variables are shared, so the loop never copies caller data.
		if n := local.localCount(); n != 0 {
			if err := s.slots(n, 64); err != nil {
				return flow{}, err
			}
			next := s.Child()
			local.copyLocals(next)
			local = next
		}
		if q.Post != nil {
			f, err := local.stmt(q.Post, c)
			if err != nil || f.kind != normal {
				return f, err
			}
		}
	}
}

func (s *Scope) rangeLoop(q *ast.Stmt, c flowContext) (flow, error) {
	input := q.Right
	if q.Init != nil {
		input = q.Init.Right
	}
	if len(input) != 1 {
		return flow{}, typeError("range requires one iterable")
	}
	v, err := s.evalValue(input[0])
	if err != nil {
		return flow{}, err
	}
	c.loop, c.breakable = true, true
	declare := q.Init != nil && q.Init.Op == ":= range"
	var t []target
	if q.Init != nil {
		if len(q.Init.Left) > 2 {
			return flow{}, typeError("range takes at most two bindings")
		}
		frame := s
		if declare {
			frame = s.Child()
		}
		t, err = frame.targets(q.Init, declare)
		if err != nil {
			return flow{}, located(q.Init.Span, err)
		}
	}
	run := func(key, item value.Value) (flow, error) {
		if err := s.state.iteration(); err != nil {
			return flow{}, err
		}
		local := s.Child()
		for i := range t {
			val := key
			if i == 1 {
				val = item
			}
			if declare {
				if t[i].name != "_" {
					val, err = val.Snapshot(s.state.Budget)
					if err != nil {
						return flow{}, located(q.Init.Left[i].Span, err)
					}
				}
				t[i].v = val
				continue
			}
			t[i].v, err = assigned(datum{v: val}, t[i].cellType(), s.state.Budget)
			if err != nil {
				return flow{}, located(q.Init.Left[i].Span, err)
			}
		}
		local.commitTargets(t)
		return local.block(q.Body, c)
	}
	finish := func(f flow, err error) (flow, error) {
		if f.kind == stopLoop {
			f = flow{}
		}
		return f, err
	}
	if v.Kind() == value.KindString {
		for i, r := range reflect.ValueOf(v.Unwrap()).String() {
			if err := s.state.Budget.ChargeWork(utf8.RuneLen(r)); err != nil {
				return flow{}, err
			}
			if f, err := run(value.Wrap(i), value.Wrap(r)); err != nil || f.kind == stopLoop || f.kind == returnValue {
				return finish(f, err)
			}
		}
		return flow{}, nil
	}
	if v.Kind() == value.KindInt || v.Kind() == value.KindUint {
		if len(t) > 1 {
			return flow{}, typeError("integer range takes at most one binding")
		}
		input := reflect.ValueOf(v.Unwrap())
		var n uint64
		if v.Kind() == value.KindInt {
			n = uint64(max(input.Int(), 0))
		} else {
			n = input.Uint()
		}
		for i := uint64(0); i < n; i++ {
			var ordinal any = i
			if v.Kind() == value.KindInt {
				ordinal = int64(i)
			}
			key := reflect.ValueOf(ordinal).Convert(input.Type()).Interface()
			if f, err := run(value.Wrap(key), value.Value{}); err != nil || f.kind == stopLoop || f.kind == returnValue {
				return finish(f, err)
			}
		}
		return flow{}, nil
	}
	entries, err := value.Iter(v, s.state.Budget)
	if err != nil {
		return flow{}, err
	}
	for _, e := range entries {
		if f, err := run(e.Key, e.Value); err != nil || f.kind == stopLoop || f.kind == returnValue {
			return finish(f, err)
		}
	}
	return flow{}, nil
}

func (t target) cellType() reflect.Type {
	if t.cell != nil {
		return t.cell.v.Type()
	}
	return nil
}

// BindRange binds key and value in an iteration frame using Go range rules.
func (s *Scope) BindRange(init *ast.Stmt, e value.Entry) error {
	if len(init.Left) > 2 {
		return located(init.Span, typeError("range takes at most two bindings"))
	}
	declare := init.Op == ":= range"
	t, err := s.targets(init, declare)
	if err != nil {
		return located(init.Span, err)
	}
	for i, v := range []value.Value{e.Key, e.Value} {
		if i >= len(t) {
			break
		}
		if declare {
			t[i].v, err = v.Snapshot(s.state.Budget)
		} else {
			t[i].v, err = assigned(datum{v: v}, t[i].cellType(), s.state.Budget)
		}
		if err != nil {
			return located(init.Span, err)
		}
	}
	s.commitTargets(t)
	return nil
}
