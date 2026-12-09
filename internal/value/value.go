// Package value implements Go-first values without exposing arbitrary reflection.
package value

import (
	"fmt"
	"math"
	"reflect"
	"strconv"

	"github.com/bowerbird-si/goblade/internal/budget"
)

// Kind describes the runtime representation.
type Kind uint8

const (
	KindNil Kind = iota
	KindBool
	KindInt
	KindUint
	KindFloat
	KindString
	KindBytes
	KindHTML
	KindAttrs
	KindSlice
	KindMap
	KindCollection
	KindFunc
	KindReflect
)

// Ordered is the read-only indexed view of a render-owned ordered collection.
type Ordered interface {
	Len() int
	At(int) (key, item Value)
	Lookup(Value, *budget.Budget) (Value, bool, error)
}

// Entry is a key and value in iteration order.
type Entry struct{ Key, Value Value }

// Value keeps a type-specific tag and the original Go value. In particular it
// does not erase the width or defined type of a number.
type Value struct {
	kind     Kind
	boxedAny bool
	raw      any
	ref      reflect.Value
}

var anyType = reflect.TypeFor[any]()

const hostPackage = "github.com/bowerbird-si/goblade"

func isHostType(t reflect.Type, name string) bool {
	return t.PkgPath() == hostPackage && t.Name() == name
}

func isAttributeBag(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer && t.Name() == "" {
		t = t.Elem()
	}
	return isHostType(t, "AttributeBag")
}

var orderedType = reflect.TypeFor[Ordered]()

// Wrap classifies a Go value without recursively inspecting it.
func Wrap(x any) Value {
	k := KindReflect
	switch x.(type) {
	case nil:
		k = KindNil
	case bool:
		k = KindBool
	case int, int8, int16, int32, int64:
		k = KindInt
	case uint, uint8, uint16, uint32, uint64, uintptr:
		k = KindUint
	case float32, float64:
		k = KindFloat
	case string:
		k = KindString
	case []byte:
		k = KindBytes
	case Ordered:
		k = KindCollection
	default:
		r := reflect.TypeOf(x)
		switch {
		case isHostType(r, "HTML") || isHostType(r, "Slot"):
			k = KindHTML
		case isAttributeBag(r):
			k = KindAttrs
		default:
			switch r.Kind() {
			case reflect.Bool:
				k = KindBool
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				k = KindInt
			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
				k = KindUint
			case reflect.Float32, reflect.Float64:
				k = KindFloat
			case reflect.String:
				k = KindString
			case reflect.Array:
				k = KindSlice
			case reflect.Slice:
				k = KindSlice
				if r.Elem().Kind() == reflect.Uint8 {
					k = KindBytes
				}
			case reflect.Map:
				k = KindMap
			case reflect.Func:
				k = KindFunc
			}
		}
	}
	return Value{kind: k, raw: x}
}

func fromReflect(r reflect.Value) Value {
	if !r.IsValid() || !r.CanInterface() {
		return Value{}
	}
	// Keep aggregates in reflection until a caller actually needs a boxed
	// Go value. Interface on an addressable array or struct copies its data.
	if r.Kind() == reflect.Array || r.Kind() == reflect.Struct {
		t, k := r.Type(), KindReflect
		switch {
		case t.Implements(orderedType):
			k = KindCollection
		case isHostType(t, "HTML") || isHostType(t, "Slot"):
			k = KindHTML
		case isAttributeBag(t):
			k = KindAttrs
		case r.Kind() == reflect.Array:
			k = KindSlice
		}
		return Value{kind: k, ref: r}
	}
	v := Wrap(r.Interface())
	// Remember addressability and static interface type for method access and nil equality.
	if r.CanAddr() || r.Kind() == reflect.Interface {
		v.ref = r
	}
	return v
}

// Unwrap returns the original Go value, boxing a reflected aggregate on demand.
func (v Value) Unwrap() any {
	if v.raw == nil && v.kind != KindNil {
		return v.ref.Interface()
	}
	return v.raw
}

// Probe returns a Go value only if boxing it does not copy an addressable
// aggregate. The evaluator can still inspect a declined value by reflection.
func (v Value) Probe() (any, bool) {
	if v.raw == nil && v.kind != KindNil && v.ref.CanAddr() {
		return nil, false
	}
	return v.Unwrap(), true
}

