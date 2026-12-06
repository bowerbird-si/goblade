package collections

import (
	"fmt"
	"math"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

func (c *Collection) mapOp(name string, b *budget.Budget, a []any) (any, error) {
	if name == "group_by" {
		sel := arg(a, 0)
		if compound(sel) {
			paths, err := Collect(sel, b)
			if err != nil {
				return nil, err
			}
			return c.group(b, paths.entries, 0, boolArg(a, 1, false))
		}
		return c.group(b, []record{{v: sel}}, 0, boolArg(a, 1, false))
	}
	d, err := build(b, 0)
	if err != nil {
		return nil, err
	}
	var groups map[key]*builder
	if name == "map_to_groups" || name == "map_to_dictionary" {
		groups = map[key]*builder{}
	}
	for _, e := range c.entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		k, v := e.k, e.v
		switch name {
		case "keys":
			err = d.add(k.raw())
		case "values":
			err = d.add(v)
		case "flip":
			switch value.Wrap(v).Kind() {
			case value.KindString, value.KindInt, value.KindUint:
				k, err = chargedKey(v, b)
				if err == nil {
					err = d.put(k, e.k.raw())
				}
			}
		case "map", "transform":
			v, err = call(b, arg(a, 0), v, k.raw())
			if err == nil {
				err = d.put(k, v)
			}
		case "map_spread":
			items, xerr := Collect(v, b)
			if xerr != nil {
				return nil, xerr
			}
			args, xerr := items.arguments(b, 1)
			if xerr != nil {
				return nil, xerr
			}
			args = append(args, k.raw())
			v, err = call(b, arg(a, 0), args...)
			if err == nil {
				err = d.put(k, v)
			}
		case "map_with_keys", "map_to_groups", "map_to_dictionary", "flat_map":
			v, err = call(b, arg(a, 0), v, k.raw())
			if err != nil {
				return nil, err
			}
			if !compound(v) {
				continue
			}
			items, xerr := Collect(v, b)
			if xerr != nil {
				return nil, xerr
			}
			for j, r := range items.entries {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				if groups == nil {
					err = d.keep(r, name == "flat_map")
				} else {
					if j > 0 {
						break
					}
					if err = b.ChargeWork(len(r.k.s)); err != nil {
						return nil, err
					}
					g := groups[r.k]
					if g == nil {
						g, err = build(b, 0)
						if err != nil {
							return nil, err
						}
						if err = d.put(r.k, g.c); err != nil {
							return nil, err
						}
						groups[r.k] = g
					}
					err = g.add(r.v)
				}
				if err != nil {
					return nil, err
				}
			}
		case "pluck":
			v, err = selector(e.v, arg(a, 0), k.raw(), b)
			if err != nil {
				return nil, err
			}
			if arg(a, 1) == nil {
				err = d.add(v)
			} else {
				x, xerr := selector(e.v, a[1], k.raw(), b)
				if xerr != nil {
					return nil, xerr
				}
				k, err = chargedKey(x, b)
				if err == nil {
					err = d.put(k, v)
				}
			}
		case "key_by", "count_by":
			x, xerr := selector(e.v, arg(a, 0), k.raw(), b)
			if xerr != nil {
				return nil, xerr
			}
			k, err = chargedKey(x, b)
			if err != nil {
				return nil, err
			}
			if name == "count_by" {
				n, _ := d.c.get(k)
				v = int64(1)
				if n != nil {
					v = n.(int64) + 1
				}
			}
			err = d.put(k, v)
		case "select":
			keys, xerr := keysArg(arg(a, 0), b)
			if xerr != nil {
				return nil, xerr
			}
			s, xerr := build(b, 0)
			if xerr != nil {
				return nil, xerr
			}
			for _, k := range keys {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				x, ok, xerr := pathGet(v, k.raw(), b)
				if xerr != nil {
					return nil, xerr
				}
				if ok {
					if err = s.put(k, x); err != nil {
						return nil, err
					}
				}
			}
			err = d.put(k, s.c)
		default:
			return nil, fmt.Errorf("unknown mapping operation")
		}
		if err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

func (c *Collection) arguments(b *budget.Budget, extra int) ([]any, error) {
	if extra > math.MaxInt-c.Len() {
		return nil, &budget.Error{Kind: budget.KindLimit, Resource: "callback arguments"}
	}
	n := c.Len() + extra
	if err := b.ChargeWork(n); err != nil {
		return nil, err
	}
	if err := b.ChargeIterations(c.Len()); err != nil {
		return nil, err
	}
	a := make([]any, 0, n)
	for _, e := range c.entries {
		a = append(a, e.v)
	}
	return a, nil
}

func (c *Collection) group(b *budget.Budget, paths []record, depth int, preserve bool) (*Collection, error) {
	if depth >= len(paths) {
		return c, nil
	}
	if err := b.CheckDataDepth(depth + 1); err != nil {
		return nil, err
	}
	if depth >= 1024 {
		return nil, &budget.Error{Kind: budget.KindLimit, Resource: "group depth"}
	}
	d, err := build(b, 0)
	if err != nil {
		return nil, err
	}
	groups := map[key]*builder{}
	for _, r := range c.entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		s, err := selector(r.v, paths[depth].v, r.k.raw(), b)
		if err != nil {
			return nil, err
		}
		add := func(s any) error {
			k, err := chargedKey(s, b)
			if err != nil {
				return err
			}
			g := groups[k]
			if g == nil {
				g, err = build(b, 0)
				if err != nil {
					return err
				}
				if err = d.put(k, g.c); err != nil {
					return err
				}
				groups[k] = g
			}
			if preserve {
				return g.put(r.k, r.v)
			}
			return g.add(r.v)
		}
		if compound(s) {
			items, err := Collect(s, b)
			if err != nil {
				return nil, err
			}
			for _, e := range items.entries {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				if err = add(e.v); err != nil {
					return nil, err
				}
			}
		} else if err = add(s); err != nil {
			return nil, err
		}
	}
	if depth+1 < len(paths) {
		for i, r := range d.c.entries {
			if err = b.ChargeIteration(); err != nil {
				return nil, err
			}
			d.c.entries[i].v, err = r.v.(*Collection).group(b, paths, depth+1, preserve)
			if err != nil {
				return nil, err
			}
		}
	}
	return d.c, nil
}

func (c *Collection) foldOp(name string, b *budget.Budget, a []any) (any, error) {
	switch name {
	case "pipe", "tap":
		x, err := call(b, arg(a, 0), c)
		if name == "tap" && err == nil {
			return c, nil
		}
		return x, err
	case "pipe_through":
		fs, err := Collect(arg(a, 0), b)
		if err != nil {
			return nil, err
		}
		var acc any = c
		for _, f := range fs.entries {
			if err = b.ChargeIteration(); err != nil {
				return nil, err
			}
			acc, err = call(b, f.v, acc)
			if err != nil {
				return nil, err
			}
		}
		return acc, nil
	case "when", "unless", "when_empty", "when_not_empty", "unless_empty", "unless_not_empty":
		condition := arg(a, 0)
		when, otherwise := arg(a, 1), arg(a, 2)
		if name != "when" && name != "unless" {
			condition = (c.Len() == 0) == !strings.HasSuffix(name, "not_empty")
			when, otherwise = arg(a, 0), arg(a, 1)
		} else if f, ok := callback(condition); ok {
			var e error
			condition, e = call(b, f, c)
			if e != nil {
				return nil, e
			}
		}
		f := when
		if truth(condition) == strings.HasPrefix(name, "unless") {
			f = otherwise
		}
		if f == nil {
			return c, nil
		}
		x, e := call(b, f, c, condition)
		if x == nil && e == nil {
			return c, nil
		}
		return x, e
	case "reduce", "reduce_with_keys", "reduce_spread":
		acc := arg(a, 1)
		var stacked *Collection
		if name == "reduce_spread" {
			tail := a
			if len(tail) > 0 {
				tail = tail[1:]
			}
			var e error
			stacked, e = list(b, tail...)
			if e != nil {
				return nil, e
			}
			acc = stacked
		}
		for _, e := range c.entries {
			if err := b.ChargeIteration(); err != nil {
				return nil, err
			}
			var err error
			if name == "reduce_spread" {
				args, e2 := stacked.arguments(b, 2)
				if e2 != nil {
					return nil, e2
				}
				args = append(args, e.v, e.k.raw())
				acc, err = call(b, arg(a, 0), args...)
				if err == nil && compound(acc) {
					stacked, err = Collect(acc, b)
				} else if err == nil {
					err = invalid()
				}
			} else {
				acc, err = call(b, arg(a, 0), acc, e.v, e.k.raw())
			}
			if err != nil {
				return nil, err
			}
		}
		return acc, nil
	case "join", "implode":
		return c.join(name, b, a)
	}
	sel := arg(a, 0)
	total := float64(0)
	intTotal := int64(0)
	integral := true
	count := 0
	var extreme any
	var numbers []any
	type frequency struct {
		key any
		n   int
	}
	var frequencies []frequency
	for _, e := range c.entries {
		if err := b.ChargeIteration(); err != nil {
			return nil, err
		}
		x, err := selector(e.v, sel, e.k.raw(), b)
		if err != nil {
			return nil, err
		}
		if x == nil && name != "sum" {
			continue
		}
		count++
		switch name {
		case "sum", "avg", "average":
			if x == nil {
				continue
			}
			n, ok, err := number(x, true, b)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, invalid()
			}
			total += n
			k, kerr := keyOf(x)
			if kerr != nil || k.str || value.Wrap(x).Kind() == value.KindFloat || (k.n > 0 && intTotal > math.MaxInt64-k.n) || (k.n < 0 && intTotal < math.MinInt64-k.n) {
				integral = false
			} else if integral {
				intTotal += k.n
			}
		case "min", "max":
			if count == 1 {
				extreme = x
				continue
			}
			r, err := cmp(x, extreme, false, b)
			if err != nil {
				return nil, err
			}
			if (name == "min" && r < 0) || (name == "max" && r > 0) {
				extreme = x
			}
		case "median":
			if err = b.ChargeWork(1); err != nil {
				return nil, err
			}
			numbers = append(numbers, x)
		case "mode":
			found := false
			for i := range frequencies {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				ok, err := equal(x, frequencies[i].key, false, b, 0)
				if err != nil {
					return nil, err
				}
				if ok {
					frequencies[i].n++
					found = true
					break
				}
			}
			if !found {
				if err = b.ChargeWork(1); err != nil {
					return nil, err
				}
				frequencies = append(frequencies, frequency{x, 1})
			}
		}
	}
	switch name {
	case "sum":
		if integral {
			return intTotal, nil
		}
		return total, nil
	case "avg", "average":
		if count == 0 {
			return nil, nil
		}
		return total / float64(count), nil
	case "min", "max":
		return extreme, nil
	case "median":
		n := len(numbers)
		if n == 0 {
			return nil, nil
		}
		if err := value.StableSort(numbers, b, func(x, y any) (int, error) { return cmp(x, y, false, b) }); err != nil {
			return nil, err
		}
		if n%2 == 1 {
			return numbers[n/2], nil
		}
		x, xok, err := number(numbers[n/2-1], true, b)
		if err != nil {
			return nil, err
		}
		y, yok, err := number(numbers[n/2], true, b)
		if err != nil {
			return nil, err
		}
		if !xok || !yok {
			return nil, invalid()
		}
		return x/2 + y/2, nil
	case "mode":
		if len(frequencies) == 0 {
			return nil, nil
		}
		best := 0
		for _, f := range frequencies {
			if err := b.ChargeIteration(); err != nil {
				return nil, err
			}
			best = max(best, f.n)
		}
		d, err := build(b, 0)
		if err != nil {
			return nil, err
		}
		for _, f := range frequencies {
			if err = b.ChargeIteration(); err != nil {
				return nil, err
			}
			if f.n == best {
				if err = d.add(f.key); err != nil {
					return nil, err
				}
			}
		}
		return d.c, nil
	}
	return nil, invalid()
}

