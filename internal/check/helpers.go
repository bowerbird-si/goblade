package check

import (
	"encoding/json"
	"fmt"
	"go/constant"
	"go/types"
	"math"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/span"
)

type helper struct {
	name           string
	min, max       int
	params, result string
	format         bool
}

func register(m map[string]*helper, names string, min, max int, params, result string, format bool) {
	for _, name := range strings.Fields(names) {
		m[name] = &helper{name, min, max, params, result, format}
	}
}

var coreHelpers = func() map[string]*helper {
	m := map[string]*helper{}
	add := func(names string, min, max int, p, r string) { register(m, names, min, max, p, r, false) }
	add("len count", 1, 1, "L", "i")
	add("empty bool", 1, 1, "a", "b")
	add("isset", 1, -1, "+a", "b")
	add("e string", 1, 1, "t", "s")
	add("json js", 1, 2, "au", "s")
	add("collect", 0, 1, "a", "c")
	add("range", 2, 3, "nnn", "c")
	add("int", 1, 1, "n", "i")
	add("float", 1, 1, "n", "n")
	add("__ trans", 1, 3, "sRO", "T")
	add("trans_choice", 2, 4, "sCRO", "s")
	return m
}()

var laravelHelpers = func() map[string]*helper {
	m := map[string]*helper{}
	add := func(names string, min, max int, p, r string) { register(m, names, min, max, p, r, false) }
	add("old config", 1, -1, "s+a", "?")
	add("route secure_url", 1, -1, "s+a", "s")
	add("action", 2, -1, "sa+b", "s")
	add("url", 1, 1, "s", "s")
	add("csrf_token", 0, 0, "", "s")
	add("csrf_field head", 0, 0, "", "h")
	add("method_field", 1, 1, "s", "h")
	add("auth", 0, 0, "", "?")
	return m
}()

func (w *walker) builtin(name string) *helper {
	if h := coreHelpers[name]; h != nil {
		return h
	}
	if w.a.cfg.Laravel {
		return laravelHelpers[name]
	}
	return nil
}
func isNamespace(n string) bool { return n == "arr" || n == "collection" || formatters[n] != nil }

var namespaceTerms = func() map[string]map[string]term {
	out := map[string]map[string]term{}
	for n, entries := range formatters {
		m := make(map[string]term, len(entries))
		for k, h := range entries {
			m[k] = term{fn: h}
		}
		out[n] = m
	}
	return out
}()

func namespaceMembers(n string) map[string]term { return namespaceTerms[n] }

func errorBag() term {
	m := map[string]*helper{}
	register(m, "any isEmpty isNotEmpty", 0, 0, "", "b", false)
	register(m, "has", 0, -1, "+s", "b", false)
	register(m, "first", 0, -1, "+s", "s", false)
	register(m, "get", 1, 1, "s", "S", false)
	register(m, "all", 0, 0, "", "S", false)
	register(m, "count", 0, 0, "", "i", false)
	register(m, "bag getBag", 1, 1, "s", "E", false)
	out := term{tag: "errors", fields: map[string]term{}}
	for n, h := range m {
		out.fields[n] = term{fn: h}
	}
	return out
}

func opName(s string) string {
	var out strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				out.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		out.WriteRune(r)
	}
	return out.String()
}

func collectionHelper(name string, arr, static bool) *helper {
	name = opName(name)
	h := helper{name: "collection:" + name, min: 0, max: -1, result: "?"}
	if static {
		h.name = "collection-static:" + name
		switch name {
		case "make", "collect", "wrap":
			h.max, h.params = 1, "a"
		case "empty":
			h.max = 0
		case "unwrap":
			h.min, h.max, h.params = 1, 1, "a"
		case "range":
			h.min, h.max = 2, 3
		case "times":
			h.min, h.max = 1, 2
		case "from_json":
			h.min, h.max, h.params = 1, 1, "t"
		default:
			return nil
		}
		return &h
	}
	if arr {
		h.name = "arr:" + name
		h.min = 1
	}
	if !strings.Contains(" "+collectionNames+" ", " "+name+" ") &&
		!(arr && strings.Contains(" "+arrayNames+" ", " "+name+" ")) {
		return nil
	}
	switch name {
	case "wrap", "from", "all", "collect", "to_base", "to_array", "json_serialize", "keys", "values", "map", "transform", "reverse", "rev":
		h.result = "c"
	case "count", "len":
		h.result = "i"
	case "is_empty", "is_not_empty", "accessible", "arrayable", "is_list", "is_assoc", "has", "contains_key", "offset_exists", "has_any", "exists", "has_all":
		h.result = "b"
	case "join", "implode", "to_json", "to_pretty_json", "to_css_classes", "to_css_styles", "query":
		h.result = "s"
	}
	return &h
}

