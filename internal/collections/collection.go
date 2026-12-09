// Package collections implements ordered Laravel-shaped operations on render-local values.
package collections

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/value"
)

// Entry associates an integer or string key with a value.
type Entry struct{ Key, Value any }

type key struct {
	n   int64
	s   string
	str bool
}

func (k key) raw() any {
	if k.str {
		return k.s
	}
	return k.n
}
func (k key) text() string {
	if k.str {
		return k.s
	}
	return strconv.FormatInt(k.n, 10)
}

func keyOf(x any) (key, error) {
	switch x := x.(type) {
	case string:
		if len(x) <= 20 {
			if n, ok := encode.IntegerKey(x); ok {
				return key{n: n}, nil
			}
		}
		return key{s: x, str: true}, nil
	case int:
		return key{n: int64(x)}, nil
	case int64:
		return key{n: x}, nil
	case nil:
		return key{str: true}, nil
	case bool:
		if x {
			return key{n: 1}, nil
		}
		return key{}, nil
	case float64:
		if math.IsNaN(x) || x < math.MinInt64 || x >= -float64(math.MinInt64) {
			return key{}, fmt.Errorf("invalid numeric key")
		}
		return key{n: int64(x)}, nil
	}
	r := reflect.ValueOf(x)
	switch r.Kind() {
	case reflect.String:
		s := r.String()
		if len(s) <= 20 {
			if n, ok := encode.IntegerKey(s); ok {
				return key{n: n}, nil
			}
		}
		return key{s: s, str: true}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return key{n: r.Int()}, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if r.Uint() <= math.MaxInt64 {
			return key{n: int64(r.Uint())}, nil
		}
	}
	return key{}, fmt.Errorf("invalid collection key of type %T", x)
}

type record struct {
	k key
	v any
}

// Collection holds ordered entries. Transforms reuse or copy its storage and
// never mutate the supplied receiver or caller-owned Go containers.
type Collection struct {
	entries []record
	index   map[key]int
}

var _ value.Ordered = (*Collection)(nil)

// Len returns the number of entries.
func (c *Collection) Len() int {
	if c == nil {
		return 0
	}
	return len(c.entries)
}

// At returns an entry by position, or nil values outside the collection.
func (c *Collection) At(i int) (value.Value, value.Value) {
	if i < 0 || i >= c.Len() {
		return value.Value{}, value.Value{}
	}
	e := c.entries[i]
	return value.Wrap(e.k.raw()), value.Wrap(e.v)
}

// Lookup tests whether a collection key is present.
func (c *Collection) Lookup(k value.Value, b *budget.Budget) (value.Value, bool, error) {
	p, err := chargedKey(k.Unwrap(), b)
	if err != nil {
		return value.Value{}, false, err
	}
	x, ok := c.get(p)
	return value.Wrap(x), ok, nil
}
func (c *Collection) get(k key) (any, bool) {
	if c == nil {
		return nil, false
	}
	if c.index == nil {
		if !k.str && k.n >= 0 && k.n < int64(len(c.entries)) {
			return c.entries[k.n].v, true
		}
		return nil, false
	}
	i, ok := c.index[k]
	if !ok {
		return nil, false
	}
	return c.entries[i].v, true
}

// IsList reports whether the keys are 0, 1, … in insertion order.
func (c *Collection) IsList(b *budget.Budget) (bool, error) {
	if err := b.ChargeWork(c.Len()); err != nil {
		return false, err
	}
	if c == nil || c.index == nil {
		return true, nil
	}
	for i, e := range c.records() {
		if e.k != (key{n: int64(i)}) {
			return false, nil
		}
	}
	return true, nil
}

func (c *Collection) records() []record {
	if c == nil {
		return nil
	}
	return c.entries
}

func chargedKey(x any, b *budget.Budget) (key, error) {
	switch s := x.(type) {
	case string:
		if err := b.ChargeWork(len(s)); err != nil {
			return key{}, err
		}
		if len(s) <= 20 {
			if n, ok := encode.IntegerKey(s); ok {
				return key{n: n}, nil
			}
		}
		return key{s: s, str: true}, nil
	case int:
		return key{n: int64(s)}, nil
	case int64:
		return key{n: s}, nil
	}
	if r := reflect.ValueOf(x); r.Kind() == reflect.String {
		if err := b.ChargeWork(r.Len()); err != nil {
			return key{}, err
		}
	}
	return keyOf(x)
}

type builder struct {
	c      *Collection
	b      *budget.Budget
	next   int64
	hasInt bool
	dense  bool
}

