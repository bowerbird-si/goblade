package eval

import (
	"errors"
	"fmt"
	"go/constant"
	"reflect"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/runtimeerr"
	"github.com/bowerbird-si/goblade/internal/span"
	"github.com/bowerbird-si/goblade/internal/value"
)

func (s *Scope) eval(x *ast.Expr, probe bool) (datum, error) {
	if x == nil {
		return datum{}, typeError("missing expression")
	}
	return s.dispatch(x, probe, false)
}

// Call position prefers collection and attribute methods over properties with
// the same name. The receiver is evaluated by this same dispatch, never twice.
func (s *Scope) dispatch(x *ast.Expr, probe, callee bool) (d datum, err error) {
	previous, err := s.state.enterSyntax(x.Span)
	if err != nil {
		return datum{}, err
	}
	finished := false
	defer s.state.leaveSyntax(previous, &finished)
	d, err = s.expression(x, probe, callee)
	finished = true
	return d, located(x.Span, err)
}

func (s *Scope) expression(x *ast.Expr, probe, callee bool) (datum, error) {
	b := s.state.Budget
	switch x.Kind {
	case ast.Literal:
		return s.literal(x.Value)
	case ast.Ident:
		return s.ident(x.Value, probe)
	case ast.Group:
		if x.X == nil {
			return datum{}, typeError("missing grouped expression")
		}
		return s.dispatch(x.X, probe, callee)
	case ast.Unary:
		d, err := s.eval(x.X, false)
		if err != nil {
			return datum{}, err
		}
		return s.unary(x.Op, d)
	case ast.Binary:
		return s.binaryExpr(x, probe)
	case ast.Ternary:
		d, err := s.eval(x.X, false)
		if err != nil {
			return datum{}, err
		}
		t, err := condition(d)
		if err != nil {
			return datum{}, err
		}
		if t {
			if x.Y == nil { // elided middle operand
				return d, nil
			}
			return s.eval(x.Y, probe)
		}
		return s.eval(x.Z, probe)
	case ast.Select:
		return s.selectExpr(x, probe, callee)
	case ast.Index, ast.Slice:
		safe := probe || x.Op == "?."
		d, err := s.eval(x.X, safe)
		if err != nil || d.missing {
			return d, err
		}
		v, err := d.materialize(nil)
		if err != nil {
			return datum{}, err
		}
		if safe && v.IsNil() {
			return datum{missing: true}, nil
		}
		if x.Kind == ast.Index {
			k, err := s.eval(x.Y, false)
			if err != nil {
				return datum{}, err
			}
			var idx value.Value
			if k.c != nil {
				idx, err = k.materialize(nil)
			}
			if err != nil && v.Kind() != value.KindMap && v.Kind() != value.KindReflect {
				return datum{}, located(x.Y.Span, err)
			}
			if k.c == nil {
				idx = k.v
			}
			var fitKey func(reflect.Type) (value.Value, error)
			if k.c != nil {
				fitKey = k.materialize
			}
			item, ok, err := value.GetIndexWith(v, idx, b, fitKey)
			if err != nil {
				if x.Op == "?." && errors.Is(err, value.ErrIndexBounds) && isNonNegativeIndex(idx) {
					return datum{missing: true}, nil
				}
				return datum{}, err
			}
			if !ok {
				return s.absent(safe, "index")
			}
			return datum{v: item}, nil
		}
		lo, err := s.bound(x.Y)
		if err != nil {
			return datum{}, err
		}
		hi, err := s.bound(x.Z)
		if err != nil {
			return datum{}, err
		}
		out, err := value.Slice(v, lo, hi, b)
		return datum{v: out}, err
	case ast.Call:
		return s.callExpr(x, probe)
	case ast.List:
		return s.list(x)
	case ast.Map:
		return s.object(x)
	case ast.Closure:
		return s.capture(x)
	default:
		return datum{}, typeError("unsupported expression %q", x.Kind)
	}
}

func (s *Scope) absent(probe bool, msg string) (datum, error) {
	if s.state.StrictMissingKeys && !probe {
		return datum{}, &classified{runtimeerr.ErrMissingKey, msg}
	}
	return datum{missing: true}, nil
}

func (s *Scope) ident(name string, probe bool) (datum, error) {
	if err := s.state.Budget.ChargeWork(len(name)); err != nil {
		return datum{}, err
	}
	if name == "_" {
		return datum{}, typeError("blank identifier cannot be read")
	}
	if v, place, ok := s.lookup(name); ok {
		return datum{v: v, place: place}, nil
	}
	if n, ok := s.state.namespace(name); ok {
		return data(namespaceRef{name, n}), nil
	}
	switch name {
	case "collect", "len", "count", "empty", "isset", "e", "json", "js", "range", "int", "float", "string", "bool", "__", "trans", "trans_choice":
		return data(builtin(name)), nil
	case "arr", "collection":
		return data(collectionNamespace(name)), nil
	}
	if !probe {
		if err := s.state.disabledNamespaceErr(name); err != nil {
			return datum{}, err
		}
	}
	return s.absent(probe, fmt.Sprintf("identifier %q", name))
}

