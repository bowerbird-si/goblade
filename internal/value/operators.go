package value

import (
	"fmt"
	"math"
	"reflect"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
)

// Equal compares Go values. Interface payloads are checked before Go equality
// so a nested noncomparable dynamic value cannot panic.
func Equal(a, c Value, b *budget.Budget) (bool, error) {
	if a.Type() == nil || c.Type() == nil {
		if a.Type() == nil {
			a = c
		}
		return a.IsNil() && (!a.boxedAny || a.raw == nil) && (!a.ref.IsValid() || a.ref.Kind() != reflect.Interface || a.ref.IsNil()), b.ChargeWork(1)
	}
	if a.kind == KindNil || c.kind == KindNil {
		return a.kind == c.kind, b.ChargeWork(1)
	}
	ar, cr := a.dynamicReflect(), c.dynamicReflect()
	if ar.Type() != cr.Type() {
		return false, b.ChargeWork(1)
	}
	if err := b.ChargeWork(1); err != nil {
		return false, err
	}
	switch a.kind {
	case KindString:
		x, y := a.string(), c.string()
		if err := b.ChargeWork(min(len(x), len(y))); err != nil {
			return false, err
		}
		return x == y, nil
	case KindBool:
		return a.boolean() == c.boolean(), nil
	case KindInt:
		return a.signed() == c.signed(), nil
	case KindUint:
		return a.unsigned() == c.unsigned(), nil
	case KindFloat:
		return a.floating() == c.floating(), nil
	}
	return equalReflect(ar, cr, b, 0)
}

func equalReflect(a, c reflect.Value, b *budget.Budget, depth int) (bool, error) {
	if err := b.CheckDataDepth(depth); err != nil {
		return false, err
	}
	if err := b.ChargeWork(1); err != nil {
		return false, err
	}
	if a.Type() != c.Type() {
		return false, nil
	}
	if !a.Type().Comparable() {
		return false, fmt.Errorf("noncomparable type %s", a.Type())
	}
	switch a.Kind() {
	case reflect.Map, reflect.Slice, reflect.Func:
		return false, fmt.Errorf("noncomparable type %s", a.Type())
	case reflect.Interface:
		if a.IsNil() || c.IsNil() {
			return a.IsNil() == c.IsNil(), nil
		}
		return equalReflect(a.Elem(), c.Elem(), b, depth+1)
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if a.Type().Field(i).Name == "_" {
				continue
			}
			x, err := equalReflect(a.Field(i), c.Field(i), b, depth+1)
			if err != nil || !x {
				return x, err
			}
		}
		return true, nil
	case reflect.Array:
		if !a.Type().Comparable() {
			return false, fmt.Errorf("noncomparable type %s", a.Type())
		}
		for i := 0; i < a.Len(); i++ {
			x, err := equalReflect(a.Index(i), c.Index(i), b, depth+1)
			if err != nil || !x {
				return x, err
			}
		}
		return true, nil
	case reflect.String:
		x, y := a.String(), c.String()
		if err := b.ChargeWork(min(len(x), len(y))); err != nil {
			return false, err
		}
		return x == y, nil
	case reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
		return a.Pointer() == c.Pointer(), nil
	case reflect.Bool:
		return a.Bool() == c.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == c.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() == c.Uint(), nil
	case reflect.Float32, reflect.Float64:
		return a.Float() == c.Float(), nil
	case reflect.Complex64, reflect.Complex128:
		return a.Complex() == c.Complex(), nil
	default:
		return false, fmt.Errorf("noncomparable type %s", a.Type())
	}
}

func order[T ~int64 | ~uint64 | ~float64](a, c T) int {
	if a < c {
		return -1
	}
	if a > c {
		return 1
	}
	return 0
}

// Compare orders same-typed strings and numbers. NaN is unordered.
func Compare(a, c Value, b *budget.Budget) (int, error) {
	if err := b.ChargeWork(1); err != nil {
		return 0, err
	}
	if reflect.TypeOf(a.raw) != reflect.TypeOf(c.raw) {
		return 0, fmt.Errorf("cannot order %T and %T", a.raw, c.raw)
	}
	switch a.kind {
	case KindInt:
		return order(a.signed(), c.signed()), nil
	case KindUint:
		return order(a.unsigned(), c.unsigned()), nil
	case KindFloat:
		x, y := a.floating(), c.floating()
		if math.IsNaN(x) || math.IsNaN(y) {
			return 0, fmt.Errorf("NaN is unordered")
		}
		return order(x, y), nil
	case KindString:
		x, y := a.string(), c.string()
		if err := b.ChargeWork(min(len(x), len(y))); err != nil {
			return 0, err
		}
		return strings.Compare(x, y), nil
	default:
		return 0, fmt.Errorf("cannot order %T", a.raw)
	}
}