// MaxBoxedFieldReceiverBytes bounds the largest non-borrowed struct or array
// that generated probes may assert by value before work metering. Larger
// boxed aggregates decline and fall back to copy-free reflective selection.
const MaxBoxedFieldReceiverBytes = 256

// ProbeFieldReceiver borrows an addressable aggregate by pointer so generated
// Go can select a field without copying the receiver. Large boxed aggregates
// that would require a copy on type assertion are declined before metering.
// The pointer is read-only for the duration of the render.
func (v Value) ProbeFieldReceiver() (any, bool, bool) {
	if v.raw == nil && v.kind != KindNil {
		if v.ref.CanAddr() {
			return v.ref.Addr().Interface(), true, true
		}
		if k := v.ref.Kind(); (k == reflect.Struct || k == reflect.Array) && v.ref.Type().Size() > MaxBoxedFieldReceiverBytes {
			return nil, false, false
		}
		return v.ref.Interface(), false, true
	}
	if v.raw != nil {
		if rt := reflect.TypeOf(v.raw); rt != nil && (rt.Kind() == reflect.Struct || rt.Kind() == reflect.Array) && rt.Size() > MaxBoxedFieldReceiverBytes {
			return nil, false, false
		}
	}
	return v.raw, false, true
}

// Snapshot detaches an addressable reflected struct or array into an owned
// copy so host mutations cannot alter a stored template binding, while field
// selections on the original aggregate remain copy-free.
func (v Value) Snapshot(b *budget.Budget) (Value, error) {
	if v.raw != nil || v.kind == KindNil || !v.ref.IsValid() || !v.ref.CanAddr() {
		return v, nil
	}
	if k := v.ref.Kind(); k != reflect.Array && k != reflect.Struct {
		return v, nil
	}
	sz := v.ref.Type().Size()
	size := math.MaxInt
	if sz < uintptr(math.MaxInt) {
		size = int(sz)
	}
	if b != nil {
		if err := b.CheckOutput(size); err != nil {
			return Value{}, err
		}
		if err := b.ChargeWork(size); err != nil {
			return Value{}, err
		}
	}
	return Value{kind: v.kind, raw: v.ref.Interface()}, nil
}

// dynamicReflect uses the dynamic type of a boxed interface but does not copy
// an aggregate just to inspect it.
func (v Value) dynamicReflect() reflect.Value {
	if v.raw == nil && v.kind != KindNil {
		return v.ref
	}
	return reflect.ValueOf(v.raw)
}

// Kind returns the runtime tag.
func (v Value) Kind() Kind { return v.kind }

// DynamicType returns the Go type of the value inside any declared interface.
func (v Value) DynamicType() reflect.Type {
	if r := v.dynamicReflect(); r.IsValid() {
		return r.Type()
	}
	return nil
}

// Type returns the original Go type, including a declared interface type.
func (v Value) Type() reflect.Type {
	if v.boxedAny {
		return anyType
	}
	if r := v.reflectValue(); r.IsValid() {
		return r.Type()
	}
	return nil
}

// BoxInterface retains the declared interface type of an assigned value.
func BoxInterface(v Value, t reflect.Type) Value {
	r := reflect.New(t).Elem()
	if x := v.dynamicReflect(); x.IsValid() {
		r.Set(x)
	}
	return fromReflect(r)
}

func (v Value) reflectValue() reflect.Value {
	if v.ref.IsValid() {
		return v.ref
	}
	return reflect.ValueOf(v.raw)
}

// IsNil reports whether a value contains nil, including typed nil.
func (v Value) IsNil() bool {
	if v.kind == KindNil {
		return true
	}
	switch v.kind {
	case KindMap, KindSlice, KindFunc, KindReflect, KindCollection, KindAttrs:
		r := v.dynamicReflect()
		switch r.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func, reflect.UnsafePointer:
			return r.IsNil()
		}
	case KindBytes:
		return v.bytes() == nil
	}
	return false
}

// Len returns the byte length of text or the count of entries in a container.
func Len(v Value) (int, error) {
	if v.IsNil() {
		return 0, nil
	}
	switch v.kind {
	case KindString:
		return len(v.string()), nil
	case KindHTML:
		return len(v.Unwrap().(interface{ String() string }).String()), nil
	case KindBytes:
		return len(v.bytes()), nil
	case KindAttrs:
		return v.Unwrap().(attributeView).GobladeAttributeLen(), nil
	case KindCollection:
		return v.Unwrap().(Ordered).Len(), nil
	case KindSlice, KindMap:
		return v.dynamicReflect().Len(), nil
	default:
		return 0, fmt.Errorf("length is undefined for %T", v.raw)
	}
}

