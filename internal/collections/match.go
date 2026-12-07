package collections

import (
	stdcmp "cmp"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

func pathStep(x, k any, b *budget.Budget) (any, bool, error) {
	if m, ok := x.(map[string]any); ok {
		if ks, ok := k.(string); ok {
			val, found := m[ks]
			return val, found, nil
		}
	}
	if c, ok := x.(*Collection); ok {
		if c == nil {
			return nil, false, nil
		}
		ck, err := chargedKey(k, b)
		if err != nil {
			return nil, false, err
		}
		if v, found := c.get(ck); found {
			return v, true, nil
		}
		return nil, false, nil
	}
	v := value.Wrap(x)
	if v.IsNil() {
		return nil, false, nil
	}
	switch v.Kind() {
	case value.KindCollection:
		z, ok, e := value.GetIndex(v, value.Wrap(k), b)
		return z.Unwrap(), ok, e
	case value.KindMap:
		r := reflect.ValueOf(x)
		keyType := r.Type().Key()
		if keyType.Kind() == reflect.String {
			t, e := text(k, b)
			if e != nil {
				return nil, false, e
			}
			k = reflect.ValueOf(t).Convert(keyType).Interface()
		} else if !reflect.ValueOf(k).IsValid() || !reflect.TypeOf(k).AssignableTo(keyType) {
			i, err := keyOf(k)
			if err != nil || i.str {
				return nil, false, nil
			}
			rk := reflect.New(keyType).Elem()
			switch rk.Kind() {
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				if rk.OverflowInt(i.n) {
					return nil, false, nil
				}
				rk.SetInt(i.n)
			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
				if i.n < 0 || rk.OverflowUint(uint64(i.n)) {
					return nil, false, nil
				}
				rk.SetUint(uint64(i.n))
			default:
				return nil, false, nil
			}
			k = rk.Interface()
		}
		z, ok, e := value.GetIndex(v, value.Wrap(k), b)
		return z.Unwrap(), ok, e
	case value.KindSlice, value.KindBytes:
		i, e := keyOf(k)
		if e != nil || i.str {
			return nil, false, nil
		}
		n, _ := value.Len(v)
		if i.n < 0 || uint64(i.n) >= uint64(n) {
			return nil, false, nil
		}
		z, ok, e := value.GetIndex(v, value.Wrap(i.n), b)
		return z.Unwrap(), ok, e
	case value.KindReflect, value.KindAttrs:
		t, e := text(k, b)
		if e != nil {
			return nil, false, e
		}
		z, ok, e := value.GetAttr(v, t, b, true)
		return z.Unwrap(), ok, e
	}
	return nil, false, nil
}

func pathGet(x any, k any, b *budget.Budget) (any, bool, error) {
	p, isString := k.(string)
	if isString {
		if err := b.ChargeWork(len(p)); err != nil {
			return nil, false, err
		}
		if m, ok := x.(map[string]any); ok {
			if val, found := m[p]; found {
				return val, true, nil
			}
			if !strings.ContainsRune(p, '.') {
				return nil, false, nil
			}
		}
	}
	if y, ok, e := pathStep(x, k, b); e != nil || ok || !isString {
		return y, ok, e
	}
	for d := 1; ; d++ {
		if e := b.CheckDataDepth(d); e != nil {
			return nil, false, e
		}
		part, rest, more := strings.Cut(p, ".")
		y, ok, e := pathStep(x, part, b)
		if e != nil || !ok || !more {
			return y, ok, e
		}
		x, p = y, rest
	}
}

func selector(x, sel any, k key, b *budget.Budget) (any, error) {
	if _, ok := callback(sel); ok {
		return callEntry(b, sel, x, k)
	}
	if sel == nil {
		return x, nil
	}
	y, _, e := pathGet(x, sel, b)
	return y, e
}

func number(x any, stringsOK bool, b *budget.Budget) (float64, bool, error) {
	switch v := x.(type) {
	case int:
		return float64(v), true, nil
	case int64:
		return float64(v), true, nil
	case float64:
		return v, true, nil
	case string:
		if !stringsOK {
			return 0, false, nil
		}
		if err := b.ChargeWork(len(v)); err != nil {
			return 0, false, err
		}
		s := strings.TrimSpace(v)
		f, e := strconv.ParseFloat(s, 64)
		return f, e == nil && !math.IsNaN(f) && !math.IsInf(f, 0), nil
	case nil, bool:
		return 0, false, nil
	}
	r := reflect.ValueOf(x)
	switch r.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(r.Int()), true, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(r.Uint()), true, nil
	case reflect.Float32, reflect.Float64:
		return r.Float(), true, nil
	case reflect.String:
		if stringsOK {
			s := r.String()
			if err := b.ChargeWork(len(s)); err != nil {
				return 0, false, err
			}
			s = strings.TrimSpace(s)
			f, e := strconv.ParseFloat(s, 64)
			return f, e == nil && !math.IsNaN(f) && !math.IsInf(f, 0), nil
		}
	}
	return 0, false, nil
}

