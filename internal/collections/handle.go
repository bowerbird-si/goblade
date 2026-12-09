package collections

import (
	"fmt"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

// Handle is a render-scoped mutable PHP Collection handle.
// Copying a Handle copies the pointer so in-place mutations (put, push, add,
// prepend, unshift, forget, transform, and index writes) are visible across
// aliases and view boundaries within the same render, while inner snapshots
// remain immutable for re-entrancy-safe closure callbacks.
type Handle struct {
	c *Collection
}

var _ value.Ordered = (*Handle)(nil)

// GobladePHPCollection marks render-scoped PHP collection handles for truthiness,
// JSON display, and identity comparisons.
func (*Handle) GobladePHPCollection() {}

// NewHandle wraps an immutable collection snapshot in a fresh mutable handle.
func NewHandle(c *Collection) *Handle {
	if c == nil {
		c = &Collection{}
	}
	return &Handle{c: c}
}

// EmptyHandle constructs a fresh empty PHP collection handle.
func EmptyHandle() *Handle { return &Handle{c: &Collection{}} }

// CollectHandle mints a fresh PHP collection handle from input. When input is
// already a *Handle, it shallow-copies its entries (preserving inner *Handle
// pointers) so outer writes stay independent while inner handles remain shared.
func CollectHandle(input any, b *budget.Budget) (*Handle, error) {
	if input == nil {
		return EmptyHandle(), nil
	}
	if h, ok := input.(*Handle); ok {
		snap := h.Snapshot()
		cp, err := snap.copy(b, snap.entries, false)
		if err != nil {
			return nil, err
		}
		return &Handle{c: cp}, nil
	}
	col, err := Collect(input, b)
	if err != nil {
		return nil, err
	}
	return &Handle{c: col}, nil
}

// WrapHandle implements Collection::wrap returning a fresh PHP collection handle.
func WrapHandle(input any, b *budget.Budget) (*Handle, error) {
	if input == nil {
		return EmptyHandle(), nil
	}
	if h, ok := input.(*Handle); ok {
		return CollectHandle(h, b)
	}
	col, err := Collect(input, b)
	if err != nil {
		return nil, err
	}
	return &Handle{c: col}, nil
}

// Snapshot returns the current immutable *Collection backing h.
func (h *Handle) Snapshot() *Collection {
	if h == nil || h.c == nil {
		return &Collection{}
	}
	return h.c
}

// Len returns the number of entries in the handle.
func (h *Handle) Len() int { return h.Snapshot().Len() }

// At returns the entry at position i.
func (h *Handle) At(i int) (value.Value, value.Value) { return h.Snapshot().At(i) }

// Lookup resolves a key on the handle using collection key rules.
func (h *Handle) Lookup(k value.Value, b *budget.Budget) (value.Value, bool, error) {
	return h.Snapshot().Lookup(k, b)
}

// Invoke runs a Laravel Collection method on a PHP collection handle.
// Mutators update h in place and return h (or the popped/shifted element);
// pure collection-returning methods return fresh *Handle instances; all()
// returns a plain *Collection preserving inner handles; toArray() recursively
// converts nested handles to plain *Collection snapshots with cycle guards.
func (h *Handle) Invoke(name string, b *budget.Budget, args ...any) (Result, error) {
	if h == nil {
		return Result{}, fmt.Errorf("cannot call method on nil collection handle")
	}
	norm := normalize(name)
	snap := h.Snapshot()
	switch norm {
	case "all":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		return Result{Value: snap}, nil
	case "to_array":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		out, err := handleToArray(snap, b, map[*Handle]bool{h: true}, 0)
		return Result{Value: out}, err
	case "collect", "to_base":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		cp, err := snap.copy(b, snap.entries, false)
		if err != nil {
			return Result{}, err
		}
		return Result{Value: &Handle{c: cp}}, nil
	case "prepend":
		out, err := snap.Invoke(name, b, args...)
		if err != nil {
			return Result{}, err
		}
		if col, ok := out.Value.(*Collection); ok {
			h.c = col
			return Result{Value: h}, nil
		}
		return out, nil
	case "get_or_put":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		k, err := chargedKey(arg(args, 0), b)
		if err != nil {
			return Result{}, err
		}
		if existing, found := snap.get(k); found {
			return Result{Value: existing}, nil
		}
		v, err := fallback(b, arg(args, 1))
		if err != nil {
			return Result{}, err
		}
		// Apply onto the latest snapshot so re-entrant mutations inside the callback survive.
		latest := h.Snapshot()
		out, err := latest.Invoke("put", b, arg(args, 0), v)
		if err != nil {
			return Result{}, err
		}
		if out.Receiver != nil {
			h.c = out.Receiver
		}
		return Result{Value: v}, nil
	case "pull":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		k, err := chargedKey(arg(args, 0), b)
		if err != nil {
			return Result{}, err
		}
		if _, found := snap.get(k); !found {
			// Do not overwrite h.c with the pre-callback snapshot if the fallback mutates h.
			v, err := fallback(b, arg(args, 1))
			return Result{Value: v}, err
		}
	case "tap":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		if _, err := call(b, arg(args, 0), h); err != nil {
			return Result{}, err
		}
		return Result{Value: h}, nil
	case "pipe":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		x, err := call(b, arg(args, 0), h)
		if err != nil {
			return Result{}, err
		}
		return Result{Value: x}, nil
	case "pipe_through":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		fs, err := Collect(arg(args, 0), b)
		if err != nil {
			return Result{}, err
		}
		var acc any = h
		for _, f := range fs.entries {
			if err := b.ChargeIteration(); err != nil {
				return Result{}, err
			}
			acc, err = call(b, f.v, acc)
			if err != nil {
				return Result{}, err
			}
		}
		return Result{Value: acc}, nil
	case "when", "unless", "when_empty", "when_not_empty", "unless_empty", "unless_not_empty":
		if err := b.ChargeWork(len(name)); err != nil {
			return Result{}, err
		}
		condition := arg(args, 0)
		whenFn, otherwiseFn := arg(args, 1), arg(args, 2)
		if norm != "when" && norm != "unless" {
			condition = (h.Len() == 0) == !strings.HasSuffix(norm, "not_empty")
			whenFn, otherwiseFn = arg(args, 0), arg(args, 1)
		} else if f, ok := callback(condition); ok {
			var err error
			condition, err = call(b, f, h)
			if err != nil {
				return Result{}, err
			}
		}
		fn := whenFn
		if truth(condition) == strings.HasPrefix(norm, "unless") {
			fn = otherwiseFn
		}
		if fn == nil {
			return Result{Value: h}, nil
		}
		x, err := call(b, fn, h, condition)
		if err != nil {
			return Result{}, err
		}
		if x == nil {
			return Result{Value: h}, nil
		}
		return Result{Value: x}, nil
	}

	groupLevels := 1
	if norm == "group_by" {
		if sel := arg(args, 0); compound(sel) {
			paths, err := Collect(sel, b)
			if err != nil {
				return Result{}, err
			}
			groupLevels = paths.Len()
		}
	}

	out, err := snap.Invoke(name, b, args...)
	if err != nil {
		return Result{}, err
	}
	if out.Receiver != nil {
		h.c = out.Receiver
		if out.Value == out.Receiver {
			return Result{Value: h}, nil
		}
		if !returnsHandleElement(norm, args) {
			if col, ok := out.Value.(*Collection); ok {
				return Result{Value: &Handle{c: col}}, nil
			}
		}
		return Result{Value: out.Value}, nil
	}

	switch norm {
	case "ensure":
		return Result{Value: h}, nil
	case "chunk", "chunk_while", "chunk_by", "split", "split_in", "sliding", "partition", "map_to_groups":
		if outer, ok := out.Value.(*Collection); ok {
			wrapped, err := wrapNestedHandleCollection(outer, b, 1)
			if err != nil {
				return Result{}, err
			}
			return Result{Value: wrapped}, nil
		}
	case "group_by":
		if outer, ok := out.Value.(*Collection); ok {
			wrapped, err := wrapNestedHandleCollection(outer, b, groupLevels)
			if err != nil {
				return Result{}, err
			}
			return Result{Value: wrapped}, nil
		}
	}
	if !returnsHandleElement(norm, args) {
		if col, ok := out.Value.(*Collection); ok {
			return Result{Value: &Handle{c: col}}, nil
		}
	}
	return Result{Value: out.Value}, nil
}

// returnsHandleElement reports whether norm returns an element/value directly
// (which may be a plain PHP array *Collection that must not be wrapped into a *Handle).
func returnsHandleElement(norm string, args []any) bool {
	switch norm {
	case "get", "offset_get", "value",
		"first", "last", "sole", "first_where", "first_or_fail", "before", "after",
		"reduce", "reduce_with_keys", "reduce_spread", "min", "max", "median", "mode",
		"pull", "get_or_put", "json_serialize":
		return true
	case "pop", "shift":
		return intArg(args, 0, 1) <= 1
	default:
		return false
	}
}

func wrapNestedHandleCollection(outer *Collection, b *budget.Budget, levels int) (*Handle, error) {
	if levels <= 0 {
		return &Handle{c: outer}, nil
	}
	d, err := build(b, outer.Len())
	if err != nil {
		return nil, err
	}
	for _, e := range outer.entries {
		if err := b.ChargeIteration(); err != nil {
			return nil, err
		}
		v := e.v
		if inner, ok := v.(*Collection); ok {
			if levels == 1 {
				v = &Handle{c: inner}
			} else {
				nested, err := wrapNestedHandleCollection(inner, b, levels-1)
				if err != nil {
					return nil, err
				}
				v = nested
			}
		}
		if err := d.put(e.k, v); err != nil {
			return nil, err
		}
	}
	return &Handle{c: d.c}, nil
}

func handleToArray(c *Collection, b *budget.Budget, active map[*Handle]bool, depth int) (*Collection, error) {
	if err := b.CheckCancellation(); err != nil {
		return nil, err
	}
	if err := b.CheckDataDepth(depth); err != nil {
		return nil, err
	}
	d, err := build(b, c.Len())
	if err != nil {
		return nil, err
	}
	for _, e := range c.entries {
		if err := b.ChargeIteration(); err != nil {
			return nil, err
		}
		if err := b.ChargeWork(len(e.k.s) + 1); err != nil {
			return nil, err
		}
		v, err := convertValueToArray(e.v, b, active, depth+1)
		if err != nil {
			return nil, err
		}
		if err := d.put(e.k, v); err != nil {
			return nil, err
		}
	}
	return d.c, nil
}

func convertValueToArray(v any, b *budget.Budget, active map[*Handle]bool, depth int) (any, error) {
	switch x := v.(type) {
	case *Handle:
		if x == nil {
			return &Collection{}, nil
		}
		if active[x] {
			return nil, fmt.Errorf("cyclic collection handle in toArray")
		}
		active[x] = true
		defer delete(active, x)
		return handleToArray(x.Snapshot(), b, active, depth)
	case *Collection:
		if x == nil {
			return &Collection{}, nil
		}
		return handleToArray(x, b, active, depth)
	default:
		return v, nil
	}
}

// SetKey mutates h in place at key k with value val.
func (h *Handle) SetKey(k, val any, b *budget.Budget) error {
	if h == nil {
		return fmt.Errorf("cannot write key on nil collection handle")
	}
	out, err := h.Snapshot().Invoke("put", b, k, val)
	if err != nil {
		return err
	}
	h.c = out.Receiver
	return nil
}

// Append appends val to h in place.
func (h *Handle) Append(val any, b *budget.Budget) error {
	if h == nil {
		return fmt.Errorf("cannot append to nil collection handle")
	}
	out, err := h.Snapshot().Invoke("push", b, val)
	if err != nil {
		return err
	}
	h.c = out.Receiver
	return nil
}

// SetPath walks nested PHP collection handles along keys and mutates the leaf
// handle in place. Attempting to write through a plain array/collection child
// returns an error matching PHP's "Indirect modification of overloaded element".
func (h *Handle) SetPath(keys []any, val any, appendLast bool, b *budget.Budget) error {
	cur := h
	walkCount := len(keys)
	if !appendLast {
		if walkCount == 0 {
			return fmt.Errorf("missing key for collection write")
		}
		walkCount--
	}
	for i := range walkCount {
		if err := b.CheckDataDepth(i); err != nil {
			return err
		}
		if err := b.ChargeWork(1); err != nil {
			return err
		}
		next, ok, err := cur.Lookup(value.Wrap(keys[i]), b)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("indirect modification of overloaded collection element")
		}
		child, ok := next.Unwrap().(*Handle)
		if !ok || child == nil {
			return fmt.Errorf("indirect modification of overloaded collection element")
		}
		cur = child
	}
	if appendLast {
		return cur.Append(val, b)
	}
	return cur.SetKey(keys[len(keys)-1], val, b)
}
