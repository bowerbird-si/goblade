package check

import (
	"go/constant"
	"go/types"
	"math/big"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/span"
)

func (w *walker) selectMember(at span.Span, v term, name string, probe, callee bool) term {
	if v.bad {
		return invalid
	}
	if alias := v.fields; alias != nil {
		if f, ok := alias[name]; ok {
			return f
		}
		if v.tag == "errors" {
			return errorBag()
		}
		if v.tag == "object" {
			if v.open {
				return dynamic
			}
			if probe {
				return nilTerm
			}
			return w.err(at, "member", "object has no key %q", name)
		}
	}
	if v.tag == "object" && v.open {
		return dynamic
	}
	if v.tag == "namespace" {
		if v.ns == "arr" || v.ns == "collection" {
			if h := collectionHelper(name, v.ns == "arr", v.ns == "collection"); h != nil {
				return term{fn: h}
			}
		}
		return w.err(at, "member", "unknown helper %q", name)
	}
	if v.nilValue && probe {
		return nilTerm
	}
	switch special(v) {
	case "collection":
		if callee {
			if h := collectionHelper(name, false, false); h != nil {
				return term{fn: h, elem: &v}
			}
			return w.err(at, "member", "unknown collection method %q", name)
		}
		if v.elem != nil {
			return *v.elem
		}
		return dynamic
	case "slot", "attributes", "date":
		if h := specialMethod(special(v), name); h != nil {
			return term{fn: h}
		}
		if special(v) == "attributes" {
			return dynamic
		}
	}
	if v.isDynamic() {
		return dynamic
	}
	if special(v) == "translation" {
		return dynamic
	}
	base := peel(v)
	if m, ok := under(base.t).(*types.Map); ok {
		if stringlike(typed(m.Key())) {
			if callee {
				if fn, msg := hostMethod(v, name); !fn.bad || msg != "" {
					return dynamic
				}
			}
			return typed(m.Elem())
		} else if callee {
			if fn, msg := hostMethod(v, name); !fn.bad {
				return fn
			} else if msg != "" {
				return w.err(at, "method", "%s", msg)
			}
		}
		if probe {
			return nilTerm
		}
		return w.err(at, "member", "%s has no string-keyed member %q", v, name)
	}
	if _, ok := under(base.t).(*types.Struct); ok {
		fs := w.fields[base.t]
		if fs == nil {
			fs = fields(base.t, false)
			w.fields[base.t] = fs
		}
		if f, ok := fs[name]; ok {
			if f.bad {
				return w.err(at, "member", "field or blade alias %q is ambiguous", name)
			}
			if forbidden(f.t) {
				return w.err(at, "member", "field %q has unsupported type %s", name, f)
			}
			// A promoted field may be addressable through an embedded pointer
			// even when the outer value is not addressable.
			f.addr = f.addr || base.addr
			return f
		}
	}
	if f, msg := hostMethod(v, name); !f.bad {
		return f
	} else if msg != "" {
		return w.err(at, "method", "%s", msg)
	}
	return w.err(at, "member", "%s has no accessible field or supported method %q", v, name)
}

func (w *walker) index(s *scope, x *ast.Expr, probe bool) term {
	r := w.expression(s, x.X, probe, false)
	var lo, hi term
	if x.Y != nil {
		lo = w.expr(s, x.Y)
	}
	if x.Z != nil {
		hi = w.expr(s, x.Z)
	}
	if r.bad || lo.bad || hi.bad {
		return invalid
	}
	if r.nilValue && probe {
		return nilTerm
	}
	if r.isDynamic() || lo.isDynamic() || hi.isDynamic() {
		return dynamic
	}
	base := peel(r)
	needInt := func(v term, at span.Span) bool {
		if !intlike(v) {
			w.err(at, "index", "index or slice bound must be an integer, got %s", v)
			return false
		}
		if v.c != nil && (!fits(v.c, integer.t) || v.c.ExactString()[0] == '-') {
			w.err(at, "index", "index or slice bound is outside the nonnegative int range")
			return false
		}
		return true
	}
	at := x.Span
	if x.Kind == ast.Index {
		switch special(r) {
		case "attributes":
			if !stringlike(lo) {
				return w.err(at, "index", "attribute key must be a string")
			}
			return dynamic
		case "object", "collection":
			if !intlike(lo) && !stringlike(lo) {
				return w.err(at, "index", "ordered key must be a string or integer")
			}
			if key, ok := lo.str(); ok {
				if f, has := r.fields[key]; has {
					return f
				}
				if special(r) == "object" {
					if r.open {
						return dynamic
					}
					if probe {
						return nilTerm
					}
					return w.err(at, "index", "object has no key %q", key)
				}
			}
			if i, ok := lo.count(); ok && i >= 0 && i < int64(len(r.items)) && special(r) == "collection" && r.fields == nil {
				return r.items[i]
			}
			if r.elem != nil {
				return *r.elem
			}
			return dynamic
		}
		if special(r) == "translation" {
			return dynamic
		}
		if m, ok := under(base.t).(*types.Map); ok {
			if status := assignable(lo, m.Key()); status == OutcomeInvalid {
				return w.err(at, "index", "%s cannot index a map keyed by %s", lo, m.Key())
			} else if status == OutcomeDynamic {
				return dynamic
			}
			if lo.t != nil && !types.Comparable(lo.t) {
				return w.err(at, "index", "map index %s is not comparable", lo)
			}
			return typed(m.Elem())
		}
	}
	limit := int64(-1)
	var result term
	switch t := under(base.t).(type) {
	case *types.Array:
		limit = t.Len()
		result = typed(t.Elem())
		result.addr = base.addr
		if x.Kind == ast.Slice {
			if !base.addr {
				return w.err(at, "slice", "array is not addressable")
			}
			result = typed(types.NewSlice(t.Elem()))
		}
	case *types.Slice:
		result = typed(t.Elem())
		result.addr = true
		if r.items != nil {
			limit = int64(len(r.items))
		}
		if x.Kind == ast.Slice {
			result = typed(base.t)
		}
	case *types.Basic:
		if !stringlike(base) {
			return w.err(at, "index", "cannot index or slice %s", r)
		}
		result = typed(types.Typ[types.Uint8])
		if str, ok := base.str(); ok {
			limit = int64(len(str))
		}
		if x.Kind == ast.Slice {
			result = typed(base.t)
		}
	default:
		return w.err(at, "index", "cannot index or slice %s", r)
	}
	if x.Y != nil && !needInt(lo, x.Y.Span) || x.Z != nil && !needInt(hi, x.Z.Span) {
		return invalid
	}
	l, lk := lo.count()
	if x.Kind == ast.Index {
		if lk && limit >= 0 && l >= limit {
			if x.Op == "?." {
				return nilTerm
			}
			return w.err(at, "index", "constant index out of bounds")
		}
		if r.items != nil {
			if lk {
				return w.materialize(at, r.items[l])
			}
			return common(r.items)
		}
		return result
	}
	h, hk := hi.count()
	if x.Y == nil {
		l, lk = 0, true
	}
	if x.Z == nil && limit >= 0 {
		h, hk = limit, true
	}
	if limit >= 0 && (lk && l > limit || hk && h > limit) || lk && hk && l > h {
		return w.err(at, "slice", "constant slice bounds out of range")
	}
	if r.items != nil && lk && hk {
		result.items = r.items[l:h]
	}
	return result
}

