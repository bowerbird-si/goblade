package collections

import (
	"math"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
)

func offset(n, i int) int {
	if i < 0 {
		return max(0, n+i)
	}
	return min(n, i)
}
func endAt(n, start, i int) int {
	if i < 0 {
		return max(start, n+i)
	}
	return start + min(i, n-start)
}

func (c *Collection) shapeOp(name string, b *budget.Budget, a []any) (any, error) {
	n := c.Len()
	switch name {
	case "take", "skip", "slice", "for_page", "take_until", "take_while", "skip_until", "skip_while", "nth":
		lo, hi := 0, n
		k := intArg(a, 0, 0)
		switch name {
		case "take":
			if k < 0 {
				lo = offset(n, k)
			} else {
				hi = min(n, k)
			}
		case "skip":
			lo = offset(n, k)
		case "slice":
			lo = offset(n, k)
			hi = endAt(n, lo, intArg(a, 1, n))
		case "for_page":
			page, size := max(1, k), intArg(a, 1, 15)
			if size <= 0 || page-1 > n/size {
				return &Collection{}, nil
			}
			lo = min(n, (page-1)*size)
			hi = endAt(n, lo, size)
		case "nth":
			if k <= 0 {
				return nil, invalid()
			}
			d, err := build(b, 0)
			if err != nil {
				return nil, err
			}
			for i := offset(n, max(0, intArg(a, 1, 0))); i < n; {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				if err = d.add(c.entries[i].v); err != nil {
					return nil, err
				}
				if k >= n-i {
					break
				}
				i += k
			}
			return d.c, nil
		default:
			i := 0
			for i < n {
				if err := b.ChargeIteration(); err != nil {
					return nil, err
				}
				ok, err := predicate(name, a, c.entries[i], b)
				if err != nil {
					return nil, err
				}
				if ok == strings.HasSuffix(name, "until") {
					break
				}
				i++
			}
			if strings.HasPrefix(name, "take") {
				hi = i
			} else {
				lo = i
			}
		}
		return c.copy(b, c.entries[lo:hi], false)
	case "chunk", "split", "split_in", "sliding", "chunk_while", "chunk_by":
		return c.windows(name, b, a)
	case "flatten", "collapse", "collapse_with_keys", "dot":
		d, err := build(b, 0)
		if err != nil {
			return nil, err
		}
		depth := math.MaxInt
		if name == "flatten" {
			depth = max(0, intArg(a, 0, math.MaxInt))
		}
		prefix := ""
		if name == "dot" {
			prefix, err = text(arg(a, 0), b)
			if err != nil {
				return nil, err
			}
		}
		if err = c.flattenInto(name, b, d, depth, 0, prefix); err != nil {
			return nil, err
		}
		return d.c, nil
	case "undot":
		x := &Collection{}
		for _, e := range c.entries {
			if err := b.ChargeIteration(); err != nil {
				return nil, err
			}
			var err error
			x, err = pathEdit(x, e.k.text(), e.v, false, b, 0)
			if err != nil {
				return nil, err
			}
		}
		return x, nil
	case "multiply":
		m := intArg(a, 0, 0)
		if m <= 0 || n == 0 {
			return &Collection{}, nil
		}
		if m > math.MaxInt/n {
			return nil, limitFor("multiplied collection size")
		}
		count := n * m
		if err := b.ChargeIterations(count); err != nil {
			return nil, err
		}
		d, err := build(b, count)
		if err != nil {
			return nil, err
		}
		for i := 0; i < m; i++ {
			for _, e := range c.entries {
				if err = d.add(e.v); err != nil {
					return nil, err
				}
			}
		}
		return d.c, nil
	case "pad":
		want := intArg(a, 0, n)
		left := want < 0
		if want == math.MinInt {
			return nil, limitFor("padded collection size")
		}
		if left {
			want = -want
		}
		if want <= n {
			return c, nil
		}
		if err := b.ChargeIterations(want); err != nil {
			return nil, err
		}
		d, err := build(b, want)
		if err != nil {
			return nil, err
		}
		pad := func() error {
			for i := n; i < want; i++ {
				if err := d.add(arg(a, 1)); err != nil {
					return err
				}
			}
			return nil
		}
		if left {
			if err = pad(); err != nil {
				return nil, err
			}
		}
		for _, e := range c.entries {
			if err = d.keep(e, true); err != nil {
				return nil, err
			}
		}
		if !left {
			if err = pad(); err != nil {
				return nil, err
			}
		}
		return d.c, nil
	case "zip", "cross_join":
		return c.product(name, b, a)
	case "combine":
		r, err := Collect(arg(a, 0), b)
		if err != nil {
			return nil, err
		}
		if r.Len() != n {
			return nil, &Error{"ValueError"}
		}
		d, err := build(b, n)
		if err != nil {
			return nil, err
		}
		for i, e := range c.entries {
			if err = b.ChargeIteration(); err != nil {
				return nil, err
			}
			k, err := chargedKey(e.v, b)
			if err != nil {
				return nil, err
			}
			if err = d.put(k, r.entries[i].v); err != nil {
				return nil, err
			}
		}
		return d.c, nil
	}
	r, err := Collect(arg(a, 0), b)
	if err != nil {
		return nil, err
	}
	return c.merge(name, r, b, 0)
}