func specialMethod(tag, name string) *helper {
	h := helper{name: tag + "." + name, max: 0}
	switch tag {
	case "slot":
		switch name {
		case "HTML":
			h.result = "h"
		case "Attributes":
			h.result = "B"
		case "String":
			h.result = "s"
		case "IsEmpty", "IsNotEmpty", "HasActualContent":
			h.result = "b"
		default:
			return nil
		}
	case "attributes":
		switch name {
		case "HTML", "RenderHTML":
			h.result = "h"
		case "IsEmpty", "IsNotEmpty":
			h.result = "b"
		case "First":
			h.result = "?"
		case "Get":
			h.min, h.max, h.params, h.result = 1, 1, "s", "?"
		case "Has", "HasAny", "Missing":
			h.min, h.max, h.params, h.result = 0, -1, "+s", "b"
		case "All":
			h.max, h.params, h.result = -1, "+s", "c"
		case "Merge", "Class", "Style":
			h.min, h.max, h.params, h.result = 1, 1, "a", "B"
		case "InsertBound":
			h.min, h.max, h.params, h.result = 2, 2, "sa", "B"
		case "Only", "Except", "OnlyProps", "ExceptProps", "WhereStartsWith", "WhereDoesntStartWith", "ThatStartWith":
			h.max, h.params, h.result = -1, "+s", "B"
		default:
			return nil
		}
	case "date":
		switch name {
		case "Timestamp":
			h.result = "l"
		case "Time":
			h.result = "?"
		default:
			return nil
		}
	default:
		return nil
	}
	return &h
}

func hostSignature(sig *types.Signature) (int, string) {
	r := sig.Results()
	if r.Len() < 1 || r.Len() > 2 || r.Len() == 2 && !types.Identical(r.At(1).Type(), types.Universe.Lookup("error").Type()) {
		return 0, "host callable must return T or (T, error)"
	}
	if forbidden(r.At(0).Type()) {
		return 0, "unsupported host result type"
	}
	offset := 0
	for i := 0; i < sig.Params().Len(); i++ {
		p := sig.Params().At(i).Type()
		if contextType(p) {
			if i != 0 {
				return 0, "context.Context must be the first parameter"
			}
			offset = 1
		}
		if forbidden(p) {
			return 0, "unsupported host parameter type"
		}
	}
	return offset, ""
}

func (w *walker) invoke(at span.Span, fn term, args []term) term {
	if fn.bad {
		return invalid
	}
	for _, v := range args {
		if v.bad {
			return invalid
		}
	}
	if fn.isDynamic() {
		return dynamic
	}
	if fn.closure != nil {
		return w.callClosure(at, fn, args, false)
	}
	if fn.fn != nil {
		return w.callHelper(at, fn, args)
	}
	sig, ok := under(fn.t).(*types.Signature)
	if !ok {
		return w.err(at, "call", "%s is not callable", fn)
	}
	skip, msg := hostSignature(sig)
	if msg != "" {
		return w.err(at, "host-signature", "%s", msg)
	}
	n := sig.Params().Len() - skip
	if !sig.Variadic() && len(args) != n || sig.Variadic() && len(args) < n-1 {
		return w.err(at, "arity", "wrong number of call arguments, got %d", len(args))
	}
	uncertain := false
	for i, v := range args {
		p := sig.Params().At(min(i, n-1) + skip).Type()
		if sig.Variadic() && i >= n-1 {
			p = under(p).(*types.Slice).Elem()
		}
		switch assignable(v, p) {
		case OutcomeInvalid:
			return w.err(at, "argument", "argument %d has type %s, expected %s", i+1, v, p)
		case OutcomeDynamic:
			uncertain = true
		}
	}
	if uncertain {
		w.deferSite(at, "argument-dynamic", "host argument types must be checked at runtime")
	}
	return typed(sig.Results().At(0).Type())
}