func build(b *budget.Budget, n int) (*builder, error) {
	if err := b.CheckCancellation(); err != nil {
		return nil, err
	}
	if err := budget.CheckSlots(n, 64); err != nil {
		return nil, err
	}
	if err := b.ChargeWork(n); err != nil {
		return nil, err
	}
	if err := b.CheckExpansion(n); err != nil {
		return nil, err
	}
	return &builder{c: &Collection{entries: make([]record, 0, n)}, b: b, dense: true}, nil
}

func (d *builder) materializeIndex() {
	if d.c.index != nil {
		return
	}
	d.dense = false
	d.c.index = make(map[key]int, max(cap(d.c.entries), len(d.c.entries)+1))
	for i, e := range d.c.entries {
		d.c.index[e.k] = i
	}
}

func (d *builder) put(k key, v any) error {
	// All generator appends go through put, even with MaxWork disabled.
	if err := d.b.CheckCancellation(); err != nil {
		return err
	}
	if err := d.b.ChargeWork(1); err != nil {
		return err
	}
	if err := d.b.ChargeWork(len(k.s)); err != nil {
		return err
	}
	if d.dense {
		if !k.str && k.n == int64(len(d.c.entries)) {
			if err := d.b.ChargeExpansion(1); err != nil {
				return err
			}
			d.c.entries = append(d.c.entries, record{k, v})
			d.hasInt = true
			d.next = k.n
			if d.next < math.MaxInt64 {
				d.next++
			}
			return nil
		}
		if !k.str && k.n >= 0 && k.n < int64(len(d.c.entries)) {
			d.c.entries[k.n].v = v
			return nil
		}
		d.materializeIndex()
	}
	if i, ok := d.c.index[k]; ok {
		d.c.entries[i].v = v
		return nil
	}
	if err := d.b.ChargeExpansion(1); err != nil {
		return err
	}
	d.c.index[k] = len(d.c.entries)
	d.c.entries = append(d.c.entries, record{k, v})
	if !k.str && (!d.hasInt || k.n >= d.next) {
		d.hasInt = true
		d.next = k.n
		if d.next < math.MaxInt64 {
			d.next++
		}
	}
	return nil
}
func (d *builder) add(v any) error {
	if d.next == math.MaxInt64 {
		if _, ok := d.c.get(key{n: d.next}); ok {
			return &budget.Error{Kind: budget.KindLimit, Resource: "collection index"}
		}
	}
	return d.put(key{n: d.next}, v)
}

func (d *builder) keep(e record, reindex bool) error {
	if reindex && !e.k.str {
		return d.add(e.v)
	}
	return d.put(e.k, e.v)
}

