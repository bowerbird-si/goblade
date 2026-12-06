package collections

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/testfixture"
	"github.com/bowerbird-si/goblade/internal/value"
)

func TestLaravel13(t *testing.T) {
	file := testfixture.Path(t, filepath.Join("..", "..", "..", "oxblade", "conformance"), "collections", "laravel13.jsonl")
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	total, executed, passed := 0, 0, 0
	counts := map[string]int{}
	for sc.Scan() {
		total++
		var row struct {
			Surface, Method, Error string
			Input, Expected        json.RawMessage
			Args                   []json.RawMessage
		}
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			t.Fatalf("row %d: %v", total, err)
		}
		counts[row.Surface]++
		t.Run(fmt.Sprintf("%03d_%s_%s", total, row.Surface, row.Method), func(t *testing.T) {
			executed++
			defer func() {
				if !t.Failed() && !t.Skipped() {
					passed++
				}
			}()
			in, err := DecodeJSON(string(row.Input), nil)
			if err != nil {
				t.Fatal(err)
			}
			b := budget.New(budget.Limits{MaxWork: 1 << 20})
			var a []any
			for _, raw := range row.Args {
				v, err := DecodeJSON(string(raw), nil)
				if err != nil {
					t.Fatal(err)
				}
				a = append(a, resolveCallback(t, v))
			}
			var r Result
			switch row.Surface {
			case "method":
				c, e := Collect(in, b)
				if e != nil {
					t.Fatal(e)
				}
				r, err = c.Invoke(row.Method, b, a...)
				switch row.Method {
				case "pull", "pop", "shift", "splice", "offset_set", "offset_unset", "get_or_put":
					r.Value = r.Receiver
				}
			case "arr":
				r, err = Arr(row.Method, in, b, a...)
				switch row.Method {
				case "set", "forget", "pull", "push":
					r.Value = r.Receiver
				}
			case "collection":
				r.Value, err = Static(row.Method, b, a...)
			default:
				t.Fatalf("unexpected surface %q", row.Surface)
			}
			if row.Error != "" {
				var op *Error
				if !errors.As(err, &op) || op.Class != row.Error {
					t.Fatalf("got %v, want %s", err, row.Error)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := value.Encode(value.Wrap(r.Value), b, encode.UnescapedUnicode|encode.UnescapedSlashes|encode.PreserveZeroFraction, false, false)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(row.Expected) {
				t.Fatalf("got  %s\nwant %s", got, row.Expected)
			}
		})
	}
	if err = sc.Err(); err != nil {
		t.Fatal(err)
	}
	if total != 290 || counts["method"] != 213 || counts["arr"] != 67 || counts["collection"] != 10 {
		t.Fatalf("unexpected fixture counts: %d (%v)", total, counts)
	}
	t.Logf("%d/%d executed fixtures passed (%d loaded: %d Collection methods, %d Arr helpers, %d Collection static helpers)", passed, executed, total, counts["method"], counts["arr"], counts["collection"])
}

func resolveCallback(t *testing.T, x any) any {
	c, ok := x.(*Collection)
	if !ok {
		return x
	}
	if name, ok := c.get(key{s: "$callback", str: true}); ok {
		return callbackFixture(t, name.(string))
	}
	d, err := build(nil, c.Len())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.entries {
		if err = d.put(e.k, resolveCallback(t, e.v)); err != nil {
			t.Fatal(err)
		}
	}
	return d.c
}

func callbackFixture(t *testing.T, name string) Callback {
	t.Helper()
	return func(a ...any) (any, error) {
		x, y, z := arg(a, 0), arg(a, 1), arg(a, 2)
		intOf := func(x any) int64 {
			k, e := keyOf(x)
			if e != nil || k.str {
				t.Fatalf("callback %s wants integer, got %T %v", name, x, x)
			}
			return k.n
		}
		strOf := func(x any) string {
			s, e := text(x, nil)
			if e != nil {
				t.Fatal(e)
			}
			return s
		}
		keys := func(k, v any) (any, error) { return New([]Entry{{Key: k, Value: v}}, nil) }
		switch name {
		case "positive":
			return intOf(x) > 0, nil
		case "even":
			return intOf(x)%2 == 0, nil
		case "key_b":
			return y == "b", nil
		case "twice":
			return intOf(x) * 2, nil
		case "plus_index", "add":
			return intOf(x) + intOf(y), nil
		case "pairs":
			return keys(y, intOf(x)*2)
		case "parity_groups":
			k := "even"
			if intOf(x)%2 != 0 {
				k = "odd"
			}
			return keys(k, x)
		case "around":
			return list(nil, x, -intOf(x))
		case "fold":
			return strOf(x) + strOf(z) + strOf(y), nil
		case "spread_fold":
			return list(nil, intOf(x)+intOf(z), intOf(y)+1)
		case "same_bucket":
			last, err := z.(*Collection).Call("last", nil)
			if err != nil {
				return nil, err
			}
			return equal(x, last, true, nil, 0)
		case "descending":
			return cmp(y, x, false, nil)
		case "case_insensitive":
			return strings.Compare(strings.ToLower(strOf(x)), strings.ToLower(strOf(y))), nil
		case "size":
			return int64(x.(*Collection).Len()), nil
		case "fallback":
			return "fallback", nil
		case "identity":
			return x, nil
		default:
			t.Fatalf("unknown fixture callback %q", name)
			return nil, nil
		}
	}
}