func (c *Collection) join(name string, b *budget.Budget, a []any) (any, error) {
	if c.Len() == 0 {
		return "", nil
	}
	if name == "join" && c.Len() == 1 {
		return c.entries[0].v, b.ChargeIteration()
	}
	glue, err := text(arg(a, 0), b)
	if err != nil && name != "implode" {
		return nil, err
	}
	last := ""
	var sel any
	if name == "join" {
		last, err = text(arg(a, 1), b)
	} else if len(a) > 1 || value.Wrap(arg(a, 0)).Kind() == value.KindFunc {
		sel = arg(a, 0)
		glue, err = text(arg(a, 1), b)
	}
	if err != nil {
		return nil, err
	}
	if last == "" {
		last = glue
	}
	// Charge the input-sized text table and all exact concatenated bytes before
	// allocating the builder, even when the caller uses only the result length.
	if err = b.ChargeWork(c.Len()); err != nil {
		return nil, err
	}
	if err = b.ChargeIterations(c.Len()); err != nil {
		return nil, err
	}
	parts := make([]string, c.Len())
	size := 0
	add := func(n int) error {
		if n > math.MaxInt-size {
			return &budget.Error{Kind: budget.KindLimit, Resource: "joined string length"}
		}
		if err := b.ChargeWork(n); err != nil {
			return err
		}
		size += n
		return b.CheckOutput(size)
	}
	for i, e := range c.entries {
		x, err := selector(e.v, sel, e.k.raw(), b)
		if err != nil {
			return nil, err
		}
		parts[i], err = text(x, b)
		if err != nil {
			return nil, err
		}
		if err = add(len(parts[i])); err != nil {
			return nil, err
		}
		if i > 0 {
			sep := glue
			if i == c.Len()-1 {
				sep = last
			}
			if err = add(len(sep)); err != nil {
				return nil, err
			}
		}
	}
	var out strings.Builder
	out.Grow(size)
	for i, s := range parts {
		if i > 0 {
			if i == len(parts)-1 {
				out.WriteString(last)
			} else {
				out.WriteString(glue)
			}
		}
		out.WriteString(s)
	}
	return out.String(), nil
}