func (h *helper) parameter(i int) byte {
	p, variadic, ok := strings.Cut(h.params, "+")
	if i < len(p) {
		return p[i]
	}
	if ok && len(variadic) > 0 {
		return variadic[0]
	}
	return 'a'
}

func (w *walker) callHelper(at span.Span, fn term, args []term) term {
	h := fn.fn
	if len(args) < h.min || h.max >= 0 && len(args) > h.max {
		return w.err(at, "arity", "wrong number of arguments for %s, got %d", h.name, len(args))
	}
	if h.name == "range" {
		return w.rangeValue(at, args)
	}
	if h.name == "collect" {
		return w.collect(at, args)
	}
	if (h.name == "json" || h.name == "js") && !w.checkEncoding(at, args, false) {
		return invalid
	}
	if h.name == "attributes.Merge" && len(args) == 1 {
		if k, _, _ := w.iterable(at, args[0], false); k.bad {
			return invalid
		}
	}
	if strings.HasPrefix(h.name, "collection:") || strings.HasPrefix(h.name, "arr:") {
		return w.collectionCall(at, fn, args)
	}
	if !w.checkHelperArgs(at, h, args) {
		return invalid
	}
	if strings.HasPrefix(h.name, "collection-static:") {
		return w.collectionFactory(at, strings.TrimPrefix(h.name, "collection-static:"), args)
	}
	if h.name == "int" || h.name == "float" {
		if s, ok := args[0].str(); ok {
			if h.name == "int" {
				if _, err := strconv.ParseInt(s, 10, strconv.IntSize); err != nil {
					return w.err(at, "argument", "invalid int conversion")
				}
			} else if n, err := strconv.ParseFloat(s, 64); err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
				return w.err(at, "argument", "invalid float conversion")
			}
		}
	}
	return helperResult(h.result)
}

func (w *walker) checkHelperArgs(at span.Span, h *helper, args []term) bool {
	for i, arg := range args {
		p := h.parameter(i)
		out := helperArgument(arg, p, h.format)
		if (strings.HasPrefix(h.name, "attributes.") || h.name == "__" || h.name == "trans" || h.name == "trans_choice" || h.name == "@lang" || h.name == "@choice") && p == 's' && stringlike(arg) {
			out = OutcomeValid
		}
		if out == OutcomeInvalid {
			w.err(at, "argument", "argument %d to %s does not accept %s", i+1, h.name, arg)
			return false
		}
		if out == OutcomeDynamic {
			w.deferSite(at, "argument-dynamic", fmt.Sprintf("argument %d to %s needs a runtime type or value", i+1, h.name))
		}
	}
	return true
}

