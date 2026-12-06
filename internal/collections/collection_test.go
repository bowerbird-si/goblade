package collections

import (
	"context"
	"errors"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

func TestOrderedKeysAndReceiverRebinding(t *testing.T) {
	c, err := New([]Entry{{Key: "01", Value: "first"}, {Key: 1, Value: "second"}, {Key: "1", Value: "replacement"}, {Key: "last", Value: nil}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	k, x := c.At(0)
	if k.Unwrap() != "01" || x.Unwrap() != "first" {
		t.Fatalf("first entry %v %v", k, x)
	}
	k, x = c.At(1)
	if k.Unwrap() != int64(1) || x.Unwrap() != "replacement" || c.Len() != 3 {
		t.Fatalf("in-place key replacement %v %v", k, x)
	}
	if x, ok, err := c.Lookup(value.Wrap("last"), nil); !ok || !x.IsNil() || err != nil {
		t.Fatalf("present nil lost %t %v", ok, err)
	}
	if yes, err := c.IsList(nil); err != nil || yes {
		t.Fatalf("associative collection is list: %t %v", yes, err)
	}
	if x, err := c.Call("isNotEmpty", nil); err != nil || x != true {
		t.Fatalf("camel-case operation %v %v", x, err)
	}
	result, err := c.Invoke("pull", nil, "01")
	if err != nil || result.Value != "first" || result.Receiver.Len() != 2 || c.Len() != 3 {
		t.Fatalf("pull %+v %v", result, err)
	}
	p, q := result.Receiver.At(0)
	if p.Unwrap() != int64(1) || q.Unwrap() != "replacement" {
		t.Fatalf("pull reordered keys %v %v", p, q)
	}
	shared := map[string]any{"n": 1}
	original, err := Collect([]map[string]any{shared}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = original.Invoke("put", nil, 0, "new"); err != nil {
		t.Fatal(err)
	}
	_, x = original.At(0)
	if x.Unwrap().(map[string]any)["n"] != 1 {
		t.Fatal("mutated caller-owned data")
	}
	largeIndex, err := New([]Entry{{Key: int64(math.MaxInt64), Value: "edge"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = largeIndex.Invoke("push", nil, "x"); err == nil {
		t.Fatal("implicit integer key wrapped")
	}
}

func TestSharedIterationAndExpansion(t *testing.T) {
	b := budget.New(budget.Limits{MaxIterations: 4, MaxExpansion: 4})
	c, err := Static("times", b, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.(*Collection).Call("first", b); err != nil {
		t.Fatal(err)
	}
	if _, err = c.(*Collection).Call("first", b); err == nil {
		t.Fatal("nested collection did not share iteration budget")
	}
	b = budget.New(budget.Limits{MaxExpansion: 2})
	c, err = Static("times", b, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.(*Collection).Call("multiply", b, 2); err == nil {
		t.Fatal("multiplication did not share expansion budget")
	}
}

func TestWorkBeforeCollectionAllocation(t *testing.T) {
	c, err := Static("times", nil, 10000)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 2<<20)
	jsonInput := `["` + long + `"]`
	longItems, err := Collect([]string{long, "b"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		run  func(*budget.Budget) error
	}{
		{"pad", func(b *budget.Budget) error { _, e := c.(*Collection).Call("pad", b, 90_000, 0); return e }},
		{"times", func(b *budget.Budget) error { _, e := Static("times", b, 90_000); return e }},
		{"range", func(b *budget.Budget) error { _, e := Static("range", b, 1, 90_000); return e }},
		{"multiply", func(b *budget.Budget) error { _, e := c.(*Collection).Call("multiply", b, 9); return e }},
		{"sort", func(b *budget.Budget) error { _, e := c.(*Collection).Call("sort", b); return e }},
		{"join", func(b *budget.Budget) error { _, e := longItems.Call("join", b, ","); return e }},
		{"join_repeated_glue", func(b *budget.Budget) error { _, e := c.(*Collection).Call("join", b, long); return e }},
		{"cartesian", func(b *budget.Budget) error { _, e := c.(*Collection).Call("crossJoin", b, []int{1, 2, 3}); return e }},
		{"json_source", func(b *budget.Budget) error { _, e := Static("fromJson", b, jsonInput); return e }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for range 4 {
				err := tc.run(budget.New(budget.Limits{MaxWork: 32, MaxIterations: 150_000}))
				var limit *budget.Error
				if !errors.As(err, &limit) || limit.Resource != "work" {
					t.Fatalf("expected work limit, got %v", err)
				}
			}
			runtime.ReadMemStats(&after)
			if diff := after.TotalAlloc - before.TotalAlloc; diff > 512<<10 {
				t.Fatalf("allocated %d bytes before rejecting", diff)
			}
		})
	}
}

func TestAdversarialInputs(t *testing.T) {
	c, err := Collect([]any{1, 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tiny := func() *budget.Budget { return budget.New(budget.Limits{MaxDataDepth: 8, MaxWork: 10_000}) }
	cyclic := map[string]any{}
	cyclic["x"] = cyclic
	nested, err := Collect([]any{cyclic}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"max_pad", func() error {
			_, e := c.Call("pad", budget.New(budget.Limits{MaxExpansion: math.MaxInt, MaxIterations: math.MaxInt}), math.MaxInt, 0)
			return e
		}},
		{"min_pad", func() error { _, e := c.Call("pad", tiny(), math.MinInt, 0); return e }},
		{"range_overflow", func() error { _, e := Static("range", tiny(), int64(math.MinInt64), int64(math.MaxInt64)); return e }},
		{"cycles", func() error { _, e := nested.Call("flatten", tiny()); return e }},
		{"zero_step", func() error { _, e := c.Call("sliding", tiny(), 1, 0); return e }},
		{"host_panic", func() error {
			_, e := c.Call("map", tiny(), Callback(func(...any) (any, error) { panic(1) }))
			return e
		}},
		{"missing_push_args", func() error { _, e := Arr("push", c, tiny()); return e }},
		{"json_depth", func() error {
			_, e := DecodeJSON(strings.Repeat("[", 30)+"0"+strings.Repeat("]", 30), tiny())
			return e
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); err == nil {
				t.Fatal("accepted adversarial input")
			}
		})
	}
	r, err := Static("range", nil, int64(9007199254740992), "9007199254740994")
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range []int64{9007199254740992, 9007199254740993, 9007199254740994} {
		_, x := r.(*Collection).At(i)
		if x.Unwrap() != w {
			t.Fatalf("precision loss: %v != %d", x.Unwrap(), w)
		}
	}
}

func TestTimesStopsWhenCallbackCancelsGeneration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := budget.New(budget.Limits{})
	b.SetContext(ctx)
	calls := 0
	_, err := Static("times", b, 100, Callback(func(a ...any) (any, error) {
		calls++
		if calls == 3 {
			cancel()
		}
		return a[0], nil
	}))
	if calls != 3 || !errors.Is(err, context.Canceled) {
		t.Fatalf("after %d callbacks got %v, want canceled after 3", calls, err)
	}
}

// cancelOnPoll lets the other generators reach their loop before cancellation
// without depending on scheduler timing or a sleep.
type cancelOnPoll struct {
	context.Context
	cancel context.CancelFunc
	polls  int
}

func (c *cancelOnPoll) Done() <-chan struct{} {
	c.polls++
	if c.polls == 5 {
		c.cancel()
	}
	return c.Context.Done()
}

func TestCollectionGeneratorsCheckCancellationDuringAppends(t *testing.T) {
	input, err := Collect([]int{1, 2, 3}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func(*budget.Budget) error{
		"times":         func(b *budget.Budget) error { _, err := Static("times", b, 100); return err },
		"integer range": func(b *budget.Budget) error { _, err := Static("range", b, 1, 100); return err },
		"float range":   func(b *budget.Budget) error { _, err := Static("range", b, 1.5, 100.5); return err },
		"pad":           func(b *budget.Budget) error { _, err := input.Invoke("pad", b, 100, nil); return err },
		"multiply":      func(b *budget.Budget) error { _, err := input.Invoke("multiply", b, 100); return err },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b := budget.New(budget.Limits{})
			b.SetContext(&cancelOnPoll{Context: ctx, cancel: cancel})
			if err := run(b); !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v, want context.Canceled", err)
			}
		})
	}
}
