package value

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/bowerbird-si/goblade/internal/budget"
)

// GetIndex returns the value and presence independently. Go map keys must be
// assignable to the key type, while collection keys follow collection rules.
func GetIndex(v, key Value, b *budget.Budget) (Value, bool, error) {
	return GetIndexWith(v, key, b, nil)
}

// GetIndexWith lets the evaluator fit an untyped constant to a Go map's
// declared key type without repeating pointer/interface traversal.
// ErrIndexBounds identifies a valid integral index outside its container.
var ErrIndexBounds = errors.New("index out of range")

func GetIndexWith(v, key Value, b *budget.Budget, bind func(reflect.Type) (Value, error)) (Value, bool, error) {
	if err := b.ChargeWork(1); err != nil {
		return Value{}, false, err
	}
	if v.kind == KindCollection && !v.IsNil() {
		return v.Unwrap().(Ordered).Lookup(key, b)
	}
	if v.kind == KindAttrs {
		if v.IsNil() {
			return Value{}, false, nil
		}
		if key.kind != KindString {
			return Value{}, false, fmt.Errorf("attribute name must be a string")
		}
		a := v.Unwrap().(attributeView)
		return lookupAttribute(a.GobladeAttributeLen(), a.GobladeAttributeAt, key, b)
	}
	if v.kind == KindMap && bind == nil && key.kind == KindString {
		if k, ok := key.raw.(string); ok {
			switch m := v.raw.(type) {
			case map[string]any:
				if err := b.ChargeWork(len(k)); err != nil {
					return Value{}, false, err
				}
				x, found := m[k]
				if !found {
					return Value{}, false, nil
				}
				w := Wrap(x)
				w.boxedAny = true
				return w, true, nil
			case map[string]string:
				if err := b.ChargeWork(len(k)); err != nil {
					return Value{}, false, err
				}
				x, found := m[k]
				if !found {
					return Value{}, false, nil
				}
				return Wrap(x), true, nil
			}
		}
	}
	s := traversal{b: b}
	r, _, err := resolve(v, &s)
	if err != nil {
		return Value{}, false, err
	}
	if !r.IsValid() {
		return Value{}, false, nil
	}
	switch r.Kind() {
	case reflect.Map:
		if bind != nil {
			key, err = bind(r.Type().Key())
			if err != nil {
				return Value{}, false, err
			}
		}
		k := key.dynamicReflect()
		if !k.IsValid() && r.Type().Key().Kind() == reflect.Interface {
			k = reflect.Zero(r.Type().Key())
		}
		if !k.IsValid() || !k.Type().AssignableTo(r.Type().Key()) {
			return Value{}, false, fmt.Errorf("invalid map key %T", key.raw)
		}
		if k.Kind() == reflect.String {
			if err := b.ChargeWork(k.Len()); err != nil {
				return Value{}, false, err
			}
		}
		if !orderedKey(k.Kind()) && k.Kind() != reflect.Interface {
			if err := chargeHash(k, b, 0); err != nil {
				return Value{}, false, err
			}
		} else if r.Type().Key().Kind() == reflect.Interface && k.Kind() != reflect.String {
			if err := chargeHash(k, b, 0); err != nil {
				return Value{}, false, err
			}
		}
		if !k.Comparable() {
			return Value{}, false, fmt.Errorf("invalid map key %T", key.raw)
		}
		x := r.MapIndex(k)
		return fromReflect(x), x.IsValid(), nil
	case reflect.Array, reflect.Slice, reflect.String:
		i, ok := index(key, r.Len())
		if !ok || i == r.Len() {
			if key.kind == KindInt || key.kind == KindUint {
				return Value{}, false, ErrIndexBounds
			}
			return Value{}, false, fmt.Errorf("index is not an integer")
		}
		if r.Kind() == reflect.String {
			return Wrap(r.String()[i]), true, nil
		}
		return fromReflect(r.Index(i)), true, nil
	default:
		return Value{}, false, fmt.Errorf("cannot index %T", v.raw)
	}
}

