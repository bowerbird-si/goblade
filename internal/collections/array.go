package collections

import (
	"fmt"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/value"
)

func arrayOp(c *Collection, name string, b *budget.Budget, a []any) (Result, bool, error) {
	done := func(x any, e error) (Result, bool, error) { return Result{Value: x}, true, e }
	switch name {
	case "get", "array", "boolean", "float", "integer", "string", "exists":
		var x any
		var ok bool
		var err error
		if name == "exists" {
			_, ok, err = value.GetIndex(value.Wrap(c), value.Wrap(arg(a, 0)), b)
			return done(ok, err)
		}
		x, ok, err = pathGet(c, arg(a, 0), b)
		if err != nil {
			return done(nil, err)
		}
		if !ok {
			x, err = fallback(b, arg(a, 1))
			if err != nil {
				return done(nil, err)
			}
		}
		v := value.Wrap(x)
		switch name {
		case "array":
			ok = compound(x)
		case "boolean":
			ok = v.Kind() == value.KindBool
		case "float":
			ok = v.Kind() == value.KindFloat
		case "integer":
			ok = v.Kind() == value.KindInt || v.Kind() == value.KindUint
		case "string":
			ok = v.Kind() == value.KindString
		default:
			ok = true
		}
		if !ok {
			return done(nil, invalid())
		}
		return done(x, nil)
	case "has", "has_all", "has_any":
		keys, err := keysArg(arg(a, 0), b)
		if err != nil {
			return done(nil, err)
		}
		anyKey := name == "has_any"
		for _, k := range keys {
			if err = b.ChargeIteration(); err != nil {
				return done(nil, err)
			}
			_, ok, err := pathGet(c, k.raw(), b)
			if err != nil {
				return done(nil, err)
			}
			if ok == anyKey {
				return done(anyKey, nil)
			}
		}
		return done(!anyKey && len(keys) > 0, nil)
	case "is_list", "is_assoc":
		v, err := c.IsList(b)
		if name == "is_assoc" {
			v = !v
		}
		return done(v, err)
	case "divide":
		k, err := c.mapOp("keys", b, nil)
		if err != nil {
			return done(nil, err)
		}
		v, err := c.mapOp("values", b, nil)
		if err != nil {
			return done(nil, err)
		}
		x, err := list(b, k, v)
		return done(x, err)
	case "prepend_keys_with":
		p, err := text(arg(a, 0), b)
		if err != nil {
			return done(nil, err)
		}
		d, err := build(b, c.Len())
		if err != nil {
			return done(nil, err)
		}
		for _, e := range c.entries {
			if err = b.ChargeIteration(); err != nil {
				return done(nil, err)
			}
			s, err := joinPath(b, p, e.k.text(), false)
			if err != nil {
				return done(nil, err)
			}
			k, err := chargedKey(s, b)
			if err != nil {
				return done(nil, err)
			}
			if err = d.put(k, e.v); err != nil {
				return done(nil, err)
			}
		}
		return done(d.c, nil)
	case "sort", "sort_desc":
		mode := "sort_by"
		if name == "sort_desc" {
			mode = "sort_by_desc"
		}
		x, e := c.sortOp(mode, b, a)
		return done(x, e)
	case "sort_recursive", "sort_recursive_desc":
		x, e := c.sortedRecursive(b, name == "sort_recursive_desc", 0)
		return done(x, e)
	case "add", "set", "forget", "except", "pull", "push":
		x := c
		path := arg(a, 0)
		if name == "forget" || name == "except" {
			paths, err := keysArg(path, b)
			if err != nil {
				return done(nil, err)
			}
			for _, p := range paths {
				if err = b.ChargeIteration(); err != nil {
					return done(nil, err)
				}
				x, err = pathEdit(x, p.text(), nil, true, b, 0)
				if err != nil {
					return done(nil, err)
				}
			}
			if name == "forget" {
				return Result{Value: nil, Receiver: x}, true, nil
			}
			return done(x, nil)
		}
		existing, present, err := pathGet(c, path, b)
		if err != nil && path != nil {
			return done(nil, err)
		}
		t, err := text(path, b)
		if err != nil {
			return done(nil, err)
		}
		v := arg(a, 1)
		switch name {
		case "add":
			if present && existing != nil {
				return done(c, nil)
			}
		case "pull":
			if !present {
				existing, err = fallback(b, v)
				if err != nil {
					return done(nil, err)
				}
			}
		case "push":
			if len(a) == 0 {
				return done(nil, invalid())
			}
			if path == nil {
				_, out, err := c.mutate("push", b, a[1:])
				return Result{Receiver: out}, true, err
			}
			prior, err := Collect(existing, b)
			if err != nil {
				return done(nil, err)
			}
			_, out, err := prior.mutate("push", b, a[1:])
			if err != nil {
				return done(nil, err)
			}
			v = out
		case "set":
			if path == nil {
				out, err := Collect(v, b)
				return Result{Value: out, Receiver: out}, true, err
			}
		}
		out, err := pathEdit(x, t, v, name == "pull", b, 0)
		switch name {
		case "pull":
			return Result{Value: existing, Receiver: out}, true, err
		case "push", "set":
			return Result{Value: out, Receiver: out}, true, err
		default:
			return done(out, err)
		}
	case "where_not_null":
		d, err := build(b, 0)
		if err != nil {
			return done(nil, err)
		}
		for _, e := range c.entries {
			if err = b.ChargeIteration(); err != nil {
				return done(nil, err)
			}
			if !value.Wrap(e.v).IsNil() {
				if err = d.put(e.k, e.v); err != nil {
					return done(nil, err)
				}
			}
		}
		return done(d.c, nil)
	case "to_css_classes", "to_css_styles":
		x, e := c.css(name, b)
		return done(x, e)
	case "query":
		var q strings.Builder
		err := c.query("", b, &q, 0)
		if err != nil {
			return done(nil, err)
		}
		return done(q.String(), nil)
	}
	return Result{}, false, nil
}

