package collections

import "github.com/bowerbird-si/goblade/internal/budget"

func (c *Collection) mutate(name string, b *budget.Budget, a []any) (any, *Collection, error) {
	d, err := build(b, 0)
	if err != nil {
		return nil, nil, err
	}
	n := c.Len()
	var result any = d.c
	var removed *builder
	var keys map[key]bool
	var k key
	lo, hi := 0, 0
	var spliceReplacement *Collection
	switch name {
	case "prepend":
		if len(a) > 1 {
			k, err = chargedKey(a[1], b)
			if err == nil {
				err = d.put(k, arg(a, 0))
			}
		} else {
			err = d.add(arg(a, 0))
		}
	case "unshift":
		for _, v := range a {
			if err = b.ChargeIteration(); err != nil {
				break
			}
			if err = d.add(v); err != nil {
				break
			}
		}
	case "put", "offset_set", "offset_unset", "get_or_put", "pull":
		k, err = chargedKey(arg(a, 0), b)
		if err == nil && (name == "get_or_put" || name == "pull") {
			var found bool
			result, found = c.get(k)
			if name == "get_or_put" && found {
				return result, c, nil
			}
			if name == "pull" && !found {
				result, err = fallback(b, arg(a, 1))
			}
		}
	case "forget":
		ks, e := keysArg(arg(a, 0), b)
		if e != nil {
			return nil, nil, e
		}
		keys, err = keySet(ks, b)
	case "pop", "shift":
		count := max(0, min(n, intArg(a, 0, 1)))
		hi = count
		if name == "pop" {
			lo, hi = n-count, n
		}
		if intArg(a, 0, 1) > 1 {
			removed, err = build(b, count)
			result = nil
		} else {
			result = nil
		}
	case "splice":
		lo = offset(n, intArg(a, 0, 0))
		hi = endAt(n, lo, intArg(a, 1, n))
		removed, err = build(b, hi-lo)
		if err == nil {
			spliceReplacement, err = Collect(arg(a, 2), b)
		}
	}
	if err != nil {
		return nil, nil, err
	}
	if name == "pop" && removed != nil {
		for i := hi - 1; i >= lo; i-- {
			if err = b.ChargeIteration(); err != nil {
				return nil, nil, err
			}
			if err = removed.add(c.entries[i].v); err != nil {
				return nil, nil, err
			}
		}
	}
	inserted := false
	for i, e := range c.entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, nil, err
		}
		if err = b.ChargeWork(len(e.k.s)); err != nil {
			return nil, nil, err
		}
		switch name {
		case "prepend":
			if e.k == k && len(a) > 1 {
				continue
			}
		case "offset_unset", "pull":
			if e.k == k {
				continue
			}
		case "forget":
			if keys[e.k] {
				continue
			}
		case "pop", "shift":
			if i >= lo && i < hi {
				if removed == nil {
					result = e.v
				} else if name == "shift" {
					if err = removed.add(e.v); err != nil {
						return nil, nil, err
					}
				}
				continue
			}
		case "splice":
			if i == lo {
				for _, x := range spliceReplacement.entries {
					if err = b.ChargeIteration(); err != nil {
						return nil, nil, err
					}
					if err = d.add(x.v); err != nil {
						return nil, nil, err
					}
				}
				inserted = true
			}
			if i >= lo && i < hi {
				if err = removed.keep(e, true); err != nil {
					return nil, nil, err
				}
				continue
			}
		}
		if err = d.keep(e, name == "unshift" || name == "prepend" && len(a) == 1 || name == "shift" || name == "splice"); err != nil {
			return nil, nil, err
		}
	}
	switch name {
	case "splice":
		if !inserted {
			for _, x := range spliceReplacement.entries {
				if err = b.ChargeIteration(); err != nil {
					return nil, nil, err
				}
				if err = d.add(x.v); err != nil {
					return nil, nil, err
				}
			}
		}
		result = removed.c
	case "pop", "shift":
		if removed != nil {
			result = removed.c
		}
	case "put", "offset_set", "get_or_put":
		if name == "offset_set" && arg(a, 0) == nil {
			err = d.add(arg(a, 1))
		} else {
			v := arg(a, 1)
			if name == "get_or_put" {
				v, err = fallback(b, v)
				result = v
			}
			if err == nil {
				err = d.put(k, v)
			}
		}
		if name == "offset_set" {
			result = nil
		}
	case "offset_unset":
		result = nil
	case "push", "add":
		for _, v := range a {
			if err = b.ChargeIteration(); err != nil {
				break
			}
			if err = d.add(v); err != nil {
				break
			}
		}
	case "prepend":
		return result, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return result, d.c, nil
}