func (w *walker) collectionFactory(at span.Span, name string, args []term) term {
	switch name {
	case "make", "collect", "wrap":
		return w.collect(at, args)
	case "empty":
		return w.collect(at, nil)
	case "unwrap":
		return w.materialize(at, args[0])
	case "range":
		if len(args) == 3 && args[2].nilValue {
			args = args[:2] // The collection API treats a nil step as 1.
		}
		return w.collectionRange(at, args)
	case "times":
		if w.materialize(at, args[0]).bad {
			return invalid
		}
		item := int64Term
		if len(args) == 2 && !args[1].nilValue {
			callback := args[1]
			switch {
			case callback.closure != nil:
				item = w.callClosure(at, callback, []term{int64Term}, true)
			case named(callback.t, corePath+"/internal/collections", "Callback"):
				item = dynamic // Host collection callbacks return any.
			case callback.isDynamic():
				item = w.deferSite(at, "argument-dynamic", "times callback depends on runtime data")
			default:
				return w.err(at, "argument", "times requires a collection callback")
			}
			if item.bad {
				return invalid
			}
		}
		key := int64Term
		return term{tag: "collection", key: &key, elem: &item}
	case "from_json":
		if raw, ok := args[0].str(); ok {
			if !json.Valid([]byte(raw)) {
				return w.err(at, "argument", "fromJson requires valid JSON")
			}
		} else if !args[0].isDynamic() {
			if !stringlike(args[0]) && !bytesType(args[0].t) && special(args[0]) != "html" && special(args[0]) != "slot" && special(args[0]) != "attributes" {
				return w.err(at, "argument", "fromJson requires JSON text")
			}
			w.deferSite(at, "argument-dynamic", "fromJson input depends on runtime data")
		}
	}
	return term{tag: "collection"}
}

// The collection factory materializes its arguments and uses float
// arithmetic if any bound or step is not usable as an integer key. The
// standalone range expression instead uses exact rational arithmetic.
func (w *walker) collectionRange(at span.Span, args []term) term {
	key, elem := int64Term, int64Term
	for i, arg := range args {
		if arg.isDynamic() {
			w.deferSite(at, "argument-dynamic", "collection range bound or step depends on runtime data")
			elem = dynamic
			continue
		}
		if w.materialize(at, arg).bad {
			return invalid
		}
		if raw, ok := arg.str(); ok {
			if n, ok := encode.IntegerKey(raw); ok {
				if i == 2 && n == 0 {
					return w.err(at, "range", "range step cannot be zero")
				}
				continue
			}
			n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return w.err(at, "range", "invalid numeric range text %q", raw)
			}
			if i == 2 && n == 0 {
				return w.err(at, "range", "range step cannot be zero")
			}
			if !elem.isDynamic() {
				elem = floating
			}
		} else if stringlike(arg) {
			w.deferSite(at, "argument-dynamic", "collection range requires numeric text")
			elem = dynamic
		} else if !number(arg) {
			return w.err(at, "range", "range bounds and step must be numbers or numeric strings")
		} else {
			if i == 2 && arg.c != nil && constant.Sign(arg.c) == 0 {
				return w.err(at, "range", "range step cannot be zero")
			}
			if !intlike(arg) && !elem.isDynamic() {
				elem = floating
			} else if b := basic(arg.t); b.Info()&types.IsUnsigned != 0 && b.Kind() != types.Uint8 && b.Kind() != types.Uint16 && b.Kind() != types.Uint32 {
				elem = dynamic // Large unsigned values take the floating path.
			}
		}
	}
	return term{tag: "collection", key: &key, elem: &elem}
}

