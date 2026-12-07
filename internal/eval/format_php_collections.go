//go:build !goblade_no_format

package eval

import (
	"fmt"
	"math"
	"reflect"
	"strconv"

	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/value"
	"github.com/bowerbird-si/laravel-go-format/php"
	"github.com/bowerbird-si/laravel-go-format/str"
)

func phpCollections(r formatRegistry) {
	add := r.add
	add("array_filter", php.ArrayFilter, 1, 1, checked)
	add("array_values", php.ArrayValues, 1, 1, checked)
	add("array_keys", phpCollectionOp("keys"), 1, 1, checked)
	add("array_search", func(c *formatCall, needle, arr value.Value, strict ...bool) (any, error) {
		list, err := collections.Collect(arr.Unwrap(), c.b)
		if err != nil {
			return nil, err
		}
		return list.Call("search", c.b, needle.Unwrap(), optional(strict, 0, false))
	}, 2, 3, checked)
	add("array_slice", func(c *formatCall, in value.Value, offset int, opts ...value.Value) (any, error) {
		list, err := collections.Collect(in.Unwrap(), c.b)
		if err != nil {
			return nil, err
		}
		count := list.Len()
		lo := offset
		if lo < 0 {
			lo += count
		}
		lo = min(max(0, lo), count)
		hi := count
		if n := optional(opts, 0, value.Value{}); !n.IsNil() {
			r, err := c.argument(n, int64Type)
			if err != nil {
				return nil, err
			}
			if k := r.Int(); k < 0 {
				hi = max(lo, count+int(max(k, -int64(count))))
			} else {
				hi = lo + int(min(int64(count-lo), k))
			}
		}
		if err := c.items(hi - lo); err != nil {
			return nil, err
		}
		preserve := value.IsTruthy(optional(opts, 1, value.Value{}))
		entries := make([]collections.Entry, 0, hi-lo)
		index := 0
		for i := lo; i < hi; i++ {
			k, x := list.At(i)
			key := k.Unwrap()
			if !preserve && k.Kind() == value.KindInt {
				key = index
				index++
			}
			entries = append(entries, collections.Entry{Key: key, Value: x.Unwrap()})
		}
		return collections.New(entries, c.b)
	}, 2, 4, checked)
	add("array_fill", func(c *formatCall, start int64, n int, val value.Value) (any, error) {
		if n < 0 || n > 0 && start > math.MaxInt64-int64(n-1) {
			return nil, badFormat("invalid array_fill bounds")
		}
		if err := c.items(n); err != nil {
			return nil, err
		}
		entries := make([]collections.Entry, n)
		for i := range n {
			entries[i] = collections.Entry{Key: start + int64(i), Value: val.Unwrap()}
		}
		return collections.New(entries, c.b)
	}, 3, 3, checked)
	add("array_column", phpArrayColumn, 2, 3, checked)
	add("array_key_exists", func(c *formatCall, key, in value.Value) (bool, error) {
		_, found, err := phpOffset(c, in, key)
		return found, err
	}, 2, 2, checked)
	add("array_key", phpKey, 1, 1, checked)
	add("collection_chunk", phpCollectionOp("chunk"), 2, 3, checked)
	add("collection_pluck", phpCollectionOp("pluck"), 2, 3, checked)
	add("collection_implode", phpCollectionOp("implode"), 2, 3, checked)
	add("collection_join", phpCollectionOp("join"), 2, 3, checked)
	add("is_array", func(v value.Value) bool {
		_, object := v.Unwrap().(phpDecodedObject)
		return !object && (v.Kind() == value.KindCollection || v.Kind() == value.KindSlice || v.Kind() == value.KindMap)
	}, 1, 1, checked)
	add("is_string", func(v value.Value) bool { return v.Kind() == value.KindString }, 1, 1, checked)
	add("is_null", value.Value.IsNil, 1, 1, checked)
	add("json_decode", func(c *formatCall, s string, opts ...value.Value) (any, error) {
		assoc := value.IsTruthy(optional(opts, 0, value.Value{}))
		depth, mask := int64(c.b.DataDepth()), int64(0)
		for i, arg := range opts {
			if i == 0 {
				continue
			}
			n, err := c.argument(arg, int64Type)
			if err != nil {
				return nil, err
			}
			if i == 1 {
				depth = min(depth, n.Int())
			} else {
				mask = n.Int()
			}
		}
		if err := c.items(len(s)); err != nil {
			return nil, err
		}
		v, err := php.JSONDecodeWith(s, assoc, depth, php.JSONFlags(mask))
		if err != nil && php.JSONFlags(mask)&php.JSONThrowOnError == 0 {
			return nil, nil
		}
		return v, err
	}, 1, 4, checked)
	add("preg_match", func(pattern, s string) any {
		ok, err := str.IsMatch(pattern, s)
		if err != nil {
			return false
		}
		if ok {
			return 1
		}
		return 0
	}, 2, 2, checked)
}