func (c *Collection) merge(name string, r *Collection, b *budget.Budget, depth int) (*Collection, error) {
	if err := depthCheck(b, depth); err != nil {
		return nil, err
	}
	d, err := build(b, 0)
	if err != nil {
		return nil, err
	}
	for _, e := range c.entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		if err = d.keep(e, name == "merge" || name == "merge_recursive"); err != nil {
			return nil, err
		}
	}
	for _, e := range r.entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		if err = b.ChargeWork(len(e.k.s)); err != nil {
			return nil, err
		}
		old, exists := d.c.get(e.k)
		if name == "union" && exists {
			continue
		}
		if name == "concat" {
			err = d.add(e.v)
		} else {
			if exists && (name == "merge_recursive" && e.k.str || name == "replace_recursive" && compound(old) && compound(e.v)) {
				x, err := Collect(old, b)
				if err != nil {
					return nil, err
				}
				y, err := Collect(e.v, b)
				if err != nil {
					return nil, err
				}
				e.v, err = x.merge(name, y, b, depth+1)
				if err != nil {
					return nil, err
				}
			}
			err = d.keep(e, name == "merge" || name == "merge_recursive")
		}
		if err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

func (c *Collection) windows(name string, b *budget.Budget, a []any) (*Collection, error) {
	d, err := build(b, 0)
	if err != nil {
		return nil, err
	}
	n := c.Len()
	switch name {
	case "chunk_while", "chunk_by":
		var current *builder
		var previous any
		for i, e := range c.entries {
			if err = b.ChargeIteration(); err != nil {
				return nil, err
			}
			fresh := current == nil
			if name == "chunk_by" {
				k, err := selector(e.v, arg(a, 0), e.k.raw(), b)
				if err != nil {
					return nil, err
				}
				if i > 0 {
					same, err := equal(previous, k, true, b, 0)
					if err != nil {
						return nil, err
					}
					fresh = !same
				}
				previous = k
			} else if current != nil {
				ok, err := call(b, arg(a, 0), e.v, e.k.raw(), current.c)
				if err != nil {
					return nil, err
				}
				fresh = !truth(ok)
			}
			if fresh {
				if current != nil {
					if err = d.add(current.c); err != nil {
						return nil, err
					}
				}
				current, err = build(b, 0)
				if err != nil {
					return nil, err
				}
			}
			if err = current.put(e.k, e.v); err != nil {
				return nil, err
			}
		}
		if current != nil {
			if err = d.add(current.c); err != nil {
				return nil, err
			}
		}
		return d.c, nil
	}
	size, step := intArg(a, 0, 2), 1
	preserve := true
	switch name {
	case "chunk":
		if size <= 0 {
			return d.c, nil
		}
		step = size
		preserve = boolArg(a, 1, true)
	case "sliding":
		step = intArg(a, 1, 1)
		if size <= 0 || step <= 0 {
			return nil, invalid()
		}
	case "split", "split_in":
		if size <= 0 {
			return nil, invalid()
		}
		if n == 0 {
			return d.c, nil
		}
		ways := min(size, n)
		base, extra := n/ways, n%ways
		for i, pos := 0, 0; pos < n; i++ {
			k := base
			if name == "split_in" {
				if extra > 0 {
					k++
				}
			} else if i < extra {
				k++
			}
			end := endAt(n, pos, k)
			sub, err := c.copy(b, c.entries[pos:end], false)
			if err != nil {
				return nil, err
			}
			if err = d.add(sub); err != nil {
				return nil, err
			}
			pos = end
		}
		return d.c, nil
	}
	for i := 0; i < n; {
		left := n - i
		if name == "sliding" && left < size {
			break
		}
		window := c.entries[i : i+min(left, size)]
		var sub *Collection
		if preserve {
			sub, err = c.copy(b, window, false)
		} else {
			row, e := build(b, len(window))
			if e != nil {
				return nil, e
			}
			for _, item := range window {
				if e = b.ChargeIteration(); e != nil {
					return nil, e
				}
				if e = row.add(item.v); e != nil {
					return nil, e
				}
			}
			sub = row.c
		}
		if err != nil {
			return nil, err
		}
		if err = d.add(sub); err != nil {
			return nil, err
		}
		if step >= left {
			break
		}
		i += step
	}
	return d.c, nil
}