// New creates a collection, replacing duplicate keys at their original position.
func New(entries []Entry, b *budget.Budget) (*Collection, error) {
	d, err := build(b, len(entries))
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		k, err := chargedKey(e.Key, b)
		if err != nil {
			return nil, err
		}
		if err = d.put(k, e.Value); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

// Collect borrows an existing ordered collection, snapshots Go slices and maps,
// and wraps everything else except nil in a single entry.
func Collect(x any, b *budget.Budget) (*Collection, error) {
	if c, ok := x.(*Collection); ok {
		if c == nil {
			return &Collection{}, nil
		}
		return c, nil
	}
	if h, ok := x.(*Handle); ok {
		return h.Snapshot(), nil
	}
	v := value.Wrap(x)
	if v.IsNil() {
		return &Collection{}, nil
	}
	switch v.Kind() {
	case value.KindSlice, value.KindBytes, value.KindMap, value.KindCollection:
		n, err := value.Len(v)
		if err != nil {
			return nil, err
		}
		if err = b.CheckExpansion(n); err != nil {
			return nil, err
		}
		items, err := value.Iter(v, b)
		if err != nil {
			return nil, err
		}
		d, err := build(b, len(items))
		if err != nil {
			return nil, err
		}
		for _, e := range items {
			k, err := chargedKey(e.Key.Unwrap(), b)
			if err != nil {
				return nil, err
			}
			if err = d.put(k, e.Value.Unwrap()); err != nil {
				return nil, err
			}
		}
		return d.c, nil
	default:
		d, err := build(b, 1)
		if err != nil {
			return nil, err
		}
		err = d.add(x)
		return d.c, err
	}
}

func compound(x any) bool {
	switch value.Wrap(x).Kind() {
	case value.KindSlice, value.KindBytes, value.KindMap, value.KindCollection:
		return true
	}
	return false
}

// Callback is a closure supplied by the evaluating renderer or a trusted host.
type Callback func(...any) (any, error)

// RenderCallback is a synchronous template closure. The collection owns the
// dispatch charge and depth frame, and passes its render budget to the closure.
type RenderCallback interface {
	InvokeCollection(*budget.Budget, ...any) (any, error)
}

type fastRenderCallback interface {
	RenderCallback
	ParamCount() int
	Invoke1(*budget.Budget, any) (any, error)
	Invoke2(*budget.Budget, any, any) (any, error)
}

func callback(x any) (any, bool) {
	switch f := x.(type) {
	case Callback:
		return f, f != nil
	case RenderCallback:
		return f, true
	default:
		return nil, false
	}
}

func callEntry(b *budget.Budget, x any, v any, k key) (out any, err error) {
	f, ok := callback(x)
	if !ok {
		return nil, fmt.Errorf("expected a collection callback")
	}
	if fn, ok := f.(fastRenderCallback); ok {
		n := fn.ParamCount()
		if n <= 2 {
			if err = b.ChargeWork(1); err != nil {
				return
			}
			if err = b.PushDepth(); err != nil {
				return nil, err
			}
			defer b.PopDepth()
			if n <= 1 {
				return fn.Invoke1(b, v)
			}
			return fn.Invoke2(b, v, k.raw())
		}
	}
	return call(b, x, v, k.raw())
}

func call(b *budget.Budget, x any, args ...any) (out any, err error) {
	f, ok := callback(x)
	if !ok {
		return nil, fmt.Errorf("expected a collection callback")
	}
	if err = b.ChargeWork(1); err != nil {
		return
	}
	if err = b.PushDepth(); err != nil {
		return nil, err
	}
	defer b.PopDepth()
	if fn, ok := f.(RenderCallback); ok {
		return fn.InvokeCollection(b, args...)
	}
	defer func() {
		if recover() != nil {
			out = nil
			err = fmt.Errorf("collection callback panicked")
		}
	}()
	return f.(Callback)(args...)
}

func fallback(b *budget.Budget, x any) (any, error) {
	if _, ok := callback(x); ok {
		return call(b, x)
	}
	return x, nil
}

func arg(a []any, i int) any {
	if i < 0 || i >= len(a) {
		return nil
	}
	return a[i]
}
func intArg(a []any, i, def int) int {
	if i >= len(a) {
		return def
	}
	k, err := keyOf(a[i])
	if err != nil || k.str || k.n > int64(math.MaxInt) || k.n < int64(math.MinInt) {
		return def
	}
	return int(k.n)
}
func boolArg(a []any, i int, def bool) bool {
	if i >= len(a) {
		return def
	}
	return truth(a[i])
}
func truth(x any) bool {
	switch s := x.(type) {
	case string:
		return s != "" && s != "0"
	}
	return value.IsTruthy(value.Wrap(x))
}
func text(x any, b *budget.Budget) (string, error) {
	switch x := x.(type) {
	case bool:
		if x {
			return "1", b.ChargeWork(1)
		}
		return "", nil
	}
	t, err := value.Display(value.Wrap(x), b)
	return t.String, err
}

// Error identifies a Laravel-shaped collection contract violation.
type Error struct{ Class string }

func (e *Error) Error() string { return e.Class }
func invalid() error           { return &Error{"InvalidArgumentException"} }
func missing() error           { return &Error{"Illuminate\\Support\\ItemNotFoundException"} }
func multiple() error          { return &Error{"Illuminate\\Support\\MultipleItemsFoundException"} }

// Result separates a method result from receiver rebinding for mutating methods.
type Result struct {
	Value    any
	Receiver *Collection
}

// Invoke applies a Laravel Collection method. A non-nil Receiver is a new
// receiver value for the evaluator to bind, not an in-place mutation.
func (c *Collection) Invoke(name string, b *budget.Budget, args ...any) (Result, error) {
	return invoke(c, false, name, b, args)
}

// Call applies a Collection method and returns its expression value.
func (c *Collection) Call(name string, b *budget.Budget, args ...any) (any, error) {
	r, e := c.Invoke(name, b, args...)
	return r.Value, e
}

// Arr applies an array helper. A receiver replacement is returned for Arr mutators.
func Arr(name string, input any, b *budget.Budget, args ...any) (Result, error) {
	if err := b.ChargeWork(len(name)); err != nil {
		return Result{}, err
	}
	name = normalize(name)
	switch name {
	case "accessible", "arrayable":
		return Result{Value: compound(input)}, nil
	case "wrap", "from":
		x, err := Collect(input, b)
		return Result{Value: x}, err
	}
	c, err := Collect(input, b)
	if err != nil {
		return Result{}, err
	}
	return invoke(c, true, name, b, args)
}

func normalize(s string) string {
	if s == "" {
		return s
	}
	if s[0] >= 'A' && s[0] <= 'Z' {
		s = strings.ToLower(s[:1]) + s[1:]
	}
	if !strings.ContainsAny(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		return s
	}
	var out strings.Builder
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			out.WriteByte('_')
			r += 'a' - 'A'
		}
		out.WriteRune(r)
	}
	return out.String()
}

