package collections

import (
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

func (c *Collection) orderOp(name string, b *budget.Budget, a []any) (any, error) {
	switch name {
	case "reverse", "rev":
		d, err := build(b, c.Len())
		if err != nil {
			return nil, err
		}
		for i := c.Len() - 1; i >= 0; i-- {
			if err = b.ChargeIteration(); err != nil {
				return nil, err
			}
			if err = d.keep(c.entries[i], false); err != nil {
				return nil, err
			}
		}
		return d.c, nil
	case "unique", "unique_strict", "duplicates", "duplicates_strict":
		d, err := build(b, 0)
		if err != nil {
			return nil, err
		}
		var seen []any
		dups := strings.HasPrefix(name, "duplicates")
		for _, e := range c.entries {
			if err = b.ChargeIteration(); err != nil {
				return nil, err
			}
			x, err := selector(e.v, arg(a, 0), e.k.raw(), b)
			if err != nil {
				return nil, err
			}
			found := false
			for _, prev := range seen {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				found, err = equal(x, prev, strings.HasSuffix(name, "strict") || boolArg(a, 1, false), b, 0)
				if err != nil {
					return nil, err
				}
				if found {
					break
				}
			}
			if !found {
				if err = b.ChargeWork(1); err != nil {
					return nil, err
				}
				seen = append(seen, x)
			}
			if found == dups {
				v := e.v
				if dups {
					v = x
				}
				if err = d.put(e.k, v); err != nil {
					return nil, err
				}
			}
		}
		return d.c, nil
	case "only", "except":
		if arg(a, 0) == nil {
			return c, nil
		}
		keys, err := keysArg(arg(a, 0), b)
		if err != nil {
			return nil, err
		}
		set, err := keySet(keys, b)
		if err != nil {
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
			if err = b.ChargeWork(len(e.k.s)); err != nil {
				return nil, err
			}
			if set[e.k] == (name == "only") {
				if err = d.put(e.k, e.v); err != nil {
					return nil, err
				}
			}
		}
		return d.c, nil
	case "only_values", "except_values":
		items, err := Collect(arg(a, 0), b)
		if err != nil {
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
			match := false
			for _, r := range items.entries {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				match, err = equal(e.v, r.v, true, b, 0)
				if err != nil {
					return nil, err
				}
				if match {
					break
				}
			}
			if match == (name == "only_values") {
				if err = d.put(e.k, e.v); err != nil {
					return nil, err
				}
			}
		}
		return d.c, nil
	}
	if strings.HasPrefix(name, "sort") {
		return c.sortOp(name, b, a)
	}
	r, err := Collect(arg(a, 0), b)
	if err != nil {
		return nil, err
	}
	d, err := build(b, 0)
	if err != nil {
		return nil, err
	}
	intersection := strings.HasPrefix(name, "intersect")
	keysOnly := name == "diff_keys" || name == "intersect_by_keys" || name == "diff_keys_using"
	withKeys := keysOnly || strings.Contains(name, "assoc")
	using := strings.HasSuffix(name, "using")
	for _, e := range c.entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		found := false
		if withKeys && !using {
			if err = b.ChargeWork(len(e.k.s)); err != nil {
				return nil, err
			}
			var v any
			v, found = r.get(e.k)
			if found && !keysOnly {
				found, err = textEqual(e.v, v, b)
				if err != nil {
					return nil, err
				}
			}
		} else {
			for _, o := range r.entries {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				if withKeys {
					n, err := compareCallback(arg(a, 1), e.k.raw(), o.k.raw(), b)
					if err != nil {
						return nil, err
					}
					if n != 0 {
						continue
					}
				}
				if keysOnly {
					found = true
					break
				}
				if using && !withKeys {
					n, err := compareCallback(arg(a, 1), e.v, o.v, b)
					if err != nil {
						return nil, err
					}
					found = n == 0
				} else {
					found, err = textEqual(e.v, o.v, b)
					if err != nil {
						return nil, err
					}
				}
				if found {
					break
				}
			}
		}
		if found == intersection {
			if err = d.put(e.k, e.v); err != nil {
				return nil, err
			}
		}
	}
	return d.c, nil
}

func keySet(ks []key, b *budget.Budget) (map[key]bool, error) {
	if err := b.ChargeWork(len(ks)); err != nil {
		return nil, err
	}
	set := make(map[key]bool, len(ks))
	for _, k := range ks {
		if err := b.ChargeWork(len(k.s)); err != nil {
			return nil, err
		}
		set[k] = true
	}
	return set, nil
}

func textEqual(x, y any, b *budget.Budget) (bool, error) {
	if compound(x) || compound(y) {
		return equal(x, y, false, b, 0)
	}
	a, err := text(x, b)
	if err != nil {
		return false, err
	}
	c, err := text(y, b)
	if err != nil {
		return false, err
	}
	if err = b.ChargeWork(min(len(a), len(c))); err != nil {
		return false, err
	}
	return a == c, nil
}

