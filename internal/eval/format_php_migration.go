//go:build !goblade_no_format

package eval

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"

	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/value"
	"github.com/bowerbird-si/laravel-go-format/php"
)

// These helpers preserve PHP behavior when a migrated expression depends on
// untyped data. They do not invoke application methods or grant HTML trust.
func phpMigrationHelpers(r formatRegistry) {
	r.add("blade_echo", func(c *formatCall, v value.Value) (any, error) {
		switch v.Kind() {
		case value.KindHTML, value.KindAttrs:
			return v.Unwrap(), nil
		}
		switch v.Unwrap().(type) {
		case *collections.Collection, *collections.Handle:
			return value.Encode(v, c.b, 0, false, false)
		}
		val, err := c.project(v)
		if err != nil {
			return nil, err
		}
		return php.Echo(val), nil
	}, 1, 1, checked)
	r.add("blade_raw", func(v value.Value) (any, error) {
		if !v.IsNil() && (v.Kind() == value.KindHTML || v.Kind() == value.KindAttrs) {
			return v.Unwrap(), nil
		}
		return nil, typeError("migrated raw PHP output requires HTML, AttributeBag, or Slot")
	}, 1, 1, checked)
	r.add("blade_attributes", func(c *formatCall, v value.Value) (any, error) {
		if v.Kind() == value.KindHTML {
			method, ok, err := value.GetMethod(v, "Attributes", c.b)
			if err != nil {
				return nil, err
			}
			if ok {
				attrs, err := value.Call(context.Background(), method, nil, c.b)
				return attrs.Unwrap(), err
			}
		}
		attrs, _, err := value.GetAttr(v, "attributes", c.b, true)
		return attrs.Unwrap(), err
	}, 1, 1, checked)
	r.add("dynamic", func(v value.Value) any { return v.Unwrap() }, 1, 1, checked)
	r.add("strict_eq", func(c *formatCall, a, b value.Value) (bool, error) {
		s := strictPHP{b: c.b, left: map[arrayRef]bool{}, right: map[arrayRef]bool{}}
		return s.equal(a, b, 0)
	}, 2, 2, checked)
	r.add("arithmetic", func(c *formatCall, op string, a, b value.Value) (any, error) {
		i, x, leftInt, err := arithmeticNumber(a, c.b)
		if err != nil {
			return nil, err
		}
		j, y, rightInt, err := arithmeticNumber(b, c.b)
		if err != nil {
			return nil, err
		}
		if op == "%" {
			if !leftInt {
				i = php.Intval(x)
			}
			if !rightInt {
				j = php.Intval(y)
			}
			if j == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			return i % j, nil
		}
		switch op {
		case "+":
			if leftInt && rightInt && (j <= 0 || i <= math.MaxInt64-j) && (j >= 0 || i >= math.MinInt64-j) {
				return i + j, nil
			}
			return x + y, nil
		case "-":
			if leftInt && rightInt && (j >= 0 || i <= math.MaxInt64+j) && (j <= 0 || i >= math.MinInt64+j) {
				return i - j, nil
			}
			return x - y, nil
		case "*":
			if leftInt && rightInt && (j == 0 || !(i == math.MinInt64 && j == -1) && (i*j)/j == i) {
				return i * j, nil
			}
			return x * y, nil
		default:
			return nil, typeError("unsupported PHP arithmetic")
		}
	}, 3, 3, checked)
}

func arithmeticNumber(v value.Value, b *budget.Budget) (int64, float64, bool, error) {
	i := int64(0)
	r := reflect.ValueOf(v.Unwrap())
	switch v.Kind() {
	case value.KindNil:
	case value.KindBool:
		if r.Bool() {
			i = 1
		}
	case value.KindInt:
		i = r.Int()
	case value.KindUint:
		u := r.Uint()
		if u > math.MaxInt64 {
			return 0, float64(u), false, nil
		}
		i = int64(u)
	case value.KindFloat:
		return 0, r.Float(), false, nil
	case value.KindString:
		s := r.String()
		if err := b.ChargeWork(len(s)); err != nil {
			return 0, 0, false, err
		}
		if !encode.IsNumeric(s) {
			return 0, 0, false, typeError("PHP arithmetic requires numeric operands")
		}
		s = strings.Trim(s, " \t\n\r\v\f")
		if parsed, err := strconv.ParseInt(s, 10, 64); err == nil {
			i = parsed
		} else {
			f, _ := strconv.ParseFloat(s, 64) // Out-of-range numeric strings become infinities.
			return 0, f, false, nil
		}
	default:
		return 0, 0, false, typeError("PHP arithmetic requires numeric operands")
	}
	return i, float64(i), true, nil
}

type strictPHP struct {
	b           *budget.Budget
	left, right map[arrayRef]bool
}

type arrayRef struct {
	typ reflect.Type
	ptr uintptr
	len int
}

func phpArray(k value.Kind) bool {
	return k == value.KindSlice || k == value.KindMap || k == value.KindCollection
}

func arrayIdentity(v value.Value, n int) arrayRef {
	if v.Type().Kind() == reflect.Array {
		return arrayRef{}
	}
	r := reflect.ValueOf(v.Unwrap())
	switch r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		return arrayRef{r.Type(), r.Pointer(), n}
	}
	return arrayRef{}
}