func invoke(c *Collection, arr bool, name string, b *budget.Budget, a []any) (Result, error) {
	if c == nil {
		c = &Collection{}
	}
	if err := b.ChargeWork(len(name)); err != nil {
		return Result{}, err
	}
	name = normalize(name)
	if arr {
		r, handled, err := arrayOp(c, name, b, a)
		if handled {
			return r, err
		}
	}
	var x any
	var receiver *Collection
	var err error
	switch name {
	case "len", "count":
		x = c.Len()
	case "is_empty":
		x = c.Len() == 0
	case "is_not_empty":
		x = c.Len() != 0
	case "all", "collect", "to_base", "to_array", "json_serialize":
		x = c
	case "to_json", "to_pretty_json":
		flags := encode.JSONFlags(intArg(a, 0, 0))
		if name == "to_pretty_json" {
			flags |= encode.PrettyPrint
		}
		x, err = value.Encode(value.Wrap(c), b, flags, false, false)
	case "get", "offset_get", "has", "contains_key", "offset_exists", "has_any", "value":
		x, err = c.lookupOp(name, b, a)
	case "first", "last", "sole", "has_sole", "has_many", "first_where", "first_or_fail", "contains", "contains_strict", "doesnt_contain", "doesnt_contain_strict", "some", "contains_one_item", "contains_many_items", "every", "before", "after", "search", "percentage", "ensure",
		"filter", "where_by", "reject", "where", "where_strict", "where_null", "where_not_null", "where_in", "where_in_strict", "where_not_in", "where_not_in_strict", "where_between", "where_not_between", "where_instance_of", "partition":
		x, err = c.matchOp(name, b, a)
	case "keys", "values", "flip", "map", "transform", "map_spread", "map_with_keys", "map_to_dictionary", "map_to_groups", "flat_map", "pluck", "key_by", "group_by", "count_by", "select":
		x, err = c.mapOp(name, b, a)
		if err == nil && name == "transform" {
			receiver = x.(*Collection)
		}
	case "sum", "avg", "average", "min", "max", "median", "mode", "reduce", "reduce_with_keys", "reduce_spread", "pipe", "tap", "pipe_through", "when", "unless", "when_empty", "when_not_empty", "unless_empty", "unless_not_empty", "join", "implode":
		x, err = c.foldOp(name, b, a)
	case "sort", "sort_desc", "sort_by", "sort_by_desc", "sort_keys", "sort_keys_desc", "sort_keys_using", "unique", "unique_strict", "duplicates", "duplicates_strict", "reverse", "rev",
		"diff", "diff_using", "diff_assoc", "diff_keys", "diff_assoc_using", "diff_keys_using", "intersect", "intersect_using", "intersect_assoc", "intersect_by_keys", "intersect_assoc_using", "only", "except", "only_values", "except_values":
		x, err = c.orderOp(name, b, a)
	case "take", "take_until", "take_while", "skip", "skip_until", "skip_while", "slice", "for_page", "nth", "chunk", "chunk_while", "chunk_by", "split", "split_in", "sliding",
		"flatten", "collapse", "collapse_with_keys", "dot", "undot", "zip", "cross_join", "combine", "multiply", "pad", "concat", "merge", "merge_recursive", "replace", "replace_recursive", "union":
		x, err = c.shapeOp(name, b, a)
	case "prepend", "unshift", "push", "add", "put", "forget", "pull", "pop", "shift", "splice", "offset_set", "offset_unset", "get_or_put":
		x, receiver, err = c.mutate(name, b, a)
	default:
		err = fmt.Errorf("unknown collection operation %q", name)
	}
	if err != nil {
		return Result{}, err
	}
	return Result{Value: x, Receiver: receiver}, nil
}

func (c *Collection) copy(b *budget.Budget, es []record, reindex bool) (*Collection, error) {
	d, err := build(b, len(es))
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		if err = b.ChargeIteration(); err != nil {
			return nil, err
		}
		if err = d.keep(e, reindex); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

// Generate reserves slots and iterations before generating an ordered list.
func Generate(n int, b *budget.Budget, item func(int) (any, error)) (*Collection, error) {
	if err := b.ChargeIterations(n); err != nil {
		return nil, err
	}
	d, err := build(b, n)
	if err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		v, err := item(i)
		if err != nil {
			return nil, err
		}
		if err = d.add(v); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}
