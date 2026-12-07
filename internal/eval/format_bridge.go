//go:build !goblade_no_format

package eval

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"strconv"
	"time"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/value"
	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/carbon"
	"github.com/bowerbird-si/laravel-go-format/php"
)

// DefaultNamespaces returns the package-owned registrations for one render.
// Relative date operations share the same clock reading throughout the render.
func DefaultNamespaces() map[string]Namespace {
	return NamespacesAt(time.Now())
}

// NamespacesAt initializes the built-in helpers with one clock reading.
func NamespacesAt(instant time.Time) map[string]Namespace {
	now := carbon.FromTime(instant.UTC())
	return map[string]Namespace{
		"php": phpHelpers(now), "str": maps.Clone(strNamespace), "number": maps.Clone(numberNamespace),
		"carbon": carbonHelpers(now), "js": maps.Clone(jsNamespace),
	}
}

// These registries close over no render state and are never exposed for mutation.
var (
	strNamespace    = strHelpers()
	numberNamespace = numberHelpers()
	jsNamespace     = jsHelpers()
)

func (r *state) namespace(name string) (Namespace, bool) {
	if ns, ok := r.Namespaces[name]; ok {
		return ns, true
	}
	if !r.BuiltinNamespaces {
		return nil, false
	}
	switch name {
	case "str":
		return strNamespace, true
	case "number":
		return numberNamespace, true
	case "js":
		return jsNamespace, true
	case "php", "carbon":
		if r.clockNamespaces == nil {
			r.clockNamespaces = make(map[string]Namespace, 2)
		}
		ns := r.clockNamespaces[name]
		if ns == nil {
			now := carbon.FromTime(r.Clock.UTC())
			if name == "php" {
				ns = phpHelpers(now)
			} else {
				ns = carbonHelpers(now)
			}
			r.clockNamespaces[name] = ns
		}
		return ns, true
	}
	return nil, false
}

func (r *state) disabledNamespaceErr(string) error {
	return nil
}

var (
	int32Type = reflect.TypeFor[int32]()
	int64Type = reflect.TypeFor[int64]()
)

type formatCall struct{ b *budget.Budget }

func (c *formatCall) limits() format.Limits {
	return format.Limits{
		MaxOutputBytes:     min(c.b.RemainingOutput(), c.b.RemainingWork()),
		MaxCollectionItems: min(c.b.RemainingExpansion(), c.b.RemainingWork()),
	}
}

func formattingLimit(resource string) error {
	return &budget.Error{Kind: budget.KindLimit, Resource: resource}
}

// headroom is a preflight for helpers without a limit-aware API. Checked
// multiplication avoids both allocation-size overflows and work undercounts.
func (c *formatCall) headroom(n, factor int) error {
	if n < 0 || factor < 0 || factor != 0 && n > math.MaxInt/factor {
		return formattingLimit("formatting size")
	}
	n *= factor
	if n > c.b.RemainingWork() {
		return formattingLimit("work")
	}
	return c.b.CheckOutput(n)
}

func (c *formatCall) items(n int) error {
	if n > c.b.RemainingWork() {
		return formattingLimit("work")
	}
	return c.b.CheckExpansion(n)
}

// A zero growth bound denotes a scalar result or an adapter with its own preflight.
const checked = 0

type formatRegistry Namespace

func (r formatRegistry) add(name string, fn any, minArgs, maxArgs, growth int) {
	f := reflect.ValueOf(fn)
	t := f.Type()
	hasCall := t.NumIn() != 0 && t.In(0) == reflect.TypeFor[*formatCall]()
	first := 0
	if hasCall {
		first++
	}
	r[name] = func(ctx context.Context, b *budget.Budget, args []value.Value) (value.Value, error) {
		if err := b.CheckContext(ctx); err != nil {
			return value.Value{}, err
		}
		if len(args) < minArgs || maxArgs >= 0 && len(args) > maxArgs {
			return value.Value{}, typeError("invalid number of %s arguments", name)
		}
		if err := b.ChargeWork(len(args) + 1); err != nil {
			return value.Value{}, err
		}
		c := &formatCall{b}
		params := make([]reflect.Value, len(args)+first)
		if hasCall {
			params[0] = reflect.ValueOf(c)
		}
		bytes := 0
		for i, in := range args {
			pos := i + first
			target := t.In(min(pos, t.NumIn()-1))
			if t.IsVariadic() && pos >= t.NumIn()-1 {
				target = target.Elem()
			}
			n, err := formatInputBytes(in)
			if err != nil {
				return value.Value{}, err
			}
			if err := b.ChargeWork(n); err != nil {
				return value.Value{}, err
			}
			if n > math.MaxInt-bytes {
				return value.Value{}, formattingLimit("formatting input bytes")
			}
			bytes += n
			params[pos], err = c.argument(in, target)
			if err != nil {
				return value.Value{}, err
			}
		}
		if growth > 0 {
			if err := c.headroom(bytes, growth); err != nil {
				return value.Value{}, err
			}
		}
		out := f.Call(params)
		x := out[0].Interface()
		for _, result := range out[1:] {
			switch y := result.Interface().(type) {
			case error:
				if errors.Is(y, format.ErrLimitExceeded) {
					y = &budget.Error{Kind: budget.KindLimit, Resource: "formatting", Cause: y}
				}
				return value.Value{}, y
			case bool:
				if !y {
					x = false
				}
			}
		}
		return c.result(x)
	}
}