func mightBeNumericString(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	return c >= 0x80 || (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

func cmp(a, c any, strict bool, b *budget.Budget) (int, error) {
	switch av := a.(type) {
	case int:
		if cv, ok := c.(int); ok {
			return stdcmp.Compare(av, cv), nil
		}
	case int64:
		if cv, ok := c.(int64); ok {
			return stdcmp.Compare(av, cv), nil
		}
	case float64:
		if cv, ok := c.(float64); ok && !math.IsNaN(av) && !math.IsNaN(cv) {
			return stdcmp.Compare(av, cv), nil
		}
	case string:
		if cv, ok := c.(string); ok {
			if strict || (!mightBeNumericString(av) && !mightBeNumericString(cv)) {
				if err := b.ChargeWork(len(av) + len(cv)); err != nil {
					return 0, err
				}
				return strings.Compare(av, cv), nil
			}
		}
	}
	if !strict {
		av, aok, err := number(a, true, b)
		if err != nil {
			return 0, err
		}
		cv, cok, err := number(c, true, b)
		if err != nil {
			return 0, err
		}
		if aok && cok {
			// Avoid float rounding when both operands are integral.
			ai, ae := keyOf(a)
			ci, ce := keyOf(c)
			va, vc := value.Wrap(a), value.Wrap(c)
			if ae == nil && ce == nil && !ai.str && !ci.str && va.Kind() != value.KindFloat && vc.Kind() != value.KindFloat {
				return value.Compare(value.Wrap(ai.n), value.Wrap(ci.n), b)
			}
			return value.Compare(value.Wrap(av), value.Wrap(cv), b)
		}
		if a == nil || c == nil || value.Wrap(a).Kind() == value.KindBool || value.Wrap(c).Kind() == value.KindBool {
			x, y := truth(a), truth(c)
			if x == y {
				return 0, nil
			}
			if x {
				return 1, nil
			}
			return -1, nil
		}
	}
	if reflect.TypeOf(a) == reflect.TypeOf(c) {
		switch value.Wrap(a).Kind() {
		case value.KindString, value.KindInt, value.KindUint, value.KindFloat:
			return value.Compare(value.Wrap(a), value.Wrap(c), b)
		}
	}
	x, err := text(a, b)
	if err != nil {
		return 0, err
	}
	y, err := text(c, b)
	if err != nil {
		return 0, err
	}
	return value.Compare(value.Wrap(x), value.Wrap(y), b)
}

func equal(a, c any, strict bool, b *budget.Budget, depth int) (bool, error) {
	if err := b.CheckDataDepth(depth); err != nil {
		return false, err
	}
	if depth > 1024 {
		return false, &budget.Error{Kind: budget.KindLimit, Resource: "collection comparison depth"}
	}
	if err := b.ChargeWork(1); err != nil {
		return false, err
	}
	if compound(a) && compound(c) {
		x, err := Collect(a, b)
		if err != nil {
			return false, err
		}
		y, err := Collect(c, b)
		if err != nil {
			return false, err
		}
		if x.Len() != y.Len() {
			return false, nil
		}
		for i, e := range x.entries {
			if err = b.ChargeIteration(); err != nil {
				return false, err
			}
			if err = b.ChargeWork(len(e.k.s)); err != nil {
				return false, err
			}
			var v any
			if strict {
				r := y.entries[i]
				if r.k != e.k {
					return false, nil
				}
				v = r.v
			} else {
				var ok bool
				v, ok = y.get(e.k)
				if !ok {
					return false, nil
				}
			}
			ok, err := equal(e.v, v, strict, b, depth+1)
			if err != nil || !ok {
				return ok, err
			}
		}
		return true, nil
	}
	if !compound(a) && !compound(c) && reflect.TypeOf(a) == reflect.TypeOf(c) {
		switch value.Wrap(a).Kind() {
		case value.KindNil, value.KindBool, value.KindInt, value.KindUint, value.KindString, value.KindFloat, value.KindHTML:
			if strict || value.Wrap(a).Kind() != value.KindString {
				return value.Equal(value.Wrap(a), value.Wrap(c), b)
			}
		}
	}
	if strict || compound(a) || compound(c) {
		return false, nil
	}
	n, err := cmp(a, c, false, b)
	return n == 0, err
}

func compareOp(a, c any, op string, b *budget.Budget) (bool, error) {
	switch op {
	case "=", "==", "!=", "<>", "===", "!==":
		v, err := equal(a, c, op == "===" || op == "!==", b, 0)
		if op == "!=" || op == "<>" || op == "!==" {
			v = !v
		}
		return v, err
	case ">", ">=", "<", "<=":
		n, err := cmp(a, c, false, b)
		if err != nil {
			return false, err
		}
		switch op {
		case ">":
			return n > 0, nil
		case ">=":
			return n >= 0, nil
		case "<":
			return n < 0, nil
		default:
			return n <= 0, nil
		}
	default:
		return false, fmt.Errorf("unknown comparison %q", op)
	}
}

func predicate(op string, a []any, e record, b *budget.Budget) (bool, error) {
	if f, ok := callback(arg(a, 0)); ok {
		x, err := callEntry(b, f, e.v, e.k)
		return truth(x), err
	}
	if len(a) == 0 {
		return truth(e.v), nil
	}
	if op == "search" {
		strict, _ := arg(a, 1).(bool)
		return equal(e.v, a[0], strict, b, 0)
	}
	if strings.HasPrefix(op, "where") || len(a) > 1 {
		x, err := selector(e.v, a[0], e.k, b)
		if err != nil {
			return false, err
		}
		switch op {
		case "where_null":
			return value.Wrap(x).IsNil(), nil
		case "where_not_null":
			return !value.Wrap(x).IsNil(), nil
		case "where_in", "where_in_strict", "where_not_in", "where_not_in_strict":
			items, err := Collect(arg(a, 1), b)
			if err != nil {
				return false, err
			}
			want := !strings.Contains(op, "not")
			for _, r := range items.entries {
				if err = b.ChargeIteration(); err != nil {
					return false, err
				}
				same, err := equal(x, r.v, strings.HasSuffix(op, "strict"), b, 0)
				if err != nil {
					return false, err
				}
				if same {
					return want, nil
				}
			}
			return !want, nil
		case "where_between", "where_not_between":
			items, err := Collect(arg(a, 1), b)
			if err != nil {
				return false, err
			}
			if items.Len() < 2 {
				return false, invalid()
			}
			lo, err := cmp(x, items.entries[0].v, false, b)
			if err != nil {
				return false, err
			}
			hi, err := cmp(x, items.entries[1].v, false, b)
			if err != nil {
				return false, err
			}
			within := lo >= 0 && hi <= 0
			return within == (op == "where_between"), nil
		}
		if len(a) == 1 {
			return truth(x), nil
		}
		if len(a) == 2 {
			o := "=="
			if strings.HasSuffix(op, "strict") {
				o = "==="
			}
			return compareOp(x, a[1], o, b)
		}
		o, ok := a[1].(string)
		if !ok {
			return false, invalid()
		}
		return compareOp(x, a[2], o, b)
	}
	return equal(e.v, a[0], strings.HasSuffix(op, "strict"), b, 0)
}

func (c *Collection) matchOp(name string, b *budget.Budget, a []any) (any, error) {
	var out, other *builder
	var err error
	switch name {
	case "where_instance_of":
		// PHP class names do not identify Go types. A native reflect.Type is
		// accepted instead, allowing callers to match real host types.
		t, ok := arg(a, 0).(reflect.Type)
		if !ok {
			return &Collection{}, nil
		}
		return c.matchOp("filter", b, []any{Callback(func(a ...any) (any, error) {
			x := reflect.TypeOf(arg(a, 0))
			return x != nil && x.AssignableTo(t), nil
		})})
	case "filter", "where_by", "reject", "where", "where_strict", "where_null", "where_not_null", "where_in", "where_in_strict", "where_not_in", "where_not_in_strict", "where_between", "where_not_between", "partition":
		out, err = build(b, 0)
		if err != nil {
			return nil, err
		}
		if name == "partition" {
			other, err = build(b, 0)
			if err != nil {
				return nil, err
			}
		}
	case "percentage":
		if c.Len() == 0 {
			return nil, nil
		}
	}
	pred := a
	if name == "first" || name == "last" || name == "percentage" {
		if len(pred) > 1 {
			pred = pred[:1]
		}
		if arg(pred, 0) == nil {
			pred = nil
		}
	}
	matches := 0
	var matched any
	for pos := 0; pos < c.Len(); pos++ {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		i := pos
		if name == "last" {
			i = c.Len() - 1 - pos
		}
		e := c.entries[i]
		if name == "ensure" {
			ok, err := matchesType(e.v, arg(a, 0), b)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, &Error{"UnexpectedValueException"}
			}
			continue
		}
		p := name
		if name == "first_where" {
			p = "where"
		}
		ok := true
		if len(pred) > 0 || name == "filter" || name == "reject" || name == "where_by" || strings.HasPrefix(p, "where") || name == "partition" || name == "every" {
			ok, err = predicate(p, pred, e, b)
			if err != nil {
				return nil, err
			}
		}
		if name == "reject" {
			ok = !ok
		}
		if out != nil {
			if ok {
				err = out.put(e.k, e.v)
			} else if other != nil {
				err = other.put(e.k, e.v)
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		if name == "every" && !ok {
			return false, nil
		}
		if !ok {
			continue
		}
		matches++
		matched = e.v
		switch name {
		case "first", "last", "first_where", "first_or_fail":
			return e.v, nil
		case "before":
			if i > 0 {
				return c.entries[i-1].v, nil
			}
			return nil, nil
		case "after":
			if i+1 < c.Len() {
				return c.entries[i+1].v, nil
			}
			return nil, nil
		case "search":
			return e.k.raw(), nil
		case "contains", "contains_strict", "some":
			return true, nil
		case "doesnt_contain", "doesnt_contain_strict":
			return false, nil
		case "sole":
			if matches > 1 {
				return nil, multiple()
			}
		case "has_sole", "contains_one_item":
			if matches > 1 {
				return false, nil
			}
		case "has_many", "contains_many_items":
			if matches > 1 {
				return true, nil
			}
		}
	}
	if out != nil {
		if other != nil {
			return list(b, out.c, other.c)
		}
		return out.c, nil
	}
	switch name {
	case "ensure":
		return c, nil
	case "first", "last":
		return fallback(b, arg(a, 1))
	case "sole", "first_or_fail":
		if matches == 0 {
			return nil, missing()
		}
		return matched, nil
	case "has_sole", "contains_one_item":
		return matches == 1, nil
	case "has_many", "contains_many_items", "contains", "contains_strict", "some", "search":
		return false, nil
	case "doesnt_contain", "doesnt_contain_strict", "every":
		return true, nil
	case "percentage":
		dec := max(-308, min(308, intArg(a, 1, 2)))
		p := math.Pow10(dec)
		return math.Round(100*float64(matches)/float64(c.Len())*p) / p, nil
	}
	return nil, nil
}

func matchesType(v, t any, b *budget.Budget) (bool, error) {
	if compound(t) {
		c, e := Collect(t, b)
		if e != nil {
			return false, e
		}
		for _, x := range c.entries {
			if e = b.ChargeIteration(); e != nil {
				return false, e
			}
			if name, ok := x.v.(string); ok && typeName(v) == name {
				return true, nil
			}
		}
		return false, nil
	}
	if t, ok := t.(reflect.Type); ok {
		x := reflect.TypeOf(v)
		return x != nil && x.AssignableTo(t), nil
	}
	return typeName(v) == t, nil
}

func typeName(v any) string {
	if compound(v) {
		return "array"
	}
	switch value.Wrap(v).Kind() {
	case value.KindNil:
		return "null"
	case value.KindBool:
		return "bool"
	case value.KindInt, value.KindUint:
		return "int"
	case value.KindFloat:
		return "float"
	case value.KindString:
		return "string"
	default:
		return "object"
	}
}

func list(b *budget.Budget, vs ...any) (*Collection, error) {
	d, err := build(b, len(vs))
	if err != nil {
		return nil, err
	}
	for _, v := range vs {
		if err = d.add(v); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

func (c *Collection) lookupOp(name string, b *budget.Budget, a []any) (any, error) {
	if name == "value" {
		if c.Len() > 0 {
			x, ok, e := pathGet(c.entries[0].v, arg(a, 0), b)
			if e != nil || ok {
				return x, e
			}
		}
		return fallback(b, arg(a, 1))
	}
	if name == "has" || name == "has_any" || name == "contains_key" {
		keys, e := keysArg(arg(a, 0), b)
		if e != nil {
			return nil, e
		}
		anyKey := name == "has_any"
		for _, k := range keys {
			if err := b.ChargeIteration(); err != nil {
				return nil, err
			}
			if err := b.ChargeWork(len(k.s)); err != nil {
				return nil, err
			}
			_, ok := c.get(k)
			if ok == anyKey {
				return anyKey, nil
			}
		}
		return !anyKey, nil
	}
	k, err := chargedKey(arg(a, 0), b)
	if err != nil {
		return nil, err
	}
	x, ok := c.get(k)
	if name == "offset_exists" {
		return ok && x != nil, nil
	}
	if ok {
		return x, nil
	}
	return fallback(b, arg(a, 1))
}
func keysArg(x any, b *budget.Budget) ([]key, error) {
	c, err := Collect(x, b)
	if err != nil {
		return nil, err
	}
	if err = b.ChargeWork(c.Len()); err != nil {
		return nil, err
	}
	ks := make([]key, 0, c.Len())
	for _, e := range c.entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		k, err := chargedKey(e.v, b)
		if err != nil {
			return nil, err
		}
		ks = append(ks, k)
	}
	return ks, nil
}
