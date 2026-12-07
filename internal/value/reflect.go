package value

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"

	"github.com/bowerbird-si/goblade/internal/budget"
)

type field struct {
	fieldIndex []int
	ambiguous  bool
}
type descriptor struct {
	fields      map[string]field
	methodIndex map[string]int
}

var descriptors sync.Map
var contextType = reflect.TypeFor[context.Context]()
var errorType = reflect.TypeFor[error]()

func describe(t reflect.Type, b *budget.Budget) (*descriptor, error) {
	if d, ok := descriptors.Load(t); ok {
		return d.(*descriptor), nil
	}
	if err := b.ChargeWork(t.NumMethod()); err != nil {
		return nil, err
	}
	d := &descriptor{fields: map[string]field{}, methodIndex: map[string]int{}}
	for i := 0; i < t.NumMethod(); i++ {
		m := t.Method(i)
		if callable(m.Type, 1) && m.PkgPath == "" {
			d.methodIndex[m.Name] = i
		}
	}
	if t.Kind() == reflect.Struct {
		type item struct {
			path []int
			many bool
		}
		level := map[reflect.Type]item{t: {}}
		seen := map[reflect.Type]bool{}
		for len(level) > 0 {
			next := map[reflect.Type]item{}
			current := map[string]field{}
			for typ, p := range level {
				if seen[typ] {
					continue
				}
				seen[typ] = true
				for i := 0; i < typ.NumField(); i++ {
					if err := b.ChargeWork(1 + len(p.path)); err != nil {
						return nil, err
					}
					f := typ.Field(i)
					if err := b.ChargeWork(len(f.Tag)); err != nil {
						return nil, err
					}
					if err := b.ChargeWork(len(f.Name)); err != nil {
						return nil, err
					}
					tag, _, _ := strings.Cut(f.Tag.Get("blade"), ",")
					if !f.IsExported() || tag == "-" {
						continue
					}
					idx := append(append([]int(nil), p.path...), i)
					register := func(name string) {
						if _, exists := d.fields[name]; exists {
							return
						}
						_, duplicate := current[name]
						current[name] = field{idx, duplicate || p.many}
					}
					register(f.Name)
					if tag != "" && tag != f.Name {
						register(tag)
					}
					if f.Anonymous {
						ft := f.Type
						if ft.Kind() == reflect.Pointer {
							ft = ft.Elem()
						}
						if ft.Kind() == reflect.Struct {
							_, dup := next[ft]
							next[ft] = item{idx, p.many || dup}
						}
					}
				}
			}
			for name, f := range current {
				d.fields[name] = f
			}
			level = next
		}
	}
	actual, _ := descriptors.LoadOrStore(t, d)
	return actual.(*descriptor), nil
}

func callable(t reflect.Type, offset int) bool {
	if t.NumOut() < 1 || t.NumOut() > 2 || (t.NumOut() == 2 && t.Out(1) != errorType) {
		return false
	}
	for i := offset; i < t.NumIn(); i++ {
		p := t.In(i)
		if (p == contextType && i != offset) || p.Kind() == reflect.UnsafePointer || p.Kind() == reflect.Chan {
			return false
		}
	}
	return t.Out(0).Kind() != reflect.UnsafePointer && t.Out(0).Kind() != reflect.Chan
}

type identity struct {
	typ    reflect.Type
	ptr    uintptr
	length int
}
type traversal struct {
	b      *budget.Budget
	active map[identity]bool
}

func (s *traversal) enter(r reflect.Value) (identity, error) {
	id := identity{}
	switch r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if r.IsNil() {
			return id, nil
		}
		id = identity{typ: r.Type(), ptr: r.Pointer()}
		if r.Kind() == reflect.Slice {
			id.length = r.Len()
		}
		if s.active[id] {
			return identity{}, fmt.Errorf("cyclic data of type %s", r.Type())
		}
		if s.active == nil {
			s.active = make(map[identity]bool)
		}
		s.active[id] = true
	}
	return id, nil
}

func (s *traversal) step(depth int) error {
	if err := s.b.CheckDataDepth(depth); err != nil {
		return err
	}
	return s.b.ChargeWork(1)
}

func resolve(v Value, s *traversal) (reflect.Value, int, error) {
	r := v.reflectValue()
	depth := 0
	for r.Kind() == reflect.Pointer || r.Kind() == reflect.Interface {
		if err := s.step(depth + 1); err != nil {
			return reflect.Value{}, 0, err
		}
		depth++
		if _, err := s.enter(r); err != nil {
			return reflect.Value{}, 0, err
		}
		if r.IsNil() {
			return reflect.Value{}, depth, nil
		}
		r = r.Elem()
	}
	return r, depth, nil
}