func helperArgument(v term, p byte, format bool) Outcome {
	if v.isDynamic() {
		if p == 'a' {
			return OutcomeValid
		}
		return OutcomeDynamic
	}
	if v.c != nil && format && !fits(v.c, v.t) {
		return OutcomeInvalid
	}
	yes := false
	switch p {
	case 'a':
		yes = v.c == nil || fits(v.c, v.t)
	case 's':
		yes = stringlike(v) && (format || v.c != nil || same(v, text)) || format && (bytesType(v.t) || special(v) == "html" || special(v) == "slot")
	case 't':
		yes = displayable(v)
	case 'H':
		switch special(v) {
		case "html", "slot", "attributes":
			return OutcomeValid
		}
		if ptr, ok := under(v.t).(*types.Pointer); ok {
			yes = named(ptr.Elem(), corePath, "AttributeBag")
		}
	case 'n':
		yes = number(v) || stringlike(v)
		if s, ok := v.str(); ok && format {
			n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			yes = err == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
		}
	case 'i', 'j', 'l', 'u':
		k := map[byte]types.BasicKind{'i': types.Int, 'j': types.Int32, 'l': types.Int64, 'u': types.Uint32}[p]
		if format {
			yes = intlike(v)
			if v.c != nil {
				yes = yes && fits(v.c, types.Typ[k])
			}
		} else if p == 'u' {
			yes = intlike(v)
			if v.c != nil {
				yes = fits(v.c, types.Typ[k])
			}
		} else {
			return assignable(v, types.Typ[k])
		}
	case 'b':
		yes = boollike(v) && (format || v.c != nil || same(v, boolean))
	case 'd':
		yes = special(v) == "date" || named(v.t, "time", "Time")
	case 'O':
		yes = v.nilValue || stringlike(v)
	case 'R', 'C':
		if special(v) == "object" || special(v) == "collection" {
			return OutcomeValid
		}
		switch t := under(v.t).(type) {
		case *types.Map:
			if p == 'R' && !stringlike(typed(t.Key())) && !intlike(typed(t.Key())) {
				return OutcomeInvalid
			}
			return OutcomeValid
		case *types.Slice, *types.Array:
			return OutcomeValid
		}
		yes = p == 'R' && v.nilValue || p == 'C' && (number(v) || stringlike(v) || special(v) == "attributes")
		if s, ok := v.str(); p == 'C' && ok {
			yes = encode.IsNumeric(s)
		}
	case 'L':
		switch special(v) {
		case "html", "slot", "attributes", "object", "collection":
			return OutcomeValid
		}
		switch under(v.t).(type) {
		case *types.Map, *types.Slice, *types.Array:
			return OutcomeValid
		}
		yes = v.nilValue || stringlike(v)
	}
	if yes {
		return OutcomeValid
	}
	return OutcomeInvalid
}
func helperResult(r string) term {
	switch r {
	case "b":
		return boolean
	case "s":
		return text
	case "T":
		return term{t: text.t, tag: "translation"}
	case "h":
		return term{tag: "html"}
	case "d":
		return term{tag: "date"}
	case "c":
		return term{tag: "collection"}
	case "i":
		return integer
	case "l":
		return int64Term
	case "u":
		return typed(types.Typ[types.Uint32])
	case "n":
		return floating
	case "S":
		return typed(types.NewSlice(text.t))
	case "A":
		return typed(types.NewSlice(types.NewSlice(anyType)))
	case "L":
		return typed(types.NewSlice(anyType))
	case "B":
		return term{tag: "attributes"}
	case "E":
		return errorBag()
	}
	return dynamic
}

func (w *walker) collect(at span.Span, args []term) term {
	out := term{tag: "collection"}
	if len(args) == 0 || args[0].nilValue {
		out.items = []term{}
		return out
	}
	v := args[0]
	if special(v) == "collection" {
		return v
	}
	if v.isDynamic() {
		return out
	}
	key, elem := int64Term, v
	switch under(v.t).(type) {
	case *types.Array, *types.Slice, *types.Map:
		key, elem, _ = w.iterable(at, v, false)
		if key.bad {
			return invalid
		}
		if intlike(key) {
			key = int64Term
		}
	case *types.Pointer:
		// Collect wraps a pointer as a scalar unless the value itself is a collection.
	default:
		if special(v) == "object" {
			key, elem, _ = w.iterable(at, v, false)
			if intlike(key) {
				key = int64Term
			}
		} else if special(v) == "attributes" {
			key, elem = text, dynamic
		}
	}
	out.key, out.elem, out.fields, out.items = &key, &elem, v.fields, v.items
	return out
}