func pathEdit(c *Collection, path string, v any, remove bool, b *budget.Budget, depth int) (*Collection, error) {
	if err := depthCheck(b, depth); err != nil {
		return nil, err
	}
	k, err := chargedKey(path, b)
	if err != nil {
		return nil, err
	}
	part, rest, more := strings.Cut(path, ".")
	// Arr's removal gives precedence to an already present literal dotted key.
	_, literal := c.get(k)
	if more && !(remove && literal) {
		k, err = chargedKey(part, b)
		if err != nil {
			return nil, err
		}
		prior, exists := c.get(k)
		if remove && (!exists || !compound(prior)) {
			return c, nil
		}
		child := &Collection{}
		if compound(prior) {
			child, err = Collect(prior, b)
			if err != nil {
				return nil, err
			}
		}
		v, err = pathEdit(child, rest, v, remove, b, depth+1)
		if err != nil {
			return nil, err
		}
		remove = false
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
		if remove && e.k == k {
			continue
		}
		if err = d.put(e.k, e.v); err != nil {
			return nil, err
		}
	}
	if !remove {
		if err = d.put(k, v); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

func (c *Collection) css(name string, b *budget.Budget) (string, error) {
	var out strings.Builder
	styles := name == "to_css_styles"
	for _, e := range c.entries {
		if err := b.ChargeIteration(); err != nil {
			return "", err
		}
		var s string
		if err := b.ChargeWork(len(e.k.s)); err != nil {
			return "", err
		}
		if e.k.str && !encode.IsNumeric(e.k.s) {
			if !truth(e.v) {
				continue
			}
			s = e.k.s
		} else {
			var err error
			s, err = text(e.v, b)
			if err != nil {
				return "", err
			}
		}
		if err := b.ChargeWork(len(s)); err != nil {
			return "", err
		}
		if styles {
			s = strings.TrimRight(s, ";")
		}
		if out.Len() > 0 {
			if err := writeText(&out, " ", b); err != nil {
				return "", err
			}
		}
		if err := writeText(&out, s, b); err != nil {
			return "", err
		}
		if styles {
			if err := writeText(&out, ";", b); err != nil {
				return "", err
			}
		}
	}
	return out.String(), nil
}

func writeText(out *strings.Builder, s string, b *budget.Budget) error {
	if len(s) > int(^uint(0)>>1)-out.Len() {
		return limitFor("string length")
	}
	if err := b.ChargeWork(len(s)); err != nil {
		return err
	}
	if err := b.CheckOutput(out.Len() + len(s)); err != nil {
		return err
	}
	out.WriteString(s)
	return nil
}

func escapeQuery(out *strings.Builder, x string, b *budget.Budget) error {
	if e := b.ChargeWork(len(x)); e != nil {
		return e
	}
	const hex = "0123456789ABCDEF"
	start := 0
	for i := 0; i < len(x); i++ {
		c := x[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') || strings.IndexByte("-_.~", c) >= 0 {
			continue
		}
		if err := writeText(out, x[start:i], b); err != nil {
			return err
		}
		triplet := [3]byte{'%', hex[c>>4], hex[c&15]}
		if err := writeText(out, string(triplet[:]), b); err != nil {
			return err
		}
		start = i + 1
	}
	return writeText(out, x[start:], b)
}

func (c *Collection) query(prefix string, b *budget.Budget, out *strings.Builder, depth int) error {
	if err := depthCheck(b, depth); err != nil {
		return err
	}
	for _, e := range c.entries {
		if err := b.ChargeIteration(); err != nil {
			return err
		}
		if value.Wrap(e.v).IsNil() {
			continue
		}
		k := e.k.text()
		if prefix != "" {
			var err error
			k, err = joinPath(b, prefix, k, false)
			if err != nil {
				return err
			}
			k, err = joinPath(b, k, "]", false)
			if err != nil {
				return err
			}
		}
		if compound(e.v) {
			sub, err := Collect(e.v, b)
			if err != nil {
				return err
			}
			p, err := joinPath(b, k, "[", false)
			if err != nil {
				return err
			}
			if err = sub.query(p, b, out, depth+1); err != nil {
				return err
			}
			continue
		}
		if out.Len() > 0 {
			if err := writeText(out, "&", b); err != nil {
				return err
			}
		}
		if err := escapeQuery(out, k, b); err != nil {
			return err
		}
		if err := writeText(out, "=", b); err != nil {
			return err
		}
		x, err := text(e.v, b)
		if err != nil {
			return fmt.Errorf("query value: %w", err)
		}
		if e.v == false {
			x = "0"
		}
		if err = escapeQuery(out, x, b); err != nil {
			return err
		}
	}
	return nil
}
