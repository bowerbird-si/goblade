package eval

import (
	"fmt"
	"go/constant"
	"math"
	"reflect"
	"strconv"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/value"
)

func (s *Scope) probeCall(fn builtin, args []*ast.Expr) (datum, error) {
	r := s.state
	if err := r.step(); err != nil {
		return datum{}, err
	}
	if err := r.Budget.PushDepth(); err != nil {
		return datum{}, err
	}
	defer r.Budget.PopDepth()
	if fn == "empty" && len(args) != 1 || fn == "isset" && len(args) == 0 {
		return datum{}, fmt.Errorf("invalid number of %s arguments", fn)
	}
	for _, e := range args {
		d, err := s.eval(e, true)
		if err != nil {
			return datum{}, err
		}
		if fn == "isset" {
			if d.c == nil && (d.missing || d.v.IsNil()) {
				return data(false), nil
			}
		} else {
			v, err := d.materialize(nil)
			return data(value.IsEmpty(v)), located(exprSpan(e), err)
		}
	}
	return data(true), nil
}

func (s *Scope) builtIn(fn builtin, args []datum) (datum, error) {
	b := s.state.Budget
	switch fn {
	case "__", "trans", "trans_choice":
		if len(args) > 4 {
			return datum{}, typeError("invalid translation argument count")
		}
		var values [4]value.Value
		for i, arg := range args {
			v, err := arg.materialize(nil)
			if err != nil {
				return datum{}, err
			}
			values[i] = v
		}
		if fn == "trans_choice" {
			out, err := s.Translate(values[:len(args)], true)
			return data(out), err
		}
		out, err := s.TranslateValue(values[:len(args)])
		return data(out), err
	case "range":
		return s.makeRange(args)
	case "collect":
		if len(args) == 0 {
			return data(&collections.Collection{}), nil
		}
	case "json", "js":
		if len(args) == 2 {
			f, err := args[1].materialize(reflect.TypeFor[uint32]())
			if err != nil {
				return datum{}, err
			}
			v, err := args[0].materialize(nil)
			if err != nil {
				return datum{}, err
			}
			c, err := conversionConstant(f)
			if err != nil || c.Kind() != constant.Int {
				return datum{}, fmt.Errorf("JSON flags must be an unsigned 32-bit mask")
			}
			mask, ok := constant.Uint64Val(c)
			if !ok || mask > math.MaxUint32 {
				return datum{}, fmt.Errorf("JSON flags must be an unsigned 32-bit mask")
			}
			out, err := value.Encode(v, b, encode.JSONFlags(mask), fn == "js", false)
			return data(out), err
		}
	}
	if len(args) != 1 {
		return datum{}, fmt.Errorf("invalid number of %s arguments", fn)
	}
	switch fn {
	case "int", "float", "string", "bool":
		return s.convert(fn, args[0])
	}
	v, err := args[0].materialize(nil)
	if err != nil {
		return datum{}, err
	}
	switch fn {
	case "len", "count":
		n, err := value.Len(v)
		return data(n), err
	case "collect":
		c, err := collections.Collect(v.Unwrap(), b)
		return data(c), err
	case "e":
		out, err := value.EscapeText(v, b)
		return data(out), err
	case "json", "js":
		out, err := value.Encode(v, b, encode.BladeDefault, fn == "js", false)
		return data(out), err
	default:
		return datum{}, fmt.Errorf("unknown built-in %q", fn)
	}
}

func (s *Scope) convert(fn builtin, d datum) (datum, error) {
	b := s.state.Budget
	switch fn {
	case "string":
		v, err := d.materialize(nil)
		if err != nil {
			return datum{}, err
		}
		t, err := value.Display(v, b)
		return data(t.String), err
	case "bool":
		v, err := d.materialize(nil)
		if err != nil {
			return datum{}, err
		}
		return data(value.IsTruthy(v)), nil
	}
	c := d.c
	if c == nil || c.Kind() == constant.String {
		v, err := d.materialize(nil)
		if err != nil {
			return datum{}, err
		}
		if v.Kind() == value.KindString {
			text := reflect.ValueOf(v.Unwrap()).String()
			if err := b.ChargeWork(len(text)); err != nil {
				return datum{}, err
			}
			if fn == "int" {
				n, err := strconv.ParseInt(text, 10, intType.Bits())
				if err != nil {
					return datum{}, fmt.Errorf("invalid int conversion")
				}
				return data(int(n)), nil
			}
			n, err := strconv.ParseFloat(text, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return datum{}, fmt.Errorf("invalid float conversion")
			}
			return data(n), nil
		}
		c, err = conversionConstant(v)
		if err != nil {
			return datum{}, err
		}
	}
	t := floatType
	if fn == "int" {
		t = intType
		if c.Kind() == constant.Float {
			c = constant.ToInt(constant.Make(newTruncatedInt(c)))
		}
	}
	v, err := fit(c, t)
	return datum{v: v}, err
}

func conversionConstant(v value.Value) (constant.Value, error) {
	r := reflect.ValueOf(v.Unwrap())
	switch v.Kind() {
	case value.KindInt:
		return constant.MakeInt64(r.Int()), nil
	case value.KindUint:
		return constant.MakeUint64(r.Uint()), nil
	case value.KindFloat:
		if f := r.Float(); !math.IsNaN(f) && !math.IsInf(f, 0) {
			return constant.MakeFloat64(f), nil
		}
	}
	return nil, fmt.Errorf("expected a finite number, got %T", v.Unwrap())
}