func phpCollectionOp(name string) func(*formatCall, value.Value, ...value.Value) (any, error) {
	return func(c *formatCall, in value.Value, rest ...value.Value) (any, error) {
		list, err := collections.Collect(in.Unwrap(), c.b)
		if err != nil {
			return nil, err
		}
		args := make([]any, len(rest))
		for i, arg := range rest {
			args[i] = arg.Unwrap()
		}
		return list.Call(name, c.b, args...)
	}
}

func phpKey(v value.Value) (any, error) {
	switch v.Kind() {
	case value.KindString:
		k := php.KeyFromString(reflect.ValueOf(v.Unwrap()).String())
		if k.IsInt() {
			return int(k.Int64()), nil
		}
		return k.String(), nil
	case value.KindBool:
		if value.IsTruthy(v) {
			return 1, nil
		}
		return 0, nil
	case value.KindInt:
		return int(reflect.ValueOf(v.Unwrap()).Int()), nil
	case value.KindNil:
		return "", nil
	}
	return nil, fmt.Errorf("invalid PHP array key")
}

type phpDecodedObject struct{ *collections.Collection }

func (phpDecodedObject) GobladeObject() {}

// At exposes JSON object property names as strings, matching PHP stdClass
// iteration even for numeric property names like "2".
func (o phpDecodedObject) At(i int) (value.Value, value.Value) {
	k, v := o.Collection.At(i)
	if k.Kind() == value.KindInt {
		return value.Wrap(strconv.FormatInt(reflect.ValueOf(k.Unwrap()).Int(), 10)), v
	}
	return k, v
}

func phpArrayColumn(c *formatCall, rows, column value.Value, indices ...value.Value) (any, error) {
	input, err := value.Iter(rows, c.b)
	if err != nil {
		return nil, err
	}
	if err = c.items(len(input)); err != nil {
		return nil, err
	}
	idx := optional(indices, 0, value.Value{})
	result := php.NewArray()
	for _, row := range input {
		if err = c.b.ChargeIteration(); err != nil {
			return nil, err
		}
		item := row.Value
		compound := item.Kind() == value.KindCollection || item.Kind() == value.KindMap || item.Kind() == value.KindSlice
		if !column.IsNil() {
			if !compound {
				continue
			}
			x, ok, err := phpOffset(c, row.Value, column)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			item = x
		}
		data, err := c.project(item)
		if err != nil {
			return nil, err
		}
		if !idx.IsNil() && compound {
			key, ok, err := phpOffset(c, row.Value, idx)
			if err != nil {
				return nil, err
			}
			if ok {
				k, err := phpKey(key)
				if err != nil {
					return nil, err
				}
				switch n := k.(type) {
				case int:
					result.Insert(php.IntKey(int64(n)), data)
				case string:
					result.Insert(php.StringKey(n), data)
				}
				continue
			}
		}
		result.Append(data)
	}
	return result, nil
}
