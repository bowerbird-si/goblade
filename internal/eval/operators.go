package eval

import (
	"fmt"
	"go/constant"
	"go/token"
	"math"
	"reflect"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

func condition(d datum) (bool, error) {
	if d.c != nil {
		if d.c.Kind() == constant.Bool {
			return constant.BoolVal(d.c), nil
		}
		return false, typeError("condition must be bool")
	}
	if d.v.Kind() == value.KindBool {
		return reflect.ValueOf(d.v.Unwrap()).Bool(), nil
	}
	return false, fmt.Errorf("condition must be bool")
}

func (s *Scope) unary(op string, d datum) (datum, error) {
	if err := s.state.Budget.ChargeWork(1); err != nil {
		return datum{}, err
	}
	switch op {
	case "!":
		y, err := condition(d)
		if d.c != nil && err == nil {
			return datum{c: constant.MakeBool(!y)}, nil
		}
		if err != nil {
			return datum{}, err
		}
		r := reflect.New(reflect.TypeOf(d.v.Unwrap())).Elem()
		r.SetBool(!y)
		return data(r.Interface()), nil
	case "+", "-":
		if d.c != nil {
			if !numeric(d.c.Kind()) {
				return datum{}, typeError("unary %s needs a numeric operand", op)
			}
			if op == "-" {
				d.c = constant.UnaryOp(token.SUB, d.c, 0)
			}
			return d, nil
		}
		switch d.v.Kind() {
		case value.KindInt, value.KindUint, value.KindFloat:
			if op == "+" {
				return datum{v: d.v}, nil
			}
			t := reflect.TypeOf(d.v.Unwrap())
			if d.v.Kind() == value.KindFloat {
				v, err := value.Neg(d.v, s.state.Budget)
				return datum{v: v}, err
			}
			return typedBinary(data(reflect.Zero(t).Interface()), d, "-", s.state.Budget, false)
		}
	}
	return datum{}, fmt.Errorf("operator %s does not accept %T", op, d.v.Unwrap())
}

func binary(a, b datum, op string, m *budget.Budget) (datum, error) {
	if a.c != nil && b.c != nil {
		return constBinary(a.c, b.c, op, m)
	}
	return typedBinary(a, b, op, m, false)
}

func typedBinary(a, b datum, op string, m *budget.Budget, untypedConcat bool) (datum, error) {
	av, err := a.materialize(b.v.DynamicType())
	if err != nil {
		return datum{}, err
	}
	bv, err := b.materialize(a.v.DynamicType())
	if err != nil {
		return datum{}, err
	}

	if op == "==" || op == "!=" {
		ta, tb := av.Type(), bv.Type()
		if ta != nil && tb != nil && ta != tb && ta.Kind() != reflect.Interface && tb.Kind() != reflect.Interface {
			return datum{}, fmt.Errorf("cannot compare %s and %s", ta, tb)
		}
		if ta == nil && tb != nil && !nilable(tb) || tb == nil && ta != nil && !nilable(ta) {
			return datum{}, fmt.Errorf("nil can only be compared to a nil-capable value")
		}
		ok, err := value.Equal(av, bv, m)
		return comparison(ok == (op == "==")), err
	}
	switch op {
	case "<", "<=", ">", ">=":
		n, err := value.Compare(av, bv, m)
		if err != nil {
			return datum{}, err
		}
		switch op {
		case "<":
			return comparison(n < 0), nil
		case "<=":
			return comparison(n <= 0), nil
		case ">":
			return comparison(n > 0), nil
		default:
			return comparison(n >= 0), nil
		}
	}
	if err := checkOverflow(av, bv, op); err != nil {
		return datum{}, err
	}
	var out value.Value
	switch op {
	case "+":
		out, err = value.Add(av, bv, m)
	case "-":
		out, err = value.Sub(av, bv, m)
	case "*":
		out, err = value.Mul(av, bv, m)
	case "/":
		out, err = value.Div(av, bv, m)
	case "%":
		out, err = value.Mod(av, bv, m)
	default:
		return datum{}, fmt.Errorf("unknown operator %q", op)
	}
	if err != nil {
		return datum{}, err
	}
	if out.Kind() == value.KindFloat && math.IsInf(reflect.ValueOf(out.Unwrap()).Float(), 0) &&
		!math.IsInf(reflect.ValueOf(av.Unwrap()).Float(), 0) && !math.IsInf(reflect.ValueOf(bv.Unwrap()).Float(), 0) {
		return datum{}, fmt.Errorf("%T arithmetic overflow", out.Unwrap())
	}
	if untypedConcat {
		return datum{c: constant.MakeString(out.Unwrap().(string))}, nil
	}
	return datum{v: out}, nil
}

func comparison(b bool) datum { return datum{c: constant.MakeBool(b)} }

func checkOverflow(a, b value.Value, op string) error {
	x, y := reflect.ValueOf(a.Unwrap()), reflect.ValueOf(b.Unwrap())
	if !x.IsValid() || !y.IsValid() || x.Type() != y.Type() {
		return nil // the arithmetic primitive diagnoses invalid types
	}
	var overflow bool
	switch a.Kind() {
	case value.KindInt:
		bits := x.Type().Bits()
		hi := int64(1)<<(bits-1) - 1
		lo := -hi - 1
		p, q := x.Int(), y.Int()
		switch op {
		case "+":
			overflow = q > 0 && p > hi-q || q < 0 && p < lo-q
		case "-":
			overflow = q < 0 && p > hi+q || q > 0 && p < lo+q
		case "*":
			switch {
			case p > 0 && q > 0:
				overflow = p > hi/q
			case p > 0 && q < 0:
				overflow = q < lo/p
			case p < 0 && q > 0:
				overflow = p < lo/q
			case p < 0 && q < 0:
				overflow = p < hi/q
			}
		case "/":
			overflow = p == lo && q == -1
		}
	case value.KindUint:
		hi := uint64(1)<<x.Type().Bits() - 1
		p, q := x.Uint(), y.Uint()
		switch op {
		case "+":
			overflow = p > hi-q
		case "-":
			overflow = p < q
		case "*":
			overflow = q != 0 && p > hi/q
		}
	}
	if overflow {
		return fmt.Errorf("%s arithmetic overflow", x.Type())
	}
	return nil
}

func nilable(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Interface, reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return true
	}
	return false
}