func (s strictPHP) equal(a, b value.Value, depth int) (bool, error) {
	if err := s.b.CheckCancellation(); err != nil {
		return false, err
	}
	if err := s.b.CheckDataDepth(depth); err != nil {
		return false, err
	}
	if depth > 1024 {
		return false, &budget.Error{Kind: budget.KindLimit, Resource: "PHP comparison depth"}
	}
	if err := s.b.ChargeWork(1); err != nil {
		return false, err
	}
	ka, kb := a.Kind(), b.Kind()
	ha, oka := a.Unwrap().(*collections.Handle)
	hb, okb := b.Unwrap().(*collections.Handle)
	if oka || okb {
		return oka && okb && ha == hb, nil
	}
	if phpArray(ka) && phpArray(kb) {
		n, err := value.Len(a)
		if err != nil {
			return false, err
		}
		m, err := value.Len(b)
		if err != nil || n != m {
			return false, err
		}
		if n == 0 {
			return true, nil
		}
		x, y := arrayIdentity(a, n), arrayIdentity(b, m)
		if s.left[x] || s.right[y] {
			return false, typeError("cycle in strict PHP comparison")
		}
		if x.ptr != 0 {
			s.left[x] = true
			defer delete(s.left, x)
		}
		if y.ptr != 0 {
			s.right[y] = true
			defer delete(s.right, y)
		}
		// Ordered values retain insertion order. Native Go maps have no
		// insertion order, so use Goblade's canonical key iteration order.
		left, err := value.Iter(a, s.b)
		if err != nil {
			return false, err
		}
		right, err := value.Iter(b, s.b)
		if err != nil {
			return false, err
		}
		if len(left) != len(right) {
			return false, nil
		}
		for i, entry := range left {
			eq, err := s.equal(entry.Key, right[i].Key, depth+1)
			if err != nil || !eq {
				return eq, err
			}
			eq, err = s.equal(entry.Value, right[i].Value, depth+1)
			if err != nil || !eq {
				return eq, err
			}
		}
		return true, nil
	}
	if ka == value.KindInt && kb == value.KindUint || ka == value.KindUint && kb == value.KindInt {
		if ka == value.KindUint {
			a, b = b, a
		}
		i := reflect.ValueOf(a.Unwrap()).Int()
		return i >= 0 && uint64(i) == reflect.ValueOf(b.Unwrap()).Uint(), nil
	}
	if ka != kb {
		return false, nil
	}
	switch ka {
	case value.KindNil:
		return true, nil
	case value.KindString, value.KindBytes, value.KindBool, value.KindInt, value.KindUint, value.KindFloat:
		x, y := reflect.ValueOf(a.Unwrap()), reflect.ValueOf(b.Unwrap())
		switch ka {
		case value.KindString, value.KindBytes:
			if x.Len() != y.Len() {
				return false, nil
			}
			if err := s.b.ChargeWork(x.Len()); err != nil {
				return false, err
			}
			if ka == value.KindBytes {
				return bytes.Equal(x.Bytes(), y.Bytes()), nil
			}
			return x.String() == y.String(), nil
		case value.KindBool:
			return x.Bool() == y.Bool(), nil
		case value.KindInt:
			return x.Int() == y.Int(), nil
		case value.KindUint:
			return x.Uint() == y.Uint(), nil
		default:
			return x.Float() == y.Float(), nil
		}
	default:
		return false, typeError("unsupported values in strict PHP comparison")
	}
}

func phpLooseEq(c *formatCall, a, b value.Value, left, right map[*collections.Handle]bool, depth int) (bool, error) {
	if err := c.b.CheckCancellation(); err != nil {
		return false, err
	}
	if err := c.b.CheckDataDepth(depth); err != nil {
		return false, err
	}
	if err := c.b.ChargeWork(1); err != nil {
		return false, err
	}
	ha, oka := a.Unwrap().(*collections.Handle)
	hb, okb := b.Unwrap().(*collections.Handle)
	if oka && ha != nil || okb && hb != nil {
		if oka && ha != nil && okb && hb != nil {
			if ha == hb {
				return true, nil
			}
			if ha.Len() != hb.Len() {
				return false, nil
			}
			if left[ha] || right[hb] {
				return false, typeError("cycle in loose PHP collection comparison")
			}
			left[ha] = true
			defer delete(left, ha)
			right[hb] = true
			defer delete(right, hb)
			// Compare items by key regardless of order, matching PHP object/array == semantics.
			for i := range ha.Len() {
				if err := c.b.ChargeIteration(); err != nil {
					return false, err
				}
				k, va := ha.At(i)
				vb, found, err := hb.Lookup(k, c.b)
				if err != nil {
					return false, err
				}
				if !found {
					return false, nil
				}
				eq, err := phpLooseEq(c, va, vb, left, right, depth+1)
				if err != nil || !eq {
					return eq, err
				}
			}
			return true, nil
		}
		other := b
		if !oka || ha == nil {
			other = a
		}
		if other.Kind() == value.KindBool {
			return value.IsTruthy(other), nil
		}
		return false, nil
	}
	xa, err := c.project(a)
	if err != nil {
		return false, err
	}
	xb, err := c.project(b)
	if err != nil {
		return false, err
	}
	return php.TryLooseEq(xa, xb)
}