func (w *walker) collectionCall(at span.Span, fn term, args []term) term {
	h := fn.fn
	name := strings.SplitN(h.name, ":", 2)[1]
	v := term{tag: "collection"}
	argv := args
	if strings.HasPrefix(h.name, "arr:") {
		v = w.collect(at, args[:1])
		argv = args[1:]
	} else if fn.elem != nil {
		v = *fn.elem
	}
	switch name {
	case "wrap", "from", "make", "collect", "all", "to_base", "to_array", "json_serialize", "reverse", "rev":
		if fn.elem == nil && !strings.HasPrefix(h.name, "arr:") {
			return w.collect(at, args[:min(1, len(args))])
		}
		return v
	case "empty":
		return v
	case "map", "transform":
		if len(argv) == 0 {
			return w.err(at, "argument", "%s requires a callback", name)
		}
		if argv[0].isDynamic() {
			return v
		}
		key, item := dynamic, dynamic
		if v.key != nil {
			key = *v.key
		}
		if v.elem != nil {
			item = *v.elem
		}
		f := argv[0]
		var out term
		switch {
		case f.closure != nil:
			out = w.callClosure(at, f, []term{item, key}, true)
		case under(f.t) != nil:
			sig, ok := under(f.t).(*types.Signature)
			if !ok {
				return w.err(at, "argument", "%s requires a callback", name)
			}
			if sig.Params().Len() > 2 || sig.Variadic() || sig.Params().Len() > 0 && contextType(sig.Params().At(0).Type()) {
				return w.err(at, "argument", "%s callback signature is not supported", name)
			}
			out = w.invoke(at, f, []term{item, key}[:sig.Params().Len()])
		default:
			return w.err(at, "argument", "%s requires a callback", name)
		}
		if out.bad {
			return out
		}
		v.elem = &out
		v.items = nil
		v.fields = nil
		return v
	case "join":
		if len(v.items) == 1 {
			return w.materialize(at, v.items[0])
		}
		if v.items == nil && v.elem != nil && !same(*v.elem, text) {
			return dynamic
		}
		if v.items == nil && v.elem == nil {
			return dynamic
		}
		for _, a := range argv[:min(2, len(argv))] {
			if !a.isDynamic() && !displayable(a) {
				return w.err(at, "argument", "join glue must be displayable")
			}
		}
	case "get", "offset_get":
		if len(argv) > 0 {
			if s, ok := argv[0].str(); ok && v.fields != nil {
				if f, ok := v.fields[s]; ok {
					return f
				}
			}
			if i, ok := argv[0].count(); ok && i >= 0 && i < int64(len(v.items)) && v.fields == nil {
				return v.items[i]
			}
		}
	}
	if h.result == "c" {
		return term{tag: "collection"}
	}
	return helperResult(h.result)
}

const collectionNames = "add after all average avg before chunk chunk_by chunk_while collapse " +
	"collapse_with_keys collect combine concat contains contains_key contains_many_items contains_one_item contains_strict count " +
	"count_by cross_join diff diff_assoc diff_assoc_using diff_keys diff_keys_using diff_using doesnt_contain doesnt_contain_strict " +
	"dot duplicates duplicates_strict ensure every except except_values filter first first_or_fail " +
	"first_where flat_map flatten flip for_page forget get get_or_put group_by has " +
	"has_any has_many has_sole implode intersect intersect_assoc intersect_assoc_using intersect_by_keys intersect_using is_empty " +
	"is_not_empty join json_serialize key_by keys last len map map_spread map_to_dictionary " +
	"map_to_groups map_with_keys max median merge merge_recursive min mode multiply nth " +
	"offset_exists offset_get offset_set offset_unset only only_values pad partition percentage pipe " +
	"pipe_through pluck pop prepend pull push put reduce reduce_spread reduce_with_keys " +
	"reject replace replace_recursive rev reverse search select shift skip skip_until " +
	"skip_while slice sliding sole some sort sort_by sort_by_desc sort_desc sort_keys " +
	"sort_keys_desc sort_keys_using splice split split_in sum take take_until take_while tap " +
	"to_array to_base to_json to_pretty_json transform undot union unique unique_strict unless " +
	"unless_empty unless_not_empty unshift value values when when_empty when_not_empty where where_between " +
	"where_by where_in where_in_strict where_instance_of where_not_between where_not_in where_not_in_strict where_not_null where_null where_strict " +
	"zip"

const arrayNames = "accessible add array arrayable boolean divide except exists float forget " +
	"from get has has_all has_any integer is_assoc is_list prepend_keys_with pull " +
	"push query set sort sort_desc sort_recursive sort_recursive_desc string to_css_classes to_css_styles " +
	"where_not_null wrap"