func (s *Scope) selectExpr(x *ast.Expr, probe, callee bool) (datum, error) {
	safe := probe || x.Op == "?."
	receiver, err := s.eval(x.X, safe)
	if err != nil || receiver.missing {
		return receiver, err
	}
	v, err := receiver.materialize(nil)
	if err != nil {
		return datum{}, err
	}
	b := s.state.Budget
	if safe && v.IsNil() {
		return datum{missing: true}, nil
	}
	// Do not box a reflected host aggregate just to test for internal
	// namespace and collection receivers.
	switch v.DynamicType() {
	case reflect.TypeFor[namespaceRef]():
		r := v.Unwrap().(namespaceRef)
		if err := b.ChargeWork(len(x.Value)); err != nil {
			return datum{}, err
		}
		if fn := r.helpers[x.Value]; fn != nil {
			return data(fn), nil
		}
		return s.absent(safe, fmt.Sprintf("helper %q", x.Value))
	case reflect.TypeFor[collectionNamespace]():
		return data(staticCollectionMethod{v.Unwrap().(collectionNamespace), x.Value}), nil
	case reflect.TypeFor[builtin]():
		if !safe && v.Unwrap().(builtin) == "js" {
			if err := s.state.disabledNamespaceErr("js"); err != nil {
				return datum{}, err
			}
		}
	case reflect.TypeFor[*collections.Collection]():
		if callee && !v.IsNil() {
			return data(collectionMethod{v.Unwrap().(*collections.Collection), x.Value, receiver.place}), nil
		}
	case reflect.TypeFor[*collections.Handle]():
		if callee && !v.IsNil() {
			return data(handleMethod{v.Unwrap().(*collections.Handle), x.Value}), nil
		}
	}
	if v.Kind() == value.KindAttrs && callee {
		if fn, ok, err := s.attributeMethod(v, x.Value); ok || err != nil {
			return fn, err
		}
	}
	out, ok, err := value.GetAttr(v, x.Value, b, safe)
	if err != nil {
		return datum{}, err
	}
	if !ok && callee && v.Kind() == value.KindMap {
		out, ok, err = value.GetMethod(v, x.Value, b)
		if err != nil {
			return datum{}, err
		}
	}
	if !ok && v.Kind() == value.KindAttrs && !callee {
		if fn, found, err := s.attributeMethod(v, x.Value); found || err != nil {
			return fn, err
		}
	}
	if !ok {
		return s.absent(safe, fmt.Sprintf("member %q", x.Value))
	}
	return datum{v: out}, nil
}

func (s *Scope) binaryExpr(x *ast.Expr, probe bool) (datum, error) {
	a, err := s.eval(x.X, x.Op == "??")
	if err != nil {
		return datum{}, err
	}
	switch x.Op {
	case "??":
		if a.c != nil || !a.missing && !a.v.IsNil() {
			return a, nil
		}
		return s.eval(x.Y, probe)
	case "&&", "||":
		left, err := condition(a)
		if err != nil {
			return datum{}, located(x.X.Span, err)
		}
		if left == (x.Op == "||") {
			return datum{v: boolResult(a, left)}, nil
		}
		right, err := s.eval(x.Y, false)
		if err != nil {
			return datum{}, err
		}
		t, err := condition(right)
		if err != nil {
			return datum{}, located(x.Y.Span, err)
		}
		if a.c != nil && right.c != nil {
			return datum{c: constant.MakeBool(t)}, nil
		}
		if a.c != nil {
			return datum{v: boolResult(right, t)}, nil
		}
		if right.c == nil && reflect.TypeOf(a.v.Unwrap()) != reflect.TypeOf(right.v.Unwrap()) {
			return datum{}, fmt.Errorf("logical operands have different bool types")
		}
		return datum{v: boolResult(a, t)}, nil
	}
	d, err := s.eval(x.Y, false)
	if err != nil {
		return datum{}, err
	}
	if x.Op == ".." {
		return s.makeRange([]datum{a, d})
	}
	return binary(a, d, x.Op, s.state.Budget)
}

func boolResult(d datum, v bool) value.Value {
	t := reflect.TypeOf(d.v.Unwrap())
	if t == nil || t == boolType {
		return value.Wrap(v)
	}
	r := reflect.New(t).Elem()
	r.SetBool(v)
	return value.Wrap(r.Interface())
}

