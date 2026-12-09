package eval

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/value"
)

type namespaceRef struct {
	name    string
	helpers Namespace
}
type builtin string
type collectionNamespace string
type staticCollectionMethod struct {
	ns   collectionNamespace
	name string
}
type collectionMethod struct {
	receiver *collections.Collection
	name     string
	place    *binding
}

type handleMethod struct {
	receiver *collections.Handle
	name     string
}
type attributeMethod struct {
	v    value.Value
	name string
}

type closure struct {
	scope *Scope
	expr  *ast.Expr
}

func (s *Scope) capture(x *ast.Expr) (datum, error) {
	if err := s.slots(len(x.Params), 32); err != nil {
		return datum{}, err
	}
	seen := make(map[string]bool, len(x.Params))
	for _, name := range x.Params {
		if err := s.state.Budget.ChargeWork(len(name)); err != nil {
			return datum{}, err
		}
		if name == "_" {
			continue
		}
		if seen[name] {
			return datum{}, typeError("duplicate closure parameter %q", name)
		}
		seen[name] = true
	}
	return data(&closure{s, x}), nil
}

func (s *Scope) callExpr(x *ast.Expr, probe bool) (datum, error) {
	if x.X == nil {
		return datum{}, typeError("missing callee")
	}
	callee, err := s.dispatch(x.X, probe, true)
	if err != nil {
		return datum{}, err
	}
	if callee.missing {
		// Optional navigation skips both invocation and arguments. A plain
		// unresolved callable remains an error in the absence of a probe.
		if probe || optionalCallee(x.X) {
			return callee, nil
		}
		return datum{}, fmt.Errorf("cannot call a missing value")
	}
	if fn, ok := callee.v.Unwrap().(builtin); ok && (fn == "isset" || fn == "empty") {
		return s.probeCall(fn, x.Args)
	}
	if err := s.slots(len(x.Args), 128); err != nil {
		return datum{}, err
	}
	args := make([]datum, len(x.Args))
	for i, expr := range x.Args {
		args[i], err = s.eval(expr, false)
		if err != nil {
			return datum{}, err
		}
	}
	return s.invoke(callee, args, x.Args)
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

func (s *Scope) invoke(callee datum, args []datum, nodes []*ast.Expr) (datum, error) {
	r := s.state
	b := r.Budget
	bind := func(i int, t reflect.Type) (value.Value, error) {
		v, err := args[i].materialize(t)
		return v, located(exprSpan(nodes[i]), err)
	}
	_, helper := callee.v.Unwrap().(HelperFunc)
	if !helper && callee.v.Kind() == value.KindFunc {
		v, err := value.CallWith(r.Context, callee.v, len(args), b, bind)
		return datum{v: v}, err
	}
	if err := r.step(); err != nil {
		return datum{}, err
	}
	if err := b.PushDepth(); err != nil {
		return datum{}, err
	}
	defer b.PopDepth()
	switch f := callee.v.Unwrap().(type) {
	case builtin:
		return s.builtIn(f, args)
	case namespaceRef:
		if f.name == "js" {
			return s.builtIn("js", args)
		}
		return datum{}, fmt.Errorf("namespace is not callable")
	case HelperFunc:
		if f == nil {
			return datum{}, fmt.Errorf("nil helper is not callable")
		}
		if err := s.slots(len(args), 64); err != nil {
			return datum{}, err
		}
		v := make([]value.Value, len(args))
		for i := range args {
			var err error
			v[i], err = bind(i, nil)
			if err != nil {
				return datum{}, err
			}
		}
		out, err := f(r.Context, b, v)
		return datum{v: out}, err
	case *closure:
		if f.scope.state != r {
			return datum{}, fmt.Errorf("closure belongs to another render")
		}
		return f.invoke(args)
	case collectionMethod:
		a, err := s.collectionArgs(args, nodes)
		if err != nil {
			return datum{}, err
		}
		out, err := f.receiver.Invoke(f.name, b, a...)
		if err == nil && out.Receiver != nil && f.place != nil {
			f.place.v = value.Wrap(out.Receiver)
		}
		return data(out.Value), err
	case handleMethod:
		a, err := s.collectionArgs(args, nodes)
		if err != nil {
			return datum{}, err
		}
		out, err := f.receiver.Invoke(f.name, b, a...)
		return data(out.Value), err
	case staticCollectionMethod:
		a, err := s.collectionArgs(args, nodes)
		if err != nil {
			return datum{}, err
		}
		if f.ns == "arr" {
			if len(a) == 0 {
				return datum{}, fmt.Errorf("arr helper requires an input")
			}
			out, err := collections.Arr(f.name, a[0], b, a[1:]...)
			if err == nil && out.Receiver != nil && args[0].place != nil {
				args[0].place.v = value.Wrap(out.Receiver)
			}
			return data(out.Value), err
		}
		out, err := collections.Static(f.name, b, a...)
		return data(out), err
	case attributeMethod:
		return s.callAttribute(f, args)
	default:
		return datum{}, fmt.Errorf("not a callable value")
	}
}

func (s *Scope) collectionArgs(args []datum, nodes []*ast.Expr) ([]any, error) {
	if err := s.slots(len(args), 16); err != nil {
		return nil, err
	}
	out := make([]any, len(args))
	for i, arg := range args {
		v, err := arg.materialize(nil)
		if err != nil {
			return nil, located(exprSpan(nodes[i]), err)
		}
		out[i] = v.Unwrap()
	}
	return out, nil
}

// ParamCount returns the number of parameters declared on the closure.
func (f *closure) ParamCount() int { return len(f.expr.Params) }

// Invoke1 runs a 0- or 1-parameter collection callback without slice boxing.
func (f *closure) Invoke1(b *budget.Budget, a0 any) (any, error) {
	r := f.scope.state
	if b != r.Budget {
		return nil, fmt.Errorf("closure belongs to another render")
	}
	if err := b.CheckContext(r.Context); err != nil {
		return nil, err
	}
	n := len(f.expr.Params)
	if n > 1 {
		return nil, fmt.Errorf("not enough closure arguments")
	}
	if err := f.scope.slots(n, 128); err != nil {
		return nil, err
	}
	var buf [1]datum
	if n == 1 {
		buf[0] = data(a0)
	}
	d, err := f.invoke(buf[:n])
	if err != nil {
		return nil, err
	}
	v, err := d.materialize(nil)
	return v.Unwrap(), located(f.expr.Span, err)
}

// Invoke2 runs a 2-parameter collection callback without slice boxing.
func (f *closure) Invoke2(b *budget.Budget, a0, a1 any) (any, error) {
	r := f.scope.state
	if b != r.Budget {
		return nil, fmt.Errorf("closure belongs to another render")
	}
	if err := b.CheckContext(r.Context); err != nil {
		return nil, err
	}
	n := len(f.expr.Params)
	if n > 2 {
		return nil, fmt.Errorf("not enough closure arguments")
	}
	if err := f.scope.slots(n, 128); err != nil {
		return nil, err
	}
	var buf [2]datum
	if n >= 1 {
		buf[0] = data(a0)
	}
	if n == 2 {
		buf[1] = data(a1)
	}
	d, err := f.invoke(buf[:n])
	if err != nil {
		return nil, err
	}
	v, err := d.materialize(nil)
	return v.Unwrap(), located(f.expr.Span, err)
}

// InvokeCollection is called synchronously, with the dispatch and depth frame
// already reserved by the collection. Laravel callbacks may supply optional
// trailing arguments (for example map's key).
func (f *closure) InvokeCollection(b *budget.Budget, args ...any) (any, error) {
	r := f.scope.state
	if b != r.Budget {
		return nil, fmt.Errorf("closure belongs to another render")
	}
	if err := b.CheckContext(r.Context); err != nil {
		return nil, err
	}
	if len(args) < len(f.expr.Params) {
		return nil, fmt.Errorf("not enough closure arguments")
	}
	n := len(f.expr.Params)
	if err := f.scope.slots(n, 128); err != nil {
		return nil, err
	}
	var buf [4]datum
	var a []datum
	if n <= len(buf) {
		a = buf[:n]
	} else {
		a = make([]datum, n)
	}
	for i := range a {
		a[i] = data(args[i])
	}
	d, err := f.invoke(a)
	if err != nil {
		return nil, err
	}
	v, err := d.materialize(nil)
	return v.Unwrap(), located(f.expr.Span, err)
}

func (f *closure) invoke(args []datum) (datum, error) {
	x := f.expr
	if len(args) != len(x.Params) {
		return datum{}, fmt.Errorf("closure requires %d arguments, got %d", len(x.Params), len(args))
	}
	s := f.scope.Child()
	if err := s.slots(len(args), 64); err != nil {
		return datum{}, err
	}
	for i, name := range x.Params {
		v, err := args[i].materialize(nil)
		if err != nil {
			return datum{}, err
		}
		if name != "_" {
			v, err = v.Snapshot(s.state.Budget)
			if err != nil {
				return datum{}, err
			}
		}
		s.Bind(name, v)
	}
	var d datum
	var err error
	if x.X != nil {
		d, err = s.eval(x.X, false)
	} else {
		var flow flow
		flow, err = s.block(x.Body, flowContext{function: true})
		d = flow.result
	}
	if err != nil {
		return datum{}, err
	}
	v, err := d.materialize(nil)
	if err != nil {
		return datum{}, located(x.Span, err)
	}
	v, err = v.Snapshot(s.state.Budget)
	return datum{v: v}, located(x.Span, err)
}

func (s *Scope) attributeMethod(v value.Value, name string) (datum, bool, error) {
	switch name {
	case "Get", "First", "Has", "HasAny", "Missing", "HTML", "RenderHTML", "IsEmpty", "IsNotEmpty",
		"Merge", "Class", "Style", "InsertBound", "Only", "Except", "All", "OnlyProps", "ExceptProps",
		"WhereStartsWith", "WhereDoesntStartWith", "ThatStartWith":
		if err := s.state.Budget.ChargeWork(len(name)); err != nil {
			return datum{}, false, err
		}
		return data(attributeMethod{v, name}), true, nil
	default:
		return datum{}, false, nil
	}
}

func (s *Scope) callAttribute(f attributeMethod, args []datum) (datum, error) {
	b := s.state.Budget
	if f.v.IsNil() {
		return datum{}, typeError("cannot call AttributeBag.%s through nil", f.name)
	}
	switch f.name {
	case "Has", "HasAny", "Missing":
		anyKey := f.name == "HasAny"
		for _, arg := range args {
			k, err := arg.materialize(stringType)
			if err != nil {
				return datum{}, err
			}
			if k.Kind() != value.KindString {
				return datum{}, typeError("attribute name must be a string")
			}
			hit, err := attributeHasPath(f.v, reflect.ValueOf(k.Unwrap()).String(), b)
			if err != nil {
				return datum{}, err
			}
			if hit == anyKey {
				return data(f.name != "Has"), nil
			}
		}
		return data(f.name == "Has"), nil
	}
	if f.name == "Get" {
		if len(args) != 1 {
			return datum{}, fmt.Errorf("AttributeBag.Get requires one name")
		}
		k, err := args[0].materialize(stringType)
		if err != nil {
			return datum{}, err
		}
		v, _, err := value.GetIndex(f.v, k, b)
		return datum{v: v}, err
	}
	switch f.name {
	case "Merge", "Class", "Style", "InsertBound", "Only", "Except", "All", "OnlyProps", "ExceptProps",
		"WhereStartsWith", "WhereDoesntStartWith", "ThatStartWith":
		vals := make([]value.Value, len(args))
		for i, arg := range args {
			x, err := arg.materialize(nil)
			if err != nil {
				return datum{}, err
			}
			vals[i] = x
		}
		bag := f.v.Unwrap().(interface {
			GobladeAttributeOperation(string, []value.Value, *budget.Budget) (any, error)
		})
		result, err := bag.GobladeAttributeOperation(f.name, vals, b)
		return data(result), err
	}
	if len(args) != 0 {
		return datum{}, fmt.Errorf("AttributeBag.%s takes no arguments", f.name)
	}
	if f.name == "First" {
		bag := f.v.Unwrap().(interface{ GobladeAttributeAt(int) (string, any) })
		_, v := bag.GobladeAttributeAt(0)
		return data(v), nil
	}
	switch f.name {
	case "IsEmpty", "IsNotEmpty":
		t, err := value.Display(f.v, b)
		return data((t.String == "") == (f.name == "IsEmpty")), err
	default:
		bag := f.v.Unwrap().(interface {
			GobladeAttributeRenderHTML(*budget.Budget) (any, error)
		})
		// The package-owned bridge is the markup trust boundary and runs the
		// same metered attribute serializer as direct echo.
		v, err := bag.GobladeAttributeRenderHTML(b)
		return data(v), err
	}
}

// attributeHasPath prefers an exact key, then walks nested attribute lists.
func attributeHasPath(bag value.Value, path string, b *budget.Budget) (bool, error) {
	if err := b.ChargeWork(len(path)); err != nil {
		return false, err
	}
	_, hit, err := value.GetIndex(bag, value.Wrap(path), b)
	if hit || err != nil {
		return hit, err
	}
	for depth := 0; ; depth++ {
		if err := b.CheckDataDepth(depth); err != nil {
			return false, err
		}
		key, rest, more := strings.Cut(path, ".")
		if depth == 0 && !more {
			return false, nil // already checked as an exact key
		}
		item, hit, err := value.GetIndex(bag, value.Wrap(key), b)
		if !hit || !more || err != nil {
			return hit, err
		}
		if item.Kind() != value.KindCollection {
			return false, nil
		}
		bag, path = item, rest
	}
}