func chargeHash(v reflect.Value, b *budget.Budget, depth int) error {
	if err := b.CheckDataDepth(depth); err != nil {
		return err
	}
	if err := b.ChargeWork(1); err != nil {
		return err
	}
	switch v.Kind() {
	case reflect.String:
		return b.ChargeWork(v.Len())
	case reflect.Interface:
		if !v.IsNil() {
			return chargeHash(v.Elem(), b, depth+1)
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if err := chargeHash(v.Index(i), b, depth+1); err != nil {
				return err
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if err := chargeHash(v.Field(i), b, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func index(v Value, n int) (int, bool) {
	switch v.kind {
	case KindInt:
		x := v.signed()
		return int(x), x >= 0 && uint64(x) <= uint64(n)
	case KindUint:
		x := v.unsigned()
		return int(x), x <= uint64(n)
	}
	return 0, false
}

// Slice borrows a Go string, slice or addressable array between optional bounds.
func Slice(v Value, lo, hi *Value, b *budget.Budget) (Value, error) {
	if err := b.ChargeWork(1); err != nil {
		return Value{}, err
	}
	s := traversal{b: b}
	r, _, err := resolve(v, &s)
	if err != nil {
		return Value{}, err
	}
	switch r.Kind() {
	case reflect.String, reflect.Slice:
	case reflect.Array:
		if !r.CanAddr() {
			return Value{}, fmt.Errorf("array is not addressable")
		}
	default:
		return Value{}, fmt.Errorf("cannot slice %T", v.raw)
	}
	l, h := 0, r.Len()
	limit := h
	if r.Kind() == reflect.Slice {
		limit = r.Cap()
	}
	if lo != nil {
		if l, ok := index(*lo, limit); !ok {
			return Value{}, fmt.Errorf("invalid lower slice bound")
		} else {
			return sliceRange(r, l, h, limit, hi)
		}
	}
	return sliceRange(r, l, h, limit, hi)
}

func sliceRange(r reflect.Value, l, h, limit int, hi *Value) (Value, error) {
	if hi != nil {
		var ok bool
		h, ok = index(*hi, limit)
		if !ok {
			return Value{}, fmt.Errorf("invalid upper slice bound")
		}
	}
	if h < l {
		return Value{}, fmt.Errorf("invalid slice bounds")
	}
	return fromReflect(r.Slice(l, h)), nil
}

func orderedKey(k reflect.Kind) bool {
	switch k {
	case reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	}
	return false
}

// StableSort uses a metered merge sort. A failed comparison stops immediately.
func StableSort[T any](items []T, b *budget.Budget, cmp func(T, T) (int, error)) error {
	if len(items) < 2 {
		return nil
	}
	if err := b.ChargeWork(len(items)); err != nil {
		return err
	}
	scratch := make([]T, len(items))
	var split func(int, int) error
	split = func(lo, hi int) error {
		if hi-lo < 2 {
			return nil
		}
		mid := lo + (hi-lo)/2
		if err := split(lo, mid); err != nil {
			return err
		}
		if err := split(mid, hi); err != nil {
			return err
		}
		if err := b.ChargeWork(hi - lo); err != nil {
			return err
		}
		copy(scratch[lo:hi], items[lo:hi])
		l, r := lo, mid
		for i := lo; i < hi; i++ {
			left := r == hi
			if !left && l < mid {
				c, err := cmp(scratch[l], scratch[r])
				if err != nil {
					return err
				}
				left = c <= 0
			}
			if left {
				items[i] = scratch[l]
				l++
			} else {
				items[i] = scratch[r]
				r++
			}
		}
		return nil
	}
	return split(0, len(items))
}

func sortedKeys(r reflect.Value, b *budget.Budget) ([]reflect.Value, error) {
	if !orderedKey(r.Type().Key().Kind()) {
		return nil, fmt.Errorf("cannot order map keys of type %s", r.Type().Key())
	}
	if err := b.ChargeWork(r.Len()); err != nil {
		return nil, err
	}
	keys := r.MapKeys()
	err := StableSort(keys, b, func(a, c reflect.Value) (int, error) { return Compare(fromReflect(a), fromReflect(c), b) })
	return keys, err
}

// Iter snapshots key/value pairs, retaining ordered collections and sorting
// supported Go map keys. It reserves iterations before allocating its snapshot.
func Iter(v Value, b *budget.Budget) ([]Entry, error) {
	return IterInto(v, b, nil)
}

// IterInto snapshots key/value pairs into buf when it has enough capacity,
// avoiding a heap allocation for small collections.
func IterInto(v Value, b *budget.Budget, buf []Entry) ([]Entry, error) {
	if v.IsNil() {
		return nil, nil
	}
	if v.kind == KindCollection || v.kind == KindAttrs {
		n, err := Len(v)
		if err != nil {
			return nil, err
		}
		if err = b.ChargeWork(n); err != nil {
			return nil, err
		}
		if err = b.ChargeIterations(n); err != nil {
			return nil, err
		}
		if err = budget.CheckSlots(n, 128); err != nil {
			return nil, err
		}
		var out []Entry
		if n <= cap(buf) {
			out = buf[:n]
		} else {
			out = make([]Entry, n)
		}
		if v.kind == KindCollection {
			o := v.Unwrap().(Ordered)
			for i := range out {
				out[i].Key, out[i].Value = o.At(i)
			}
		} else {
			a := v.Unwrap().(attributeView)
			for i := range out {
				k, x := a.GobladeAttributeAt(i)
				out[i] = Entry{Wrap(k), Wrap(x)}
			}
		}
		return out, nil
	}
	s := traversal{b: b}
	r, _, err := resolve(v, &s)
	if err != nil {
		return nil, err
	}
	switch r.Kind() {
	case reflect.Array, reflect.Slice, reflect.Map:
	default:
		return nil, fmt.Errorf("cannot iterate %T", v.raw)
	}
	if err = b.ChargeWork(r.Len()); err != nil {
		return nil, err
	}
	if err = b.ChargeIterations(r.Len()); err != nil {
		return nil, err
	}
	var keys []reflect.Value
	if r.Kind() == reflect.Map {
		keys, err = sortedKeys(r, b)
		if err != nil {
			return nil, err
		}
	}
	if err = budget.CheckSlots(r.Len(), 128); err != nil {
		return nil, err
	}
	out := make([]Entry, r.Len())
	for i := range out {
		if r.Kind() == reflect.Map {
			if keys[i].Kind() == reflect.String {
				if err := b.ChargeWork(keys[i].Len()); err != nil {
					return nil, err
				}
			}
			out[i] = Entry{fromReflect(keys[i]), fromReflect(r.MapIndex(keys[i]))}
		} else {
			out[i] = Entry{Wrap(i), fromReflect(r.Index(i))}
		}
	}
	return out, nil
}