func joinPath(b *budget.Budget, left, right string, addDot bool) (string, error) {
	n := len(left)
	if addDot {
		if n == math.MaxInt {
			return "", limitFor("path length")
		}
		n++
	}
	if len(right) > math.MaxInt-n {
		return "", limitFor("path length")
	}
	if err := b.ChargeWork(n + len(right)); err != nil {
		return "", err
	}
	if addDot {
		return left + "." + right, nil
	}
	return left + right, nil
}

func (c *Collection) flattenInto(name string, b *budget.Budget, d *builder, limit, depth int, prefix string) error {
	if err := depthCheck(b, depth); err != nil {
		return err
	}
	for _, e := range c.entries {
		if err := b.ChargeIteration(); err != nil {
			return err
		}
		var err error
		switch name {
		case "dot":
			k, err := joinPath(b, prefix, e.k.text(), false)
			if err != nil {
				return err
			}
			if compound(e.v) {
				x, err := Collect(e.v, b)
				if err != nil {
					return err
				}
				if x.Len() > 0 {
					p, err := joinPath(b, k, "", true)
					if err != nil {
						return err
					}
					if err = x.flattenInto(name, b, d, limit, depth+1, p); err != nil {
						return err
					}
					continue
				}
			}
			ck, err := chargedKey(k, b)
			if err != nil {
				return err
			}
			if err = d.put(ck, e.v); err != nil {
				return err
			}
		case "collapse", "collapse_with_keys":
			if !compound(e.v) {
				continue
			}
			x, err := Collect(e.v, b)
			if err != nil {
				return err
			}
			for _, r := range x.entries {
				if err = b.ChargeIteration(); err != nil {
					return err
				}
				if err = d.keep(r, name == "collapse"); err != nil {
					return err
				}
			}
		case "flatten":
			if compound(e.v) && limit != 0 {
				x, err := Collect(e.v, b)
				if err != nil {
					return err
				}
				if err = x.flattenInto(name, b, d, max(0, limit-1), depth+1, ""); err != nil {
					return err
				}
			} else if err = d.add(e.v); err != nil {
				return err
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *Collection) product(name string, b *budget.Budget, a []any) (*Collection, error) {
	if err := b.ChargeWork(len(a)); err != nil {
		return nil, err
	}
	if err := b.ChargeIterations(len(a)); err != nil {
		return nil, err
	}
	if len(a) == math.MaxInt {
		return nil, limitFor("product width")
	}
	lists := make([]*Collection, 1, len(a)+1)
	lists[0] = c
	n := c.Len()
	for _, x := range a {
		y, err := Collect(x, b)
		if err != nil {
			return nil, err
		}
		lists = append(lists, y)
		if name == "zip" {
			n = max(n, y.Len())
		}
	}
	if name == "cross_join" {
		for _, r := range lists {
			if r.Len() == 0 {
				return &Collection{}, nil
			}
		}
		for _, r := range lists[1:] {
			if r.Len() > math.MaxInt/n {
				return nil, limitFor("Cartesian product size")
			}
			n *= r.Len()
		}
	}
	if n == 0 {
		return &Collection{}, nil
	}
	if len(lists) >= math.MaxInt/n {
		return nil, limitFor("collection product size")
	}
	slots := n * (1 + len(lists))
	if err := b.ChargeWork(slots); err != nil {
		return nil, err
	}
	if err := b.ChargeIterations(slots); err != nil {
		return nil, err
	}
	if err := b.CheckExpansion(slots); err != nil {
		return nil, err
	}
	d, err := build(b, n)
	if err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		row, err := build(b, len(lists))
		if err != nil {
			return nil, err
		}
		if name == "zip" {
			for _, r := range lists {
				var x any
				if i < r.Len() {
					x = r.entries[i].v
				}
				if err = row.add(x); err != nil {
					return nil, err
				}
			}
		} else {
			j, div := i, n
			for _, r := range lists {
				div /= r.Len()
				x := r.entries[j/div].v
				j %= div
				if err = row.add(x); err != nil {
					return nil, err
				}
			}
		}
		if err = d.add(row.c); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}
