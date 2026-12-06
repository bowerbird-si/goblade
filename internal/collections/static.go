package collections

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

// Static applies a Collection constructor or other static helper.
func Static(name string, b *budget.Budget, args ...any) (any, error) {
	if err := b.ChargeWork(len(name)); err != nil {
		return nil, err
	}
	switch normalize(name) {
	case "make", "collect", "wrap":
		return Collect(arg(args, 0), b)
	case "empty":
		return &Collection{}, nil
	case "unwrap":
		return arg(args, 0), nil
	case "times":
		n := max(0, intArg(args, 0, 0))
		if err := b.ChargeIterations(n); err != nil {
			return nil, err
		}
		d, err := build(b, n)
		if err != nil {
			return nil, err
		}
		for i := 0; i < n; i++ {
			if err := b.CheckCancellation(); err != nil {
				return nil, err
			}
			var x any = int64(i) + 1
			if arg(args, 1) != nil {
				x, err = call(b, args[1], x)
				if err != nil {
					return nil, err
				}
			}
			if err = d.add(x); err != nil {
				return nil, err
			}
		}
		return d.c, nil
	case "range":
		return rangeOp(b, args)
	case "from_json":
		s, err := text(arg(args, 0), b)
		if err != nil {
			return nil, err
		}
		x, err := DecodeJSON(s, b)
		if err != nil {
			return nil, err
		}
		return Collect(x, b)
	default:
		return nil, fmt.Errorf("unknown Collection static operation %q", name)
	}
}

func rangeOp(b *budget.Budget, a []any) (any, error) {
	if len(a) < 2 {
		return nil, invalid()
	}
	for _, x := range a {
		if s, ok := x.(string); ok {
			if err := b.ChargeWork(len(s)); err != nil {
				return nil, err
			}
		}
	}
	start, end := arg(a, 0), arg(a, 1)
	step := arg(a, 2)
	if step == nil {
		step = int64(1)
	}
	s, se := keyOf(start)
	e, ee := keyOf(end)
	k, ke := keyOf(step)
	if se == nil && ee == nil && ke == nil && !s.str && !e.str && !k.str &&
		value.Wrap(start).Kind() != value.KindFloat && value.Wrap(end).Kind() != value.KindFloat && value.Wrap(step).Kind() != value.KindFloat {
		if k.n == 0 {
			return nil, invalid()
		}
		reverse := s.n > e.n
		diff := uint64(e.n) - uint64(s.n)
		if reverse {
			diff = uint64(s.n) - uint64(e.n)
		}
		skip := uint64(k.n)
		if k.n < 0 {
			skip = 0 - skip
		}
		count := diff / skip
		if count >= math.MaxInt {
			return nil, limitFor("range size")
		}
		n := int(count) + 1
		if err := b.ChargeIterations(n); err != nil {
			return nil, err
		}
		d, err := build(b, n)
		if err != nil {
			return nil, err
		}
		cur := uint64(s.n)
		for i := 0; i < n; i++ {
			if err = d.add(int64(cur)); err != nil {
				return nil, err
			}
			if i+1 < n {
				if reverse {
					cur -= skip
				} else {
					cur += skip
				}
			}
		}
		return d.c, nil
	}
	x, ok, err := number(start, true, b)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, invalid()
	}
	y, ok, err := number(end, true, b)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, invalid()
	}
	u, ok, err := number(step, true, b)
	if err != nil {
		return nil, err
	}
	if !ok || u == 0 || math.IsInf(u, 0) {
		return nil, invalid()
	}
	u = math.Abs(u)
	card := math.Floor(math.Abs(y-x) / u)
	if math.IsNaN(card) || card >= float64(math.MaxInt) {
		return nil, limitFor("range size")
	}
	n := int(card) + 1
	if err = b.ChargeIterations(n); err != nil {
		return nil, err
	}
	d, err := build(b, n)
	if err != nil {
		return nil, err
	}
	if x > y {
		u = -u
	}
	for i := 0; i < n; i++ {
		if err = d.add(x + float64(i)*u); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

// DecodeJSON parses ordered JSON without normalizing object member order.
// It is used by fromJson and by the conformance adapter.
func DecodeJSON(s string, b *budget.Budget) (any, error) {
	if err := b.ChargeWork(len(s)); err != nil {
		return nil, err
	}
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	x, err := decodeToken(d, b, 0)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing JSON data")
	}
	return x, nil
}

func decodeToken(d *json.Decoder, b *budget.Budget, depth int) (any, error) {
	if err := depthCheck(b, depth); err != nil {
		return nil, err
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t := t.(type) {
	case json.Number:
		if i, e := t.Int64(); e == nil {
			return i, nil
		}
		return t.Float64()
	case json.Delim:
		if t != '[' && t != '{' {
			return nil, fmt.Errorf("unexpected JSON token")
		}
		obj := t == '{'
		build, err := build(b, 0)
		if err != nil {
			return nil, err
		}
		for d.More() {
			if err = b.ChargeIteration(); err != nil {
				return nil, err
			}
			var k key
			if obj {
				name, e := d.Token()
				if e != nil {
					return nil, e
				}
				s, ok := name.(string)
				if !ok {
					return nil, fmt.Errorf("JSON object name is not a string")
				}
				k, err = chargedKey(s, b)
				if err != nil {
					return nil, err
				}
			}
			v, e := decodeToken(d, b, depth+1)
			if e != nil {
				return nil, e
			}
			if obj {
				err = build.put(k, v)
			} else {
				err = build.add(v)
			}
			if err != nil {
				return nil, err
			}
		}
		end, err := d.Token()
		if err != nil {
			return nil, err
		}
		if (obj && end != json.Delim('}')) || (!obj && end != json.Delim(']')) {
			return nil, fmt.Errorf("invalid JSON closing token")
		}
		return build.c, nil
	default:
		return t, nil
	}
}
