package eval

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"reflect"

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
		if _, ok := v.Unwrap().(*collections.Collection); ok {
			return value.Encode(v, c.b, 0, false, false)
		}
		val, err := c.project(v)
		if err != nil {
			return nil, err
		}
		return php.Echo(val), nil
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
		ka, kb := a.Kind(), b.Kind()
		if ka != kb && !(ka == value.KindInt && kb == value.KindUint || ka == value.KindUint && kb == value.KindInt) {
			return false, nil
		}
		switch ka {
		case value.KindString:
			return reflect.ValueOf(a.Unwrap()).String() == reflect.ValueOf(b.Unwrap()).String(), nil
		case value.KindBytes:
			return bytes.Equal(reflect.ValueOf(a.Unwrap()).Bytes(), reflect.ValueOf(b.Unwrap()).Bytes()), nil
		case value.KindNil, value.KindBool, value.KindInt, value.KindUint, value.KindFloat:
			left, err := c.project(a)
			if err != nil {
				return false, err
			}
			right, err := c.project(b)
			if err != nil {
				return false, err
			}
			return php.TryLooseEq(left, right)
		default:
			return false, fmt.Errorf("strict PHP comparison requires scalar values")
		}
	}, 2, 2, checked)
	r.add("arithmetic", func(c *formatCall, op string, a, b value.Value) (any, error) {
		// Strictly reject arbitrary host values and nonnumeric strings.
		for _, v := range []value.Value{a, b} {
			switch v.Kind() {
			case value.KindInt, value.KindUint, value.KindFloat, value.KindBool, value.KindNil:
			case value.KindString:
				if !encode.IsNumeric(reflect.ValueOf(v.Unwrap()).String()) {
					return nil, typeError("PHP arithmetic requires numeric operands")
				}
			default:
				return nil, typeError("PHP arithmetic requires numeric operands")
			}
		}
		l, err := c.project(a)
		if err != nil {
			return nil, err
		}
		rr, err := c.project(b)
		if err != nil {
			return nil, err
		}
		if op == "%" {
			i, j := php.Intval(l), php.Intval(rr)
			if j == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			return i % j, nil
		}
		x, y := php.Floatval(l), php.Floatval(rr)
		result := 0.0
		switch op {
		case "+":
			result = x + y
		case "-":
			result = x - y
		case "*":
			result = x * y
		default:
			return nil, typeError("unsupported PHP arithmetic")
		}
		if a.Kind() != value.KindFloat && b.Kind() != value.KindFloat && a.Kind() != value.KindString && b.Kind() != value.KindString && result >= math.MinInt64 && result < math.MaxInt64 && result == math.Trunc(result) {
			i, j := php.Intval(l), php.Intval(rr)
			switch op {
			case "+":
				if (j <= 0 || i <= math.MaxInt64-j) && (j >= 0 || i >= math.MinInt64-j) {
					return i + j, nil
				}
			case "-":
				if (j >= 0 || i <= math.MaxInt64+j) && (j <= 0 || i >= math.MinInt64+j) {
					return i - j, nil
				}
			case "*":
				if j == 0 || i == 0 {
					return int64(0), nil
				}
				if !(i == math.MinInt64 && j == -1) && (i*j)/j == i {
					return i * j, nil
				}
			}
		}
		return result, nil
	}, 3, 3, checked)
}