func (s *Scope) bound(x *ast.Expr) (*value.Value, error) {
	if x == nil {
		return nil, nil
	}
	v, err := s.evalValue(x)
	return &v, err
}

func (s *Scope) evalValue(x *ast.Expr) (value.Value, error) {
	d, err := s.eval(x, false)
	if err != nil {
		return value.Value{}, err
	}
	v, err := d.materialize(nil)
	return v, located(x.Span, err)
}

func (s *Scope) slots(n, footprint int) error {
	if err := budget.CheckSlots(n, footprint); err != nil {
		return err
	}
	return s.state.Budget.ChargeWork(n)
}

func (s *Scope) list(x *ast.Expr) (datum, error) {
	n := len(x.Args)
	if err := s.slots(n, 16); err != nil {
		return datum{}, err
	}
	if err := s.state.Budget.ChargeExpansion(n); err != nil {
		return datum{}, err
	}
	a := make([]any, n)
	for i, arg := range x.Args {
		v, err := s.evalValue(arg)
		if err != nil {
			return datum{}, err
		}
		a[i] = v.Unwrap()
	}
	return data(a), nil
}

type object struct {
	entries []value.Entry
	inline  [4]value.Entry
	index   map[any]int
}

func (o *object) Len() int       { return len(o.entries) }
func (o *object) GobladeObject() {}
func (o *object) At(i int) (value.Value, value.Value) {
	e := o.entries[i]
	return e.Key, e.Value
}
func (o *object) Lookup(k value.Value, b *budget.Budget) (value.Value, bool, error) {
	if err := objectKey(k, b); err != nil {
		return value.Value{}, false, err
	}
	raw := k.Unwrap()
	if o.index != nil {
		if i, ok := o.index[raw]; ok {
			return o.entries[i].Value, true, nil
		}
		return value.Value{}, false, nil
	}
	for i := range o.entries {
		if o.entries[i].Key.Unwrap() == raw {
			return o.entries[i].Value, true, nil
		}
	}
	return value.Value{}, false, nil
}

func objectKey(k value.Value, b *budget.Budget) error {
	if err := b.ChargeWork(1); err != nil {
		return err
	}
	switch k.Kind() {
	case value.KindInt, value.KindUint:
		return nil
	case value.KindString:
		if s, ok := k.Unwrap().(string); ok {
			return b.ChargeWork(len(s))
		}
		return b.ChargeWork(reflect.ValueOf(k.Unwrap()).Len())
	}
	return fmt.Errorf("object key must be a string or integer")
}

func (s *Scope) object(x *ast.Expr) (datum, error) {
	n := len(x.Entries)
	b := s.state.Budget
	if err := s.slots(n, 128); err != nil {
		return datum{}, err
	}
	if err := b.ChargeExpansion(n); err != nil {
		return datum{}, err
	}
	o := &object{}
	if n <= len(o.inline) {
		o.entries = o.inline[:0]
	} else {
		o.entries = make([]value.Entry, 0, n)
		if n > 8 {
			o.index = make(map[any]int, n)
		}
	}
	for _, e := range x.Entries {
		key, err := s.objectLiteralKey(e.Key, e.Computed)
		if err != nil {
			return datum{}, located(e.Span, err)
		}
		v, err := s.evalValue(e.Value)
		if err != nil {
			return datum{}, located(e.Span, err)
		}
		if err = objectKey(key, b); err != nil {
			return datum{}, located(e.Span, err)
		}
		rawKey := key.Unwrap()
		if o.index != nil {
			if i, ok := o.index[rawKey]; ok {
				o.entries[i].Value = v
				continue
			}
			o.index[rawKey] = len(o.entries)
			o.entries = append(o.entries, value.Entry{Key: key, Value: v})
		} else {
			replaced := false
			for i := range o.entries {
				if o.entries[i].Key.Unwrap() == rawKey {
					o.entries[i].Value = v
					replaced = true
					break
				}
			}
			if replaced {
				continue
			}
			o.entries = append(o.entries, value.Entry{Key: key, Value: v})
		}
	}
	return data(o), nil
}

func (s *Scope) objectLiteralKey(x *ast.Expr, computed bool) (value.Value, error) {
	if !computed && x != nil && x.Kind == ast.Ident {
		if err := s.state.step(); err != nil {
			return value.Value{}, located(x.Span, err)
		}
		return value.Wrap(x.Value), nil
	}
	return s.evalValue(x)
}

func exprSpan(x *ast.Expr) span.Span {
	if x != nil {
		return x.Span
	}
	return span.Span{}
}

func isNonNegativeIndex(v value.Value) bool {
	switch v.Kind() {
	case value.KindUint:
		return true
	case value.KindInt:
		return reflect.ValueOf(v.Unwrap()).Int() >= 0
	default:
		return false
	}
}