func compareCallback(f, x, y any, b *budget.Budget) (int, error) {
	r, err := call(b, f, x, y)
	if err != nil {
		return 0, err
	}
	n, ok, err := number(r, false, b)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, invalid()
	}
	if n < 0 {
		return -1, nil
	}
	if n > 0 {
		return 1, nil
	}
	return 0, nil
}

func (c *Collection) sortOp(name string, b *budget.Budget, a []any) (*Collection, error) {
	type criterion struct {
		sel  any
		desc bool
	}
	var criteria []criterion
	custom := false
	keys := strings.HasPrefix(name, "sort_keys")
	desc := strings.HasSuffix(name, "desc")
	sel := arg(a, 0)
	if _, ok := callback(sel); ok && (name == "sort" || name == "sort_keys_using") {
		custom = true
	}
	switch name {
	case "sort_by", "sort_by_desc":
		if compound(sel) {
			spec, err := Collect(sel, b)
			if err != nil {
				return nil, err
			}
			for _, e := range spec.entries {
				if err = b.ChargeIteration(); err != nil {
					return nil, err
				}
				s := criterion{sel: e.v, desc: desc}
				if compound(e.v) {
					p, err := Collect(e.v, b)
					if err != nil {
						return nil, err
					}
					if p.Len() == 0 {
						return nil, invalid()
					}
					s.sel = p.entries[0].v
					if p.Len() > 1 {
						s.desc = p.entries[1].v == "desc"
					}
				}
				if err = b.ChargeWork(1); err != nil {
					return nil, err
				}
				criteria = append(criteria, s)
			}
		} else {
			criteria = []criterion{{sel: sel, desc: desc}}
		}
	default:
		criteria = []criterion{{desc: desc}}
	}
	type row struct {
		e       record
		primary any
		others  []any
	}
	if err := b.ChargeWork(c.Len()); err != nil {
		return nil, err
	}
	if err := b.ChargeIterations(c.Len()); err != nil {
		return nil, err
	}
	rows := make([]row, c.Len())
	for i, e := range c.entries {
		r := row{e: e}
		if keys {
			r.primary = e.k.raw()
		} else if custom {
			r.primary = e.v
		} else {
			if err := b.ChargeWork(len(criteria)); err != nil {
				return nil, err
			}
			if len(criteria) > 1 {
				r.others = make([]any, len(criteria)-1)
			}
			for j, s := range criteria {
				x, err := selector(e.v, s.sel, e.k.raw(), b)
				if err != nil {
					return nil, err
				}
				if j == 0 {
					r.primary = x
				} else {
					r.others[j-1] = x
				}
			}
		}
		rows[i] = r
	}
	err := value.StableSort(rows, b, func(x, y row) (int, error) {
		if custom {
			return compareCallback(sel, x.primary, y.primary, b)
		}
		for j, s := range criteria {
			if err := b.ChargeWork(1); err != nil {
				return 0, err
			}
			l, r := x.primary, y.primary
			if j > 0 {
				l, r = x.others[j-1], y.others[j-1]
			}
			n, err := cmp(l, r, false, b)
			if err != nil {
				return 0, err
			}
			if n != 0 {
				if s.desc {
					return -n, nil
				}
				return n, nil
			}
		}
		return 0, nil
	})
	if err != nil {
		return nil, err
	}
	d, err := build(b, len(rows))
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		if err = d.put(r.e.k, r.e.v); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

func (c *Collection) sortedRecursive(b *budget.Budget, desc bool, depth int) (any, error) {
	if err := depthCheck(b, depth); err != nil {
		return nil, err
	}
	if c.Len() == 0 {
		return c, nil
	}
	list, err := c.IsList(b)
	if err != nil {
		return nil, err
	}
	mode := "sort_keys"
	if list {
		mode = "sort"
	}
	if desc {
		mode += "_desc"
	}
	sorted, err := c.sortOp(mode, b, nil)
	if err != nil {
		return nil, err
	}
	d, err := build(b, sorted.Len())
	if err != nil {
		return nil, err
	}
	for _, e := range sorted.entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		if compound(e.v) {
			x, err := Collect(e.v, b)
			if err != nil {
				return nil, err
			}
			e.v, err = x.sortedRecursive(b, desc, depth+1)
			if err != nil {
				return nil, err
			}
		}
		if err = d.keep(e, list); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

func depthCheck(b *budget.Budget, d int) error {
	if d > 1024 {
		return &budget.Error{Kind: budget.KindLimit, Resource: "collection data depth"}
	}
	return b.CheckDataDepth(d)
}

func limitFor(what string) error { return &budget.Error{Kind: budget.KindLimit, Resource: what} }