func getField(r reflect.Value, idx []int, s *traversal, depth int) (reflect.Value, int, error) {
	for i, n := range idx {
		if i != 0 && r.Kind() == reflect.Pointer {
			if r.IsNil() {
				return reflect.Value{}, depth, nil
			}
			if err := s.step(depth + 1); err != nil {
				return reflect.Value{}, depth, err
			}
			depth++
			if _, err := s.enter(r); err != nil {
				return reflect.Value{}, depth, err
			}
			r = r.Elem()
		}
		if err := s.step(depth + 1); err != nil {
			return reflect.Value{}, depth, err
		}
		depth++
		r = r.Field(n)
	}
	return r, depth, nil
}

func bound(r reflect.Value, name string, b *budget.Budget) (Value, bool, error) {
	if !r.IsValid() || !r.CanInterface() {
		return Value{}, false, nil
	}
	if r.Kind() == reflect.Interface {
		if r.IsNil() {
			return Value{}, false, nil
		}
		r = r.Elem()
	}
	if isAttributeBag(r.Type()) || r.Kind() == reflect.Pointer && r.IsNil() {
		return Value{}, false, nil
	}
	try := func(r reflect.Value) (Value, bool, error) {
		d, err := describe(r.Type(), b)
		if err != nil {
			return Value{}, false, err
		}
		if idx, ok := d.methodIndex[name]; ok {
			return Wrap(r.Method(idx).Interface()), true, nil
		}
		return Value{}, false, nil
	}
	x, ok, err := try(r)
	if ok || err != nil {
		return x, ok, err
	}
	if r.CanAddr() && r.Kind() != reflect.Pointer {
		ptrType := reflect.PointerTo(r.Type())
		d, err := describe(ptrType, b)
		if err != nil {
			return Value{}, false, err
		}
		if idx, ok := d.methodIndex[name]; ok {
			sz := r.Type().Size()
			size := math.MaxInt
			if sz < uintptr(math.MaxInt) {
				size = int(sz)
			}
			if err := b.CheckOutput(size); err != nil {
				return Value{}, false, err
			}
			if err := b.ChargeWork(size); err != nil {
				return Value{}, false, err
			}
			// Invoke pointer-receiver methods on a render-local copy so shared
			// read-only host slices and structs are never mutated across renders.
			tmp := reflect.New(r.Type())
			tmp.Elem().Set(r)
			return Wrap(tmp.Method(idx).Interface()), true, nil
		}
	}
	return Value{}, false, nil
}

// GetAttr looks up an exact field, blade alias, string key or allowed method.
// The caller selects strict versus nil-safe missing-field behavior.
func GetAttr(v Value, name string, b *budget.Budget, safe ...bool) (Value, bool, error) {
	if err := b.ChargeWork(1); err != nil {
		return Value{}, false, err
	}
	if err := b.ChargeWork(len(name)); err != nil {
		return Value{}, false, err
	}
	if v.kind == KindCollection || v.kind == KindAttrs {
		return GetIndex(v, Wrap(name), b)
	}
	if v.kind == KindMap {
		switch m := v.raw.(type) {
		case map[string]any:
			x, found := m[name]
			if !found {
				return Value{}, false, nil
			}
			w := Wrap(x)
			w.boxedAny = true
			return w, true, nil
		case map[string]string:
			x, found := m[name]
			if !found {
				return Value{}, false, nil
			}
			return Wrap(x), true, nil
		}
	}
	s := traversal{b: b}
	r, d, err := resolve(v, &s)
	if err != nil {
		return Value{}, false, err
	}
	safety := len(safe) > 0 && safe[0]
	if !r.IsValid() {
		if safety {
			return Value{}, false, nil
		}
		return Value{}, false, fmt.Errorf("cannot select field through nil")
	}
	if r.Kind() == reflect.Map {
		if r.Type().Key().Kind() != reflect.String {
			return Value{}, false, nil
		}
		k := reflect.ValueOf(name).Convert(r.Type().Key())
		x := r.MapIndex(k)
		return fromReflect(x), x.IsValid(), nil
	}
	if r.Kind() == reflect.Struct {
		dd, err := describe(r.Type(), b)
		if err != nil {
			return Value{}, false, err
		}
		if f, ok := dd.fields[name]; ok {
			if f.ambiguous {
				return Value{}, false, fmt.Errorf("ambiguous field")
			}
			x, _, err := getField(r, f.fieldIndex, &s, d)
			if err != nil {
				return Value{}, false, err
			}
			if !x.IsValid() && !safety {
				return Value{}, false, fmt.Errorf("nil embedded pointer")
			}
			if x.Kind() == reflect.UnsafePointer || x.Kind() == reflect.Chan {
				return Value{}, false, fmt.Errorf("unsafe field type %s", x.Type())
			}
			return fromReflect(x), x.IsValid(), nil
		}
	}
	return bound(v.reflectValue(), name, b)
}

