package eval

import (
	"fmt"
	"go/constant"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/value"
)

var oneRangeStep = constant.MakeInt64(1)

func (s *Scope) rangeBound(d datum) (*big.Rat, error) {
	c := d.c
	if c == nil {
		if d.v.Kind() == value.KindString {
			c = constant.MakeString(reflect.ValueOf(d.v.Unwrap()).String())
		} else {
			var err error
			c, err = conversionConstant(d.v)
			if err != nil {
				return nil, err
			}
		}
	}
	if c.Kind() == constant.String {
		text := constant.StringVal(c)
		if err := s.state.Budget.ChargeWork(len(text)); err != nil {
			return nil, err
		}
		text = strings.Trim(text, " \t\r\n\v\f")
		if len(text) > 1024 || !encode.IsNumeric(text) {
			return nil, fmt.Errorf("invalid range bound")
		}
		// big.Rat accepts base prefixes and octal integers. Force decimal
		// syntax before parsing, and bound the exponent before SetString.
		i := strings.IndexAny(text, "eE")
		head, tail := text, ""
		if i >= 0 {
			exp, err := strconv.ParseInt(text[i+1:], 10, 32)
			if err != nil || exp < -1024 || exp > 1024 {
				return nil, fmt.Errorf("range exponent is out of bounds")
			}
			head, tail = text[:i], text[i:]
		}
		if !strings.ContainsRune(head, '.') {
			head += ".0"
		}
		if r, ok := new(big.Rat).SetString(head + tail); ok {
			return r, nil
		}
		return nil, fmt.Errorf("invalid range bound")
	}
	switch n := constant.Val(c).(type) {
	case int64:
		return new(big.Rat).SetInt64(n), nil
	case *big.Int:
		return new(big.Rat).SetInt(n), nil
	case *big.Rat:
		return new(big.Rat).Set(n), nil
	case *big.Float:
		if e := n.MantExp(nil); e >= -4096 && e <= 4096 {
			r, _ := n.Rat(nil)
			return r, nil
		}
	}
	return nil, fmt.Errorf("range bound is not a finite usable number")
}

func (s *Scope) makeRange(args []datum) (datum, error) {
	if len(args) < 2 || len(args) > 3 {
		return datum{}, fmt.Errorf("range requires two bounds and an optional step")
	}
	b := s.state.Budget
	if err := s.state.step(); err != nil {
		return datum{}, err
	}
	x, err := s.rangeBound(args[0])
	if err != nil {
		return datum{}, err
	}
	y, err := s.rangeBound(args[1])
	if err != nil {
		return datum{}, err
	}
	step := datum{c: oneRangeStep}
	if len(args) == 3 {
		step = args[2]
	}
	u, err := s.rangeBound(step)
	if err != nil {
		return datum{}, err
	}
	if u.Sign() == 0 {
		return datum{}, fmt.Errorf("range step cannot be zero")
	}
	u.Abs(u)
	span := new(big.Rat).Sub(y, x)
	reverse := span.Sign() < 0
	span.Abs(span)
	span.Quo(span, u)
	q := new(big.Int).Quo(span.Num(), span.Denom())
	if !q.IsInt64() || q.Int64() >= int64(math.MaxInt) {
		return datum{}, &budget.Error{Kind: budget.KindLimit, Resource: "range size"}
	}
	n := int(q.Int64()) + 1
	if reverse {
		u.Neg(u)
	}
	last := new(big.Rat).Mul(u, new(big.Rat).SetInt(q))
	last.Add(last, x)
	if x.IsInt() && u.IsInt() {
		if !x.Num().IsInt64() || !last.Num().IsInt64() {
			return datum{}, fmt.Errorf("integer range overflows int64")
		}
		cur := uint64(x.Num().Int64())
		// The first and last values fit. Modular addition through a 64-bit
		// unsigned intermediate also covers a signed-zero crossing exactly.
		delta := u.Num()
		stride := new(big.Int).Abs(delta).Uint64()
		out, err := collections.Generate(n, b, func(i int) (any, error) {
			if err := b.CheckContext(s.state.Context); err != nil {
				return nil, err
			}
			v := int64(cur)
			if i+1 < n {
				if reverse {
					cur -= stride
				} else {
					cur += stride
				}
			}
			return v, nil
		})
		return data(out), err
	}
	start, _ := x.Float64()
	end, _ := last.Float64()
	if math.IsInf(start, 0) || math.IsInf(end, 0) {
		return datum{}, fmt.Errorf("floating range overflows float64")
	}
	units := 1 + (x.Num().BitLen()+x.Denom().BitLen()+u.Num().BitLen()+u.Denom().BitLen())/64
	out, err := collections.Generate(n, b, func(i int) (any, error) {
		if err := b.CheckContext(s.state.Context); err != nil {
			return nil, err
		}
		if err := b.ChargeWork(units); err != nil {
			return nil, err
		}
		f, _ := x.Float64()
		if i+1 < n {
			x.Add(x, u)
		}
		return f, nil
	})
	return data(out), err
}

func newTruncatedInt(c constant.Value) *big.Int {
	switch n := constant.Val(c).(type) {
	case *big.Rat:
		return new(big.Int).Quo(n.Num(), n.Denom())
	case *big.Float:
		// Only int-width conversions request this. Return a bounded
		// out-of-range sentinel in place of materializing a huge integer.
		if n.MantExp(nil) > 64 {
			return new(big.Int).Lsh(big.NewInt(1), 64)
		}
		i, _ := n.Int(nil)
		return i
	}
	return new(big.Int)
}