func mathOp(op byte, a, c Value, b *budget.Budget) (Value, error) {
	if err := b.ChargeWork(1); err != nil {
		return Value{}, err
	}
	t := reflect.TypeOf(a.raw)
	if t == nil || t != reflect.TypeOf(c.raw) {
		return Value{}, fmt.Errorf("operator %c does not accept %T and %T", op, a.raw, c.raw)
	}
	switch a.kind {
	case KindInt:
		x, y := a.signed(), c.signed()
		if y == 0 && (op == '/' || op == '%') {
			return Value{}, fmt.Errorf("division by zero")
		}
		switch op {
		case '+':
			x += y
		case '-':
			x -= y
		case '*':
			x *= y
		case '/':
			x /= y
		case '%':
			x %= y
		}
		if t.Kind() == reflect.Int && t.PkgPath() == "" {
			return Wrap(int(x)), nil
		}
		if t.Kind() == reflect.Int64 && t.PkgPath() == "" {
			return Wrap(x), nil
		}
		r := reflect.New(t).Elem()
		r.SetInt(x)
		return Wrap(r.Interface()), nil
	case KindUint:
		x, y := a.unsigned(), c.unsigned()
		if y == 0 && (op == '/' || op == '%') {
			return Value{}, fmt.Errorf("division by zero")
		}
		switch op {
		case '+':
			x += y
		case '-':
			x -= y
		case '*':
			x *= y
		case '/':
			x /= y
		case '%':
			x %= y
		}
		if t.Kind() == reflect.Uint && t.PkgPath() == "" {
			return Wrap(uint(x)), nil
		}
		if t.Kind() == reflect.Uint64 && t.PkgPath() == "" {
			return Wrap(x), nil
		}
		r := reflect.New(t).Elem()
		r.SetUint(x)
		return Wrap(r.Interface()), nil
	case KindFloat:
		x, y := a.floating(), c.floating()
		if op == '%' {
			return Value{}, fmt.Errorf("remainder requires integers")
		}
		if op == '/' && y == 0 {
			return Value{}, fmt.Errorf("division by zero")
		}
		if t.Kind() == reflect.Float32 {
			n := floatOp(op, float32(x), float32(y))
			if t.PkgPath() == "" {
				return Wrap(n), nil
			}
			x = float64(n)
		} else {
			x = floatOp(op, x, y)
			if t.PkgPath() == "" {
				return Wrap(x), nil
			}
		}
		r := reflect.New(t).Elem()
		r.SetFloat(x)
		return Wrap(r.Interface()), nil
	case KindString:
		if op == '+' {
			x, y := a.string(), c.string()
			if len(y) > math.MaxInt-len(x) {
				return Value{}, &budget.Error{Kind: budget.KindLimit, Resource: "string length"}
			}
			size := len(x) + len(y)
			if err := b.CheckOutput(size); err != nil {
				return Value{}, err
			}
			if err := b.ChargeWork(size); err != nil {
				return Value{}, err
			}
			s := x + y
			if t.PkgPath() == "" {
				return Wrap(s), nil
			}
			r := reflect.New(t).Elem()
			r.SetString(s)
			return Wrap(r.Interface()), nil
		}
	}
	return Value{}, fmt.Errorf("operator %c does not accept %T", op, a.raw)
}

func floatOp[T ~float32 | ~float64](op byte, x, y T) T {
	switch op {
	case '+':
		return x + y
	case '-':
		return x - y
	case '*':
		return x * y
	default:
		return x / y
	}
}

// Add sums same-typed numbers or concatenates same-typed strings.
func Add(a, c Value, b *budget.Budget) (Value, error) { return mathOp('+', a, c, b) }

// Sub subtracts same-typed numbers.
func Sub(a, c Value, b *budget.Budget) (Value, error) { return mathOp('-', a, c, b) }

// Mul multiplies same-typed numbers.
func Mul(a, c Value, b *budget.Budget) (Value, error) { return mathOp('*', a, c, b) }

// Div divides same-typed numbers, rejecting zero divisors.
func Div(a, c Value, b *budget.Budget) (Value, error) { return mathOp('/', a, c, b) }

// Mod computes the remainder of same-typed integers.
func Mod(a, c Value, b *budget.Budget) (Value, error) { return mathOp('%', a, c, b) }

// Neg negates a number with Go's typed overflow rules.
func Neg(a Value, b *budget.Budget) (Value, error) {
	switch a.kind {
	case KindInt, KindUint:
		t := reflect.TypeOf(a.raw)
		return Sub(Wrap(reflect.Zero(t).Interface()), a, b)
	case KindFloat:
		if err := b.ChargeWork(1); err != nil {
			return Value{}, err
		}
		switch a := a.raw.(type) {
		case float64:
			return Wrap(-a), nil
		case float32:
			return Wrap(-a), nil
		}
		r := reflect.New(reflect.TypeOf(a.raw)).Elem()
		r.SetFloat(-a.floating())
		return Wrap(r.Interface()), nil
	default:
		return Value{}, fmt.Errorf("cannot negate %T", a.raw)
	}
}