func (w *walker) iterable(at span.Span, v term, goRange bool) (key, item term, onlyKey bool) {
	switch {
	case v.bad:
		return invalid, invalid, false
	case v.isDynamic():
		return dynamic, dynamic, false
	}
	if goRange {
		if stringlike(v) {
			return integer, typed(types.Typ[types.Int32]), false
		}
		if intlike(v) {
			return v, nilTerm, true
		}
	}
	if v.nilValue {
		return dynamic, dynamic, false
	} // nil is empty at runtime
	switch special(v) {
	case "object", "collection", "attributes":
		k, el := dynamic, dynamic
		if special(v) == "attributes" {
			k = text
		}
		if v.key != nil {
			k = *v.key
		}
		if v.elem != nil {
			el = *v.elem
		}
		return k, el, false
	}
	if special(v) == "translation" && !goRange {
		return dynamic, dynamic, false
	}
	base := peel(v)
	switch r := under(base.t).(type) {
	case *types.Array:
		el := typed(r.Elem())
		el.addr = !goRange && base.addr
		return integer, el, false
	case *types.Slice:
		if v.items != nil {
			el := common(v.items)
			el.addr = !goRange
			return integer, el, false
		}
		el := typed(r.Elem())
		el.addr = !goRange
		return integer, el, false
	case *types.Map:
		k := typed(r.Key())
		if intlike(k) || stringlike(k) {
			return k, typed(r.Elem()), false
		}
	}
	w.err(at, "range", "%s is not a supported iterable", v)
	return invalid, invalid, false
}

func (w *walker) rangeValue(at span.Span, args []term) term {
	elem := int64Term
	for i, v := range args {
		if v.bad {
			return invalid
		}
		if v.isDynamic() {
			if i != 1 {
				elem = dynamic
			}
			continue
		}
		if !number(v) && !stringlike(v) {
			return w.err(at, "range", "range bounds and step must be numbers or numeric strings")
		}
		if raw, ok := v.str(); ok {
			s := strings.Trim(raw, " \t\r\n\v\f")
			if len(s) > 1024 || !encode.IsNumeric(s) {
				return w.err(at, "range", "invalid numeric range text %q", raw)
			}
			if j := strings.IndexAny(s, "eE"); j >= 0 {
				n, err := strconv.ParseInt(s[j+1:], 10, 32)
				if err != nil || n < -1024 || n > 1024 {
					return w.err(at, "range", "range exponent is out of bounds")
				}
			}
			head, tail := s, ""
			if j := strings.IndexAny(s, "eE"); j >= 0 {
				head, tail = s[:j], s[j:]
			}
			if !strings.ContainsRune(head, '.') {
				head += ".0"
			}
			r, ok := new(big.Rat).SetString(head + tail)
			if !ok {
				return w.err(at, "range", "invalid range bound")
			}
			if i == 2 && r.Sign() == 0 {
				return w.err(at, "range", "range step cannot be zero")
			}
			if i != 1 && !r.IsInt() {
				elem = floating
			}
		} else if v.c != nil {
			if i == 2 && constant.Sign(v.c) == 0 {
				return w.err(at, "range", "range step cannot be zero")
			}
			if i != 1 && constant.ToInt(v.c).Kind() == constant.Unknown {
				elem = floating
			}
		} else if i != 1 && !intlike(v) && !same(elem, floating) {
			elem = dynamic
		}
	}
	key := int64Term
	return term{tag: "collection", key: &key, elem: &elem}
}