func formatInputBytes(v value.Value) (int, error) {
	switch v.Kind() {
	case value.KindString, value.KindHTML, value.KindBytes:
		return value.Len(v)
	default:
		return 0, nil
	}
}

func formatNumber(v reflect.Value) (format.PhpNumber, bool) {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return format.Int(v.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return format.Uint64(v.Uint()), true
	case reflect.Float32, reflect.Float64:
		return format.Float(v.Float()), true
	case reflect.String:
		return format.FromNumericString(v.String())
	}
	return format.PhpNumber{}, false
}

func (c *formatCall) argument(in value.Value, t reflect.Type) (reflect.Value, error) {
	if t == reflect.TypeFor[value.Value]() {
		return reflect.ValueOf(in), nil
	}
	if t == reflect.TypeFor[any]() {
		x, err := c.project(in)
		if err != nil || x == nil {
			return reflect.Zero(t), err
		}
		return reflect.ValueOf(x), nil
	}
	kind := in.Kind()
	if t == reflect.TypeFor[carbon.DateTime]() {
		switch in.DynamicType() {
		case t:
			return reflect.ValueOf(in.Unwrap()), nil
		case reflect.TypeFor[time.Time]():
			return reflect.ValueOf(carbon.FromTime(in.Unwrap().(time.Time))), nil
		}
	}
	var v reflect.Value
	switch kind {
	case value.KindInt, value.KindUint, value.KindFloat, value.KindBool, value.KindString, value.KindBytes:
		v = reflect.ValueOf(in.Unwrap())
	}
	if t == reflect.TypeFor[format.PhpNumber]() {
		if n, ok := formatNumber(v); ok {
			return reflect.ValueOf(n), nil
		}
	}
	out := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.String:
		switch in.Kind() {
		case value.KindString:
			out.SetString(v.String())
			return out, nil
		case value.KindBytes:
			out.SetString(string(v.Bytes()))
			return out, nil
		case value.KindHTML:
			out.SetString(in.Unwrap().(interface{ String() string }).String())
			return out, nil
		}
	case reflect.Bool:
		if in.Kind() == value.KindBool {
			out.SetBool(v.Bool())
			return out, nil
		}
	case reflect.Int, reflect.Int32, reflect.Int64:
		switch {
		case in.Kind() == value.KindInt && !out.OverflowInt(v.Int()):
			out.SetInt(v.Int())
			return out, nil
		case in.Kind() == value.KindUint && v.Uint() <= math.MaxInt64 && !out.OverflowInt(int64(v.Uint())):
			out.SetInt(int64(v.Uint()))
			return out, nil
		}
	case reflect.Uint32:
		switch {
		case in.Kind() == value.KindInt && v.Int() >= 0 && !out.OverflowUint(uint64(v.Int())):
			out.SetUint(uint64(v.Int()))
			return out, nil
		case in.Kind() == value.KindUint && !out.OverflowUint(v.Uint()):
			out.SetUint(v.Uint())
			return out, nil
		}
	case reflect.Float64:
		if n, ok := formatNumber(v); ok {
			out.SetFloat(n.Float64())
			return out, nil
		}
	}
	return reflect.Value{}, typeError("formatting argument of type %v cannot be used as %s", in.DynamicType(), t)
}