// GetMethod looks up a bound method without considering data properties.
func GetMethod(v Value, name string, b *budget.Budget) (Value, bool, error) {
	if err := b.ChargeWork(1); err != nil {
		return Value{}, false, err
	}
	if err := b.ChargeWork(len(name)); err != nil {
		return Value{}, false, err
	}
	// Attribute bags have an explicit evaluator adapter, not reflective methods.
	if v.kind == KindAttrs {
		return Value{}, false, nil
	}
	return bound(v.reflectValue(), name, b)
}

// Call invokes a validated function or bound method with assignable arguments.
// Optional leading context is injected by the evaluator. Host panics are errors.
func Call(ctx context.Context, v Value, args []Value, b *budget.Budget) (result Value, err error) {
	return CallWith(ctx, v, len(args), b, func(i int, _ reflect.Type) (Value, error) {
		return args[i], nil
	})
}

// CallWith resolves each argument for the destination type just before calling.
func CallWith(ctx context.Context, v Value, argc int, b *budget.Budget, arg func(int, reflect.Type) (Value, error)) (result Value, err error) {
	if err = b.CheckContext(ctx); err != nil {
		return
	}
	if err = b.ChargeWork(1); err != nil {
		return
	}
	if v.kind != KindFunc || v.IsNil() {
		return Value{}, fmt.Errorf("not a callable value")
	}
	r := reflect.ValueOf(v.raw)
	t := r.Type()
	if !callable(t, 0) {
		return Value{}, fmt.Errorf("unsupported function signature")
	}
	offset := 0
	if t.NumIn() > 0 && t.In(0) == contextType {
		offset = 1
	}
	n := t.NumIn() - offset
	if (!t.IsVariadic() && argc != n) || (t.IsVariadic() && argc < n-1) {
		return Value{}, fmt.Errorf("wrong number of call arguments")
	}
	if err = b.ChargeWork(argc); err != nil {
		return
	}
	in := make([]reflect.Value, 0, argc+offset)
	if offset == 1 {
		if ctx == nil {
			ctx = context.Background()
		}
		in = append(in, reflect.ValueOf(ctx))
	}
	for i := 0; i < argc; i++ {
		var p reflect.Type
		j := i + offset
		if t.IsVariadic() && j >= t.NumIn()-1 {
			p = t.In(t.NumIn() - 1).Elem()
		} else {
			p = t.In(j)
		}
		x, err := arg(i, p)
		if err != nil {
			return Value{}, err
		}
		y := x.dynamicReflect()
		if !y.IsValid() {
			switch p.Kind() {
			case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface, reflect.Func:
				y = reflect.Zero(p)
			default:
				return Value{}, fmt.Errorf("nil is not assignable to %s", p)
			}
		}
		if !y.Type().AssignableTo(p) {
			return Value{}, fmt.Errorf("%s is not assignable to %s", y.Type(), p)
		}
		in = append(in, y)
	}
	if err := b.PushDepth(); err != nil {
		return Value{}, err
	}
	defer b.PopDepth()
	defer func() {
		if recover() != nil {
			result = Value{}
			err = fmt.Errorf("host callback panicked")
		}
	}()
	out := r.Call(in)
	if len(out) == 2 && !out[1].IsNil() {
		return Value{}, out[1].Interface().(error)
	}
	return fromReflect(out[0]), nil
}

// ChargeDirectField preserves descriptor and traversal accounting for a
// generated access to a known direct, unambiguous struct field.
func ChargeDirectField(t reflect.Type, pointer bool, b *budget.Budget) error {
	s := traversal{b: b}
	depth := 1
	if pointer {
		if err := s.step(depth); err != nil {
			return err
		}
		depth++
	}
	if _, err := describe(t, b); err != nil {
		return err
	}
	return s.step(depth)
}

// ChargeDirectMethod preserves descriptor accounting for a generated direct
// Go method call on a known receiver type.
func ChargeDirectMethod(t reflect.Type, pointer bool, b *budget.Budget) error {
	if pointer {
		t = reflect.PointerTo(t)
	}
	_, err := describe(t, b)
	return err
}

// IsNilReceiver reports whether a non-nil interface value wraps a nil pointer.
func IsNilReceiver(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	return r.Kind() == reflect.Pointer && r.IsNil()
}
