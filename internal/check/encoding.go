package check

import (
	"fmt"
	"go/types"
	"reflect"
	"strings"

	"github.com/bowerbird-si/goblade/internal/span"
)

func (w *walker) checkEncoding(at span.Span, args []term, directive bool) bool {
	if len(args) == 0 {
		return false
	}
	for i, arg := range args[1:] {
		status := helperArgument(arg, 'u', false)
		msg := "JSON flags must be an unsigned 32-bit mask"
		if directive {
			status = OutcomeValid
			msg = "JSON flags and depth must be nonnegative integers"
			if arg.isDynamic() {
				status = OutcomeDynamic
			} else if !intlike(arg) || arg.c != nil && !fits(arg.c, integer.t) || arg.c != nil && strings.HasPrefix(arg.c.ExactString(), "-") {
				status = OutcomeInvalid
			}
		}
		if arg.bad {
			return false
		}
		switch status {
		case OutcomeInvalid:
			w.err(at, "argument", "%s", msg)
			return false
		case OutcomeDynamic:
			name := "flags"
			if i > 0 {
				name = "depth"
			}
			w.deferSite(at, "argument-dynamic", "JSON "+name+" depends on runtime data")
		}
	}
	v := args[0]
	if v.bad {
		return false
	}
	switch encodable(v, map[types.Type]bool{}) {
	case OutcomeInvalid:
		w.err(at, "encoding", "%s cannot be encoded as JSON or JS", v)
		return false
	case OutcomeDynamic:
		if !v.isDynamic() {
			w.deferSite(at, "encoding-dynamic", fmt.Sprintf("encoding %s depends on runtime data", v))
		}
	}
	return true
}
func encodable(v term, seen map[types.Type]bool) Outcome {
	if v.isDynamic() {
		return OutcomeDynamic
	}
	if v.bad || v.closure != nil || v.fn != nil {
		return OutcomeInvalid
	}
	if displayable(v) {
		return OutcomeValid
	}
	if v.items != nil {
		out := OutcomeValid
		for _, x := range v.items {
			if o := encodable(x, seen); rank(o) > rank(out) {
				out = o
			}
		}
		return out
	}
	switch special(v) {
	case "object", "collection":
		if v.elem != nil {
			return encodable(*v.elem, seen)
		}
		return OutcomeDynamic
	}
	if v.t == nil {
		return OutcomeDynamic
	}
	if seen[v.t] {
		return OutcomeValid
	}
	seen[v.t] = true
	defer delete(seen, v.t)
	switch t := under(v.t).(type) {
	case *types.Pointer:
		return encodable(typed(t.Elem()), seen)
	case *types.Slice:
		return encodable(typed(t.Elem()), seen)
	case *types.Array:
		if t.Len() == 0 {
			return OutcomeValid
		}
		return encodable(typed(t.Elem()), seen)
	case *types.Map:
		if key := typed(t.Key()); !stringlike(key) && !intlike(key) {
			return OutcomeInvalid
		}
		return encodable(typed(t.Elem()), seen)
	case *types.Struct:
		out := OutcomeValid
		for i := 0; i < t.NumFields(); i++ {
			f := t.Field(i)
			tag, _, _ := strings.Cut(reflect.StructTag(t.Tag(i)).Get("blade"), ",")
			if !f.Exported() || tag == "-" {
				continue
			}
			if o := encodable(typed(f.Type()), seen); rank(o) > rank(out) {
				out = o
			}
		}
		return out
	default:
		return OutcomeInvalid
	}
}