func (c *formatCall) project(v value.Value) (any, error) {
	if v.IsNil() {
		return nil, nil
	}
	switch v.Kind() {
	case value.KindString:
		return reflect.ValueOf(v.Unwrap()).String(), nil
	case value.KindBytes:
		return string(reflect.ValueOf(v.Unwrap()).Bytes()), nil
	case value.KindHTML:
		return v.Unwrap().(interface{ String() string }).String(), nil
	case value.KindInt:
		return reflect.ValueOf(v.Unwrap()).Int(), nil
	case value.KindUint:
		return reflect.ValueOf(v.Unwrap()).Uint(), nil
	case value.KindFloat:
		return reflect.ValueOf(v.Unwrap()).Float(), nil
	case value.KindBool:
		return reflect.ValueOf(v.Unwrap()).Bool(), nil
	}
	// Project into a closed value algebra before invoking PHP conversion. No
	// application MarshalJSON, AsPhpValue, or String methods cross this boundary.
	tree, err := value.ToFormatValue(v, c.b)
	if err != nil {
		return nil, err
	}
	return phpTree(tree, false), nil
}

func phpTree(x encode.JSONValue, preserveObjects bool) any {
	var entries []encode.Entry
	var object bool
	switch v := x.(type) {
	case encode.Array:
		entries = v
	case encode.Object:
		entries, object = v, preserveObjects
	default:
		return x
	}
	a := php.NewArray()
	if object {
		a = php.NewObject()
	}
	for i, e := range entries {
		k := php.StringKey(e.Key)
		if !object {
			k = php.KeyFromString(e.Key)
			// A projected list or ordered collection retains its indices.
			if e.Key == strconv.Itoa(i) {
				k = php.IntKey(int64(i))
			}
		}
		a.Insert(k, phpTree(e.Value, preserveObjects))
	}
	return a
}

func (c *formatCall) textSize(n int) error {
	if err := c.b.CheckOutput(n); err != nil {
		return err
	}
	return c.b.ChargeWork(n)
}

func (c *formatCall) result(x any) (value.Value, error) {
	switch v := x.(type) {
	case string:
		if err := c.textSize(len(v)); err != nil {
			return value.Value{}, err
		}
	case []byte:
		if err := c.textSize(len(v)); err != nil {
			return value.Value{}, err
		}
		x = string(v)
	case php.PhpValue:
		if v.Kind() == php.KindObject {
			if arr, ok := v.Interface().(*php.PhpArray); ok {
				return c.phpArrayResult(arr, true)
			}
		}
		out, err := c.result(v.Interface())
		if err == nil && v.Kind() == php.KindObject {
			obj, ok := out.Unwrap().(*collections.Collection)
			if ok {
				out = value.Wrap(phpDecodedObject{obj})
			}
		}
		return out, err
	case format.PhpNumber:
		if v.IsInt() {
			x = v.Int64()
		} else {
			x = v.Float64()
		}
	case *php.PhpArray:
		return c.phpArrayResult(v, php.Value(v).Kind() == php.KindObject)
	case []string:
		n := 0
		for _, s := range v {
			if len(s) > math.MaxInt-n {
				return value.Value{}, formattingLimit("formatting output bytes")
			}
			n += len(s)
		}
		if err := c.textSize(n); err != nil {
			return value.Value{}, err
		}
		if err := c.b.ChargeWork(len(v)); err != nil {
			return value.Value{}, err
		}
		if err := c.b.ChargeExpansion(len(v)); err != nil {
			return value.Value{}, err
		}
	}
	// Only the host's explicit trust boundary constructs trusted HTML. The
	// library's HTML-shaped output, including Markdown and JS, stays plain.
	return value.Wrap(x), nil
}

func (c *formatCall) phpArrayResult(v *php.PhpArray, isObject bool) (value.Value, error) {
	if err := c.items(v.Len()); err != nil {
		return value.Value{}, err
	}
	if err := c.b.ChargeWork(v.Len()); err != nil {
		return value.Value{}, err
	}
	entries := make([]collections.Entry, 0, v.Len())
	for _, e := range v.Entries() {
		item, err := c.result(e.Value)
		if err != nil {
			return value.Value{}, err
		}
		var k any = e.Key.String()
		if !isObject && e.Key.IsInt() {
			k = e.Key.Int64()
		}
		entries = append(entries, collections.Entry{Key: k, Value: item.Unwrap()})
	}
	out, err := collections.New(entries, c.b)
	if err == nil && isObject {
		return value.Wrap(phpDecodedObject{out}), nil
	}
	return value.Wrap(out), err
}

func badFormat(msg string) error { return fmt.Errorf("formatting: %s", msg) }
