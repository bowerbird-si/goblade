package value

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
)

// ToEncodeValue projects a Go value to the encoder's closed value algebra.
// Projection charges source bytes, entry storage, and checks a minimum output
// lower bound for arrays. Only Encode consumes output, after exact sizing.
func ToEncodeValue(v Value, b *budget.Budget) (encode.JSONValue, error) {
	s := projection{traversal: traversal{b: b}}
	return s.walk(v, 0)
}

// Encode projects a value and emits PHP JSON or Laravel JS with the shared budget.
// Set output when the result is output, not when it is a template intermediate.
func Encode(v Value, b *budget.Budget, flags encode.JSONFlags, js, output bool) (string, error) {
	return EncodeDepth(v, b, flags, js, output, b.DataDepth())
}

// EncodeDepth applies a narrower encoding ceiling for an explicit directive depth.
func EncodeDepth(v Value, b *budget.Budget, flags encode.JSONFlags, js, output bool, depth int) (string, error) {
	s := projection{traversal: traversal{b: b}}
	tree, err := s.walk(v, 0)
	if err != nil {
		return "", err
	}
	reserve := func(n int) error {
		if err := b.ChargeWork(n); err != nil {
			return err
		}
		if output {
			return b.ChargeOutput(n)
		}
		return b.CheckOutput(n)
	}
	return encode.EncodeMetered(tree, flags, min(depth, b.DataDepth()), js, b.ChargeWork, reserve)
}

// ToFormatValue projects data for the formatting bridge with an aggregate
// collection ceiling, without assuming the intermediate is all emitted.
func ToFormatValue(v Value, b *budget.Budget) (encode.JSONValue, error) {
	s := projection{traversal: traversal{b: b}, formatting: true, entries: b.RemainingExpansion()}
	return s.walk(v, 0)
}

type projection struct {
	traversal
	lower      int
	formatting bool
	entries    int
}

func (s *projection) minimum(n int) error {
	if s.formatting {
		return nil
	}
	if n > int(^uint(0)>>1)-s.lower {
		return &budget.Error{Kind: budget.KindLimit, Resource: "output bytes"}
	}
	s.lower += n
	return s.b.CheckOutput(s.lower)
}

func (s *projection) string(x string) (encode.JSONValue, error) {
	// Flags may render numeric text as a short number, skip malformed bytes,
	// or replace the entire value; only the visitation cost is flag independent.
	if err := s.b.ChargeWork(len(x)); err != nil {
		return nil, err
	}
	return x, nil
}

func (s *projection) slots(n int) error {
	if s.formatting {
		if n > s.entries {
			return &budget.Error{Kind: budget.KindLimit, Resource: "formatting input items"}
		}
		s.entries -= n
	}
	if err := budget.CheckSlots(n, 64); err != nil {
		return err
	}
	return s.b.ChargeWork(n)
}

// Every ordinary entry emits at least one byte, even with numeric conversion
// or UTF-8 recovery. Object members that PHP suppresses are handled separately.
func (s *projection) arraySlots(n int) error {
	if err := s.minimum(n); err != nil {
		return err
	}
	return s.slots(n)
}

func (s *projection) walk(v Value, depth int) (encode.JSONValue, error) {
	if depth > 1024 || s.formatting && depth >= 512 {
		return nil, &budget.Error{Kind: budget.KindLimit, Resource: "data depth"}
	}
	if err := s.step(depth); err != nil {
		return nil, err
	}
	if v.IsNil() {
		return nil, nil
	}
	switch v.kind {
	case KindBool:
		return v.boolean(), nil
	case KindInt:
		return v.signed(), nil
	case KindUint:
		return v.unsigned(), nil
	case KindFloat:
		return v.floating(), nil
	case KindString:
		return s.string(v.string())
	case KindHTML:
		return s.string(v.Unwrap().(interface{ String() string }).String())
	case KindBytes:
		x := v.bytes()
		if err := s.b.ChargeWork(len(x)); err != nil {
			return nil, err
		}
		return string(x), nil
	}
	r := v.reflectValue()
	if r.Kind() == reflect.Interface {
		return s.walk(fromReflect(r.Elem()), depth+1)
	}
	id, err := s.enter(r)
	if err != nil {
		return nil, err
	}
	defer delete(s.active, id)
	if v.kind == KindCollection || v.kind == KindAttrs {
		n, _ := Len(v)
		if err := s.arraySlots(n); err != nil {
			return nil, err
		}
		out := make(encode.Array, 0, n)
		for i := 0; i < n; i++ {
			var k Value
			var x Value
			if v.kind == KindCollection {
				k, x = v.Unwrap().(Ordered).At(i)
			} else {
				name, item := v.Unwrap().(attributeView).GobladeAttributeAt(i)
				k, x = Wrap(name), Wrap(item)
			}
			text, err := Display(k, s.b)
			if err != nil {
				return nil, err
			}
			y, err := s.walk(x, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, encode.Entry{Key: text.String, Value: y})
		}
		if _, object := v.raw.(interface{ GobladeObject() }); object {
			return encode.Object(out), nil
		}
		return out, nil
	}
	switch r.Kind() {
	case reflect.Pointer:
		return s.walk(fromReflect(r.Elem()), depth+1)
	case reflect.Array, reflect.Slice:
		if err := s.arraySlots(r.Len()); err != nil {
			return nil, err
		}
		out := make(encode.Array, 0, r.Len())
		for i := 0; i < r.Len(); i++ {
			x, err := s.walk(fromReflect(r.Index(i)), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, encode.Entry{Key: strconv.Itoa(i), Value: x})
		}
		return out, nil
	case reflect.Map:
		if err := s.slots(r.Len()); err != nil {
			return nil, err
		}
		keys, err := sortedKeys(r, s.b)
		if err != nil {
			return nil, err
		}
		out := make(encode.Object, 0, len(keys))
		for _, k := range keys {
			key, err := Display(fromReflect(k), s.b)
			if err != nil {
				return nil, err
			}
			if len(key.String) > 0 && key.String[0] == 0 {
				continue
			}
			if err := s.minimum(1); err != nil {
				return nil, err
			}
			x, err := s.walk(fromReflect(r.MapIndex(k)), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, encode.Entry{Key: key.String, Value: x})
		}
		return out, nil
	case reflect.Struct:
		// Encode direct exported fields only. blade aliases are lookup names,
		// not extra JSON members. No reflection-based MarshalJSON calls.
		if err := s.slots(r.NumField()); err != nil {
			return nil, err
		}
		out := make(encode.Object, 0, r.NumField())
		for i := 0; i < r.NumField(); i++ {
			f := r.Type().Field(i)
			tag := f.Tag.Get("blade")
			if !f.IsExported() || tag == "-" || strings.HasPrefix(tag, "-,") {
				continue
			}
			if err := s.b.ChargeWork(len(f.Name)); err != nil {
				return nil, err
			}
			if err := s.minimum(1); err != nil {
				return nil, err
			}
			x, err := s.walk(fromReflect(r.Field(i)), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, encode.Entry{Key: f.Name, Value: x})
		}
		return out, nil
	}
	return nil, fmt.Errorf("cannot encode %T", v.raw)
}
