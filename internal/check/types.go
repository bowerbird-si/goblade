package check

import (
	"fmt"
	"go/constant"
	"go/types"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
)

const (
	corePath   = "github.com/bowerbird-si/goblade"
	formatPath = "github.com/bowerbird-si/laravel-go-format"
)

type term struct {
	t                                  types.Type
	c                                  constant.Value
	tag, ns                            string
	fields                             map[string]term
	items                              []term
	key, elem                          *term
	fn                                 *helper
	closure                            *ast.Expr
	capture                            *scope
	addr, bad, unknown, nilValue, open bool
}

var (
	dynamic   = term{unknown: true}
	invalid   = term{bad: true}
	nilTerm   = term{nilValue: true}
	boolean   = typed(types.Typ[types.Bool])
	integer   = typed(types.Typ[types.Int])
	int64Term = typed(types.Typ[types.Int64])
	floating  = typed(types.Typ[types.Float64])
	text      = typed(types.Typ[types.String])
	anyType   = types.Universe.Lookup("any").Type()
)

func typed(t types.Type) term {
	if t == nil {
		return dynamic
	}
	return term{t: t}
}
func (v term) isDynamic() bool {
	if v.unknown {
		return true
	}
	_, ok := under(v.t).(*types.Interface)
	return ok
}
func (v term) String() string {
	if v.t != nil {
		return types.TypeString(v.t, func(p *types.Package) string { return p.Name() })
	}
	if v.nilValue {
		return "nil"
	}
	if v.tag != "" {
		return v.tag
	}
	if v.closure != nil || v.fn != nil {
		return "function"
	}
	return "dynamic value"
}
func (v term) str() (string, bool) {
	if v.c != nil && v.c.Kind() == constant.String {
		return constant.StringVal(v.c), true
	}
	return "", false
}
func str(s string) term     { v := text; v.c = constant.MakeString(s); return v }
func intConst(n int64) term { v := integer; v.c = constant.MakeInt64(n); return v }
func (v term) count() (int64, bool) {
	if v.c != nil {
		return constant.Int64Val(constant.ToInt(v.c))
	}
	return 0, false
}

func under(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	return t.Underlying()
}
func basic(t types.Type) *types.Basic       { b, _ := under(t).(*types.Basic); return b }
func has(v term, info types.BasicInfo) bool { b := basic(v.t); return b != nil && b.Info()&info != 0 }
func number(v term) bool                    { return has(v, types.IsInteger|types.IsFloat) }
func stringlike(v term) bool                { return has(v, types.IsString) }
func intlike(v term) bool                   { return has(v, types.IsInteger) }
func boollike(v term) bool                  { return has(v, types.IsBoolean) }
func same(a, b term) bool {
	return a.t != nil && b.t != nil && types.Identical(a.t, b.t) ||
		a.tag != "" && a.tag == b.tag && a.tag != "namespace"
}
func named(t types.Type, pkg, name string) bool {
	if t == nil {
		return false
	}
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == pkg && n.Obj().Name() == name
}
func contextType(t types.Type) bool { return named(t, "context", "Context") }
func nilable(v term) bool {
	switch under(v.t).(type) {
	case *types.Pointer, *types.Interface, *types.Map, *types.Slice, *types.Signature, *types.Chan:
		return true
	}
	switch v.tag {
	case "collection", "object":
		return true
	}
	return v.nilValue || v.unknown
}
func forbidden(t types.Type) bool {
	if _, ok := under(t).(*types.Chan); ok {
		return true
	}
	b := basic(t)
	return b != nil && b.Kind() == types.UnsafePointer
}
func peel(v term) term {
	seen := map[types.Type]bool{}
	for {
		p, ok := under(v.t).(*types.Pointer)
		if !ok {
			return v
		}
		if seen[v.t] {
			return dynamic
		}
		seen[v.t] = true
		v = typed(p.Elem())
		v.addr = true
	}
}
func bytesType(t types.Type) bool {
	s, ok := under(t).(*types.Slice)
	return ok && basic(s.Elem()) != nil && basic(s.Elem()).Kind() == types.Uint8
}
func special(v term) string {
	if v.tag != "" {
		return v.tag
	}
	t := v.t
	if named(t, corePath, "HTML") {
		return "html"
	}
	if named(t, corePath, "Slot") {
		return "slot"
	}
	if named(t, corePath, "AttributeBag") {
		return "attributes"
	}
	if named(t, formatPath+"/carbon", "DateTime") {
		return "date"
	}
	if p, ok := under(t).(*types.Pointer); ok && named(p.Elem(), corePath+"/internal/collections", "Collection") {
		return "collection"
	}
	return ""
}
func displayable(v term) bool {
	switch special(v) {
	case "html", "slot", "attributes":
		return true
	}
	return v.nilValue || number(v) || boollike(v) || stringlike(v) || bytesType(v.t)
}

func fits(c constant.Value, t types.Type) bool {
	b := basic(t)
	if b == nil {
		return false
	}
	switch {
	case b.Info()&types.IsBoolean != 0:
		return c.Kind() == constant.Bool
	case b.Info()&types.IsString != 0:
		return c.Kind() == constant.String
	case b.Info()&types.IsFloat != 0:
		if c.Kind() != constant.Int && c.Kind() != constant.Float {
			return false
		}
		if b.Kind() == types.Float32 {
			f, _ := constant.Float32Val(c)
			return !math.IsInf(float64(f), 0)
		}
		f, _ := constant.Float64Val(c)
		return !math.IsInf(f, 0)
	case b.Info()&types.IsInteger != 0:
		bits := strconv.IntSize
		switch b.Kind() {
		case types.Int8, types.Uint8:
			bits = 8
		case types.Int16, types.Uint16:
			bits = 16
		case types.Int32, types.Uint32:
			bits = 32
		case types.Int64, types.Uint64:
			bits = 64
		}
		c = constant.ToInt(c)
		if b.Info()&types.IsUnsigned != 0 {
			n, ok := constant.Uint64Val(c)
			return ok && (bits == 64 || n < 1<<bits)
		}
		n, ok := constant.Int64Val(c)
		return ok && (bits == 64 || n >= -(1<<(bits-1)) && n < 1<<(bits-1))
	}
	return false
}