type phpCollectionMarker interface{ GobladePHPCollection() }

// IsTruthy uses the zero value and empty-container rules, without PHP coercion.
func IsTruthy(v Value) bool {
	if v.IsNil() {
		return false
	}
	switch v.kind {
	case KindBool:
		return v.boolean()
	case KindInt:
		return v.signed() != 0
	case KindUint:
		return v.unsigned() != 0
	case KindFloat:
		return v.floating() != 0
	case KindCollection:
		if _, ok := v.raw.(phpCollectionMarker); ok {
			return true
		}
		n, _ := Len(v)
		return n != 0
	case KindString, KindBytes, KindHTML, KindAttrs, KindMap, KindSlice:
		n, _ := Len(v)
		return n != 0
	default:
		return true
	}
}

// IsEmpty is the inverse of IsTruthy.
func IsEmpty(v Value) bool { return !IsTruthy(v) }

func (v Value) bytes() []byte {
	if x, ok := v.raw.([]byte); ok {
		return x
	}
	return reflect.ValueOf(v.raw).Bytes()
}

func (v Value) boolean() bool {
	if x, ok := v.raw.(bool); ok {
		return x
	}
	return reflect.ValueOf(v.raw).Bool()
}
func (v Value) string() string {
	if x, ok := v.raw.(string); ok {
		return x
	}
	return reflect.ValueOf(v.raw).String()
}
func (v Value) signed() int64 {
	switch x := v.raw.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case int8:
		return int64(x)
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	default:
		return reflect.ValueOf(x).Int()
	}
}
func (v Value) unsigned() uint64 {
	switch x := v.raw.(type) {
	case uint:
		return uint64(x)
	case uint64:
		return x
	case uint8:
		return uint64(x)
	case uint16:
		return uint64(x)
	case uint32:
		return uint64(x)
	case uintptr:
		return uint64(x)
	default:
		return reflect.ValueOf(x).Uint()
	}
}
func (v Value) floating() float64 {
	switch x := v.raw.(type) {
	case float32:
		return float64(x)
	case float64:
		return x
	default:
		return reflect.ValueOf(x).Float()
	}
}

// Text distinguishes trusted markup from ordinary display text.
type Text struct {
	String  string
	Trusted bool
}

// Display formats scalars without invoking arbitrary stringer methods.
func Display(v Value, b *budget.Budget) (Text, error) {
	if v.IsNil() {
		return Text{}, nil
	}
	var s string
	switch v.kind {
	case KindBool:
		s = strconv.FormatBool(v.boolean())
	case KindInt:
		s = strconv.FormatInt(v.signed(), 10)
	case KindUint:
		s = strconv.FormatUint(v.unsigned(), 10)
	case KindFloat:
		s = strconv.FormatFloat(v.floating(), 'g', -1, reflect.TypeOf(v.raw).Bits())
	case KindString:
		s = v.string()
	case KindBytes:
		x := v.bytes()
		if err := b.ChargeWork(len(x)); err != nil {
			return Text{}, err
		}
		if err := b.CheckOutput(len(x)); err != nil {
			return Text{}, err
		}
		return Text{String: string(x)}, nil
	case KindHTML:
		s = v.Unwrap().(interface{ String() string }).String()
	case KindAttrs:
		s, err := renderAttributes(v.Unwrap().(attributeView), b)
		return Text{String: s, Trusted: err == nil}, err
	case KindCollection:
		if _, ok := v.raw.(phpCollectionMarker); ok {
			s, err := Encode(v, b, 0, false, false)
			if err != nil {
				return Text{}, err
			}
			return Text{String: s}, nil
		}
		return Text{}, fmt.Errorf("cannot display %T as text", v.raw)
	default:
		return Text{}, fmt.Errorf("cannot display %T as text", v.raw)
	}
	if err := b.ChargeWork(len(s)); err != nil {
		return Text{}, err
	}
	return Text{String: s, Trusted: v.kind == KindHTML}, nil
}