func assignable(v term, t types.Type) Outcome {
	if v.bad {
		return OutcomeInvalid
	}
	if v.nilValue {
		if nilable(typed(t)) {
			return OutcomeValid
		}
		return OutcomeInvalid
	}
	if v.c != nil {
		if _, ok := under(t).(*types.Interface); !ok {
			if fits(v.c, t) {
				return OutcomeValid
			}
			return OutcomeInvalid
		}
		if !fits(v.c, v.t) {
			return OutcomeInvalid
		}
	}
	if v.closure != nil || v.fn != nil {
		// Syntax closures and runtime helper wrappers are not reflect.Func values.
		if i, ok := under(t).(*types.Interface); ok && i.Empty() {
			return OutcomeValid
		}
		return OutcomeInvalid
	}
	if v.t != nil && types.AssignableTo(v.t, t) {
		return OutcomeValid
	}
	if v.isDynamic() {
		return OutcomeDynamic
	}
	if v.t == nil {
		switch special(v) {
		case "html":
			if named(t, corePath, "HTML") {
				return OutcomeValid
			}
		case "date":
			if named(t, formatPath+"/carbon", "DateTime") {
				return OutcomeValid
			}
		case "attributes":
			if named(t, corePath, "AttributeBag") {
				return OutcomeValid
			}
		case "slot":
			if named(t, corePath, "Slot") {
				return OutcomeValid
			}
		}
		if i, ok := under(t).(*types.Interface); ok && i.Empty() {
			return OutcomeValid
		}
	}
	return OutcomeInvalid
}

// Fields are promoted by shallowest exposed name, not Go's source spelling.
// Record multiplicity once per embedded type per depth to avoid exponential walks.
func fields(t types.Type, addressable bool) map[string]term {
	type entry struct{ addr, many bool }
	out := map[string]term{}
	seen := map[types.Type]bool{}
	level := map[types.Type]entry{t: {addr: addressable}}
	for len(level) > 0 {
		next := map[types.Type]entry{}
		current := map[string]term{}
		for typ, info := range level {
			base := peel(term{t: typ, addr: info.addr})
			if seen[base.t] {
				continue
			}
			st, ok := under(base.t).(*types.Struct)
			if !ok {
				continue
			}
			put := func(name string, v term) {
				if _, ok := out[name]; ok {
					return
				}
				if _, dup := current[name]; dup || info.many {
					v = invalid
				}
				current[name] = v
			}
			for i := 0; i < st.NumFields(); i++ {
				f := st.Field(i)
				tag, _, _ := strings.Cut(reflect.StructTag(st.Tag(i)).Get("blade"), ",")
				if !f.Exported() || tag == "-" {
					continue
				}
				v := typed(f.Type())
				v.addr = base.addr
				put(f.Name(), v)
				if tag != "" && tag != f.Name() {
					put(tag, v)
				}
				if f.Embedded() {
					u := peel(v)
					if _, ok := under(u.t).(*types.Struct); ok {
						old, dup := next[u.t]
						next[u.t] = entry{addr: old.addr || u.addr, many: dup || info.many}
					}
				}
			}
		}
		for typ := range level {
			seen[peel(typed(typ)).t] = true
		}
		for n, v := range current {
			out[n] = v
		}
		level = next
	}
	return out
}

func hostMethod(v term, name string) (term, string) {
	if v.t == nil {
		return invalid, ""
	}
	t := v.t
	if _, ptr := under(t).(*types.Pointer); !ptr && v.addr {
		t = types.NewPointer(t)
	}
	sel := types.NewMethodSet(t).Lookup(nil, name)
	if sel == nil || !sel.Obj().Exported() {
		return invalid, ""
	}
	sig := sel.Obj().Type().(*types.Signature)
	if _, msg := hostSignature(sig); msg != "" {
		return invalid, fmt.Sprintf("method %s: %s", name, msg)
	}
	return typed(sig), ""
}

type binding struct {
	value    term
	writable bool
}
type scope struct {
	parent          *scope
	names           map[string]binding
	fallback        *term
	assumedFallback bool // Unmodeled root data, not a known open input map.
}

func child(s *scope) *scope { return &scope{parent: s, names: map[string]binding{}} }
func (s *scope) set(n string, v term, writable bool) {
	if n != "_" {
		s.names[n] = binding{v, writable}
	}
}
func (s *scope) find(n string) (binding, bool) {
	var fallback *term
	for ; s != nil; s = s.parent {
		if b, ok := s.names[n]; ok {
			return b, true
		}
		if s.fallback != nil && !s.assumedFallback {
			return binding{value: *s.fallback}, true
		}
		if fallback == nil {
			fallback = s.fallback
		}
	}
	if fallback != nil {
		return binding{value: *fallback}, true
	}
	return binding{}, false
}
func (s *scope) exact(n string) (binding, bool) {
	for ; s != nil; s = s.parent {
		if b, ok := s.names[n]; ok {
			return b, true
		}
	}
	return binding{}, false
}
