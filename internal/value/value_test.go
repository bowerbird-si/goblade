package value_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/value"
)

var W = value.Wrap

type Count int64
type ByteString []byte
type hidden struct{ Public string }
type Promoted struct {
	Name string `blade:"alias"`
}
type Embedded struct {
	*Promoted
	hidden
	Private string `blade:"-"`
	Other   string `json:"lower"`
}
type Alt struct {
	Alt string `blade:"alias"`
}
type Ambiguous struct {
	Promoted
	Alt
}
type Shadowed struct {
	Embedded
	Name string
}
type Chain struct{ Next *Chain }
type Receiver struct {
	Ready  bool
	hidden bool
}

func (v Receiver) Get() bool { return v.Ready && !v.hidden }
func (v *Receiver) Read(ctx context.Context, extra string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return extra, nil
}

//lint:ignore U1000 This method must exist to exercise reflection visibility.
func (v Receiver) forbidden()           {}
func (v Receiver) Invalid() (int, bool) { return 1, true }
func (v Receiver) Panic() int           { panic("boom") }

type Holder struct {
	V Receiver
	I any
}

func TestScalarSemantics(t *testing.T) {
	b := budget.New(budget.Limits{})
	for _, x := range []any{nil, false, 0, uint64(0), 0.0, "", []int{}, map[string]int{}, (*Chain)(nil), []byte(nil)} {
		if value.IsTruthy(W(x)) || !value.IsEmpty(W(x)) {
			t.Errorf("%T(%v) should be empty", x, x)
		}
	}
	for _, x := range []any{"0", " ", true, Count(1), []int{0}, map[string]int{"x": 0}} {
		if !value.IsTruthy(W(x)) {
			t.Errorf("%T(%v) should be truthy", x, x)
		}
	}
	typedNil := []int(nil)
	if r := W(typedNil).Unwrap(); reflect.TypeOf(r) != reflect.TypeOf(typedNil) || !W(r).IsNil() {
		t.Fatalf("lost typed nil: %T", r)
	}
	typedMap := map[string]any(nil)
	if r := W(typedMap).Unwrap(); reflect.TypeOf(r) != reflect.TypeOf(typedMap) || !W(r).IsNil() {
		t.Fatalf("lost typed nil map: %T", r)
	}
	for _, tc := range []struct {
		a, c, expected any
		op             func(value.Value, value.Value, *budget.Budget) (value.Value, error)
	}{
		{Count(math.MaxInt64), Count(1), Count(math.MinInt64), value.Add},
		{uint64(math.MaxUint64), uint64(1), uint64(0), value.Add},
		{int8(127), int8(1), int8(-128), value.Add},
		{int64(math.MinInt64), int64(-1), int64(math.MinInt64), value.Div},
		{7, 2, 3, value.Div}, {7, 2, 1, value.Mod}, {7, 2, 14, value.Mul}, {7, 2, 5, value.Sub},
		{"a", "b", "ab", value.Add},
	} {
		r, e := tc.op(W(tc.a), W(tc.c), b)
		if e != nil || r.Unwrap() != tc.expected {
			t.Errorf("%v and %v: got %v (%v), want %v", tc.a, tc.c, r.Unwrap(), e, tc.expected)
		}
	}
	for _, tc := range []struct {
		a, c any
		op   func(value.Value, value.Value, *budget.Budget) (value.Value, error)
	}{
		{Count(1), int64(1), value.Add}, {1, "2", value.Add}, {1, 0, value.Div}, {1.0, 0.0, value.Div}, {1, 0, value.Mod}, {1.0, 2.0, value.Mod},
	} {
		if _, e := tc.op(W(tc.a), W(tc.c), b); e == nil {
			t.Fatalf("accepted %T and %T", tc.a, tc.c)
		}
	}
	n, e := value.Neg(W(Count(7)), b)
	if e != nil || n.Unwrap() != Count(-7) {
		t.Fatalf("negation %v %v", n.Unwrap(), e)
	}
	_, e = value.Compare(W(1), W(int64(1)), b)
	if e == nil {
		t.Fatal("ordered mixed numeric types")
	}
	if n, e := value.Neg(W(0.0), b); e != nil || !math.Signbit(n.Unwrap().(float64)) {
		t.Fatalf("float negation lost negative zero: %v %v", n, e)
	}
	if x, e := value.Display(W(ByteString("bytes")), b); e != nil || x.String != "bytes" || x.Trusted {
		t.Fatalf("named byte display %v %v", x, e)
	}
	c, e := value.Compare(W(uint64(math.MaxUint64-1)), W(uint64(math.MaxUint64)), b)
	if e != nil || c != -1 {
		t.Fatalf("unsigned order: %d, %v", c, e)
	}
	c, e = value.Compare(W(int64(9007199254740992)), W(int64(9007199254740993)), b)
	if e != nil || c != -1 {
		t.Fatalf("large integer order %d, %v", c, e)
	}
}

func TestLookupAndMethods(t *testing.T) {
	b := budget.New(budget.Limits{})
	v := W(Embedded{Promoted: &Promoted{Name: "A"}, hidden: hidden{Public: "no"}, Private: "no", Other: "B"})
	for _, tc := range []struct{ name, want string }{
		{"Name", "A"}, {"alias", "A"}, {"Other", "B"}, {"lower", ""}, {"Private", ""}, {"Public", ""}, {"NameX", ""},
	} {
		x, ok, e := value.GetAttr(v, tc.name, b)
		if e != nil || ok != (tc.want != "") || (ok && x.Unwrap() != tc.want) {
			t.Errorf("%s: %v %t %v", tc.name, x.Unwrap(), ok, e)
		}
	}
	if _, _, e := value.GetAttr(W(Ambiguous{}), "alias", b); e == nil {
		t.Fatal("chose an ambiguous alias")
	}
	if _, _, e := value.GetAttr(W(Embedded{}), "Name", b); e == nil {
		t.Fatal("strict access through nil")
	}
	if _, ok, e := value.GetAttr(W(Embedded{}), "Name", b, true); e != nil || ok {
		t.Fatalf("safe selection %t %v", ok, e)
	}
	x, ok, e := value.GetAttr(W(Shadowed{Name: "shallow"}), "Name", b)
	if e != nil || !ok || x.Unwrap() != "shallow" {
		t.Fatalf("shadowing %v %v %v", x, ok, e)
	}
	for _, name := range []string{"Invalid", "forbidden", "Read"} {
		if _, ok, e := value.GetAttr(W(Receiver{}), name, b); e != nil || ok {
			t.Fatalf("exposed %s: %t %v", name, ok, e)
		}
	}
	for _, recv := range []value.Value{
		W(&Receiver{}), func() value.Value {
			r, _, err := value.GetAttr(W(&Holder{}), "V", b)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}(),
	} {
		f, ok, e := value.GetAttr(recv, "Read", b)
		if e != nil || !ok {
			t.Fatalf("missing addressable method %t %v", ok, e)
		}
		out, e := value.Call(context.Background(), f, []value.Value{W("hi")}, b)
		if e != nil || out.Unwrap() != "hi" {
			t.Fatalf("context method %v %v", out, e)
		}
		if _, e = value.Call(context.Background(), f, []value.Value{W(42)}, b); e == nil {
			t.Fatal("argument coercion")
		}
	}
	mapReceiver, _, _ := value.GetIndex(W(map[string]Receiver{"r": {}}), W("r"), b)
	if _, ok, e := value.GetAttr(mapReceiver, "Read", b); e != nil || ok {
		t.Fatalf("synthesized addressability for map element")
	}
	f, ok, e := value.GetAttr(W(Receiver{}), "Panic", b)
	if e != nil || !ok {
		t.Fatalf("panic method not resolved %v", e)
	}
	if _, e = value.Call(context.Background(), f, nil, b); e == nil {
		t.Fatal("host panic lost")
	}
	f = W(func(ns ...int) (int, error) { return len(ns), nil })
	out, e := value.Call(context.Background(), f, []value.Value{W(1), W(2)}, b)
	if e != nil || out.Unwrap() != 2 {
		t.Fatalf("variadic call: %v %v", out, e)
	}
}

func TestIndexSliceAndEquality(t *testing.T) {
	b := budget.New(budget.Limits{})
	v := W(map[string]any{"nil": nil, "typed": (*Chain)(nil), "slice": []int{1}})
	nilV, ok, e := value.GetIndex(v, W("nil"), b)
	if e != nil || !ok || !nilV.IsNil() {
		t.Fatalf("present nil lost %t %v", ok, e)
	}
	if _, ok, e = value.GetIndex(v, W("missing"), b); e != nil || ok {
		t.Fatalf("unexpected missing result %t %v", ok, e)
	}
	d, _, _ := value.GetIndex(v, W("typed"), b)
	if same, e := value.Equal(d, W(nil), b); e != nil || same {
		t.Fatalf("interface containing nil pointer equals nil: %t %v", same, e)
	}
	if same, e := value.Equal(W((*Chain)(nil)), W(nil), b); e != nil || !same {
		t.Fatalf("nil pointer not equal to nil: %t %v", same, e)
	}
	a, _, _ := value.GetIndex(v, W("slice"), b)
	if _, e := value.Equal(a, a, b); e == nil {
		t.Fatal("compared noncomparable dynamic values")
	}
	if same, e := value.Equal(a, W(map[int]int{}), b); e != nil || same {
		t.Fatalf("different dynamic types: %t %v", same, e)
	}
	if _, e := value.Equal(W(Holder{I: []int{1}}), W(Holder{I: []int{1}}), b); e == nil {
		t.Fatal("compared nested noncomparable interface")
	}
	got, err := value.Iter(W(map[int]string{10: "c", -1: "a", 2: "b"}), b)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range []int{-1, 2, 10} {
		if got[i].Key.Unwrap() != w {
			t.Fatalf("map order: %v", got)
		}
	}
	if _, e = value.Iter(W(map[bool]int{true: 1}), b); e == nil {
		t.Fatal("random iteration over unsupported map key")
	}
	if _, _, e = value.GetIndex(W(map[any]int{}), W([]int{}), b); e == nil {
		t.Fatal("accepted noncomparable map key")
	}
	lo, hi := W(1), W(3)
	s, e := value.Slice(W("four"), &lo, &hi, b)
	if e != nil || s.Unwrap() != "ou" {
		t.Fatalf("slice %v %v", s, e)
	}
	if _, e = value.Slice(W("four"), &hi, &lo, b); e == nil {
		t.Fatal("accepted reverse slice bounds")
	}
	if _, _, e = value.GetIndex(W([]byte("x")), W(uint64(math.MaxUint64)), b); e == nil {
		t.Fatal("overflowing index")
	}
}

func TestDepthCyclesAndSharedGraphs(t *testing.T) {
	m := map[string]any{}
	m["self"] = m
	s := make([]any, 1)
	s[0] = s
	p := &Chain{}
	p.Next = p
	for _, x := range []any{m, s, p} {
		if _, e := value.ToEncodeValue(W(x), budget.New(budget.Limits{})); e == nil || !strings.Contains(e.Error(), "cyclic") {
			t.Errorf("cycle %T: %v", x, e)
		}
	}
	var loop any
	loop = &loop
	if _, _, err := value.GetAttr(W(loop), "Name", nil); err == nil || !strings.Contains(err.Error(), "cyclic") {
		t.Fatalf("pointer/interface lookup cycle: %v", err)
	}
	nested := []any{[]any{[]any{true}}}
	for _, run := range []func(*budget.Budget) error{
		func(b *budget.Budget) error { _, e := value.ToEncodeValue(W(nested), b); return e },
		func(b *budget.Budget) error {
			p := &Embedded{Promoted: &Promoted{}}
			_, _, e := value.GetAttr(W(p), "Name", b)
			return e
		},
		func(b *budget.Budget) error {
			_, e := value.Equal(W([1][1][1][1]int{}), W([1][1][1][1]int{}), b)
			return e
		},
	} {
		var e *budget.Error
		if err := run(budget.New(budget.Limits{MaxDataDepth: 2})); !errors.As(err, &e) || e.Resource != "data depth" {
			t.Fatalf("depth error: %v", err)
		}
	}
	shared := map[string]any{"p": &Promoted{Name: "OK"}}
	flat, err := value.Encode(W([]any{shared, shared}), nil, 0, false, false)
	if err != nil || flat != "[{\"p\":{\"Name\":\"OK\"}},{\"p\":{\"Name\":\"OK\"}}]" {
		t.Fatalf("sharing got %s, %v", flat, err)
	}
	base := []any{nil, 5}
	base[0] = base[1:]
	if _, e := value.ToEncodeValue(W(base), nil); e != nil {
		t.Fatalf("overlapping slice is not cyclic: %v", e)
	}
}

func TestConcurrentDescriptors(t *testing.T) {
	type Concurrent struct{ Promoted }
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			b := budget.New(budget.Limits{})
			for range 20 {
				v, ok, e := value.GetAttr(W(&Concurrent{Promoted{"x"}}), "alias", b)
				if e != nil || !ok || v.Unwrap() != "x" {
					t.Errorf("descriptor lookup %v %v %v", v, ok, e)
				}
			}
		})
	}
	wg.Wait()
}

func TestEchoTrustAndBudget(t *testing.T) {
	b := budget.New(budget.Limits{MaxOutputBytes: 14})
	for _, tc := range []struct {
		input any
		raw   bool
		want  string
	}{{"<x>", false, "&lt;x&gt;"}, {goblade.TrustedHTML("<x>"), false, "<x>"}, {"xy", true, "xy"}} {
		got, e := value.Echo(W(tc.input), b, tc.raw)
		if e != nil || got != tc.want {
			t.Fatalf("echo %s, %v", got, e)
		}
	}
	if _, e := value.Echo(W("!"), b, true); e == nil {
		t.Fatal("echo exceeded shared output")
	}
	a, e := goblade.NewAttributeBag(goblade.Attribute{Name: "title", Value: `a"<&`})
	if e != nil {
		t.Fatal(e)
	}
	got, e := value.Echo(W(a), nil, false)
	if e != nil || got != `title="a&quot;&lt;&amp;"` {
		t.Fatalf("trusted attribute output %q, %v", got, e)
	}
	b = budget.New(budget.Limits{MaxOutputBytes: 2})
	if _, e = value.Encode(W("x"), b, 0, false, true); e == nil {
		t.Fatal("serialized bytes exceeded the shared output")
	}
	b = budget.New(budget.Limits{MaxOutputBytes: 3})
	if got, e = value.Encode(W("x"), b, 0, false, true); e != nil || got != `"x"` {
		t.Fatalf("JSON boundary %q %v", got, e)
	}
	if _, e = value.Echo(W("x"), b, false); e == nil {
		t.Fatal("JSON did not consume output allowance")
	}
}

func TestWorkBeforeValueAllocation(t *testing.T) {
	huge := strings.Repeat("0", 2<<20) + "1"
	bytes := []byte(huge)
	large := make([]int, 200_000)
	cold := reflect.New(reflect.StructOf([]reflect.StructField{{Name: "N", Type: reflect.TypeFor[int](), Tag: reflect.StructTag(`blade:"` + huge + `"`)}})).Elem().Interface()
	bag, e := goblade.NewAttributeBag(goblade.Attribute{Name: "title", Value: strings.Repeat(" ", 2<<20) + "x"})
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		name string
		run  func(*budget.Budget) error
	}{
		{"concat", func(b *budget.Budget) error { _, e := value.Add(W(huge), W("!"), b); return e }},
		{"display_bytes", func(b *budget.Budget) error { _, e := value.Display(W(bytes), b); return e }},
		{"echo", func(b *budget.Budget) error { _, e := value.Echo(W(huge), b, false); return e }},
		{"trim_attribute", func(b *budget.Budget) error { _, e := value.Echo(W(bag), b, false); return e }},
		{"numeric_json", func(b *budget.Budget) error {
			_, e := value.Encode(W(huge), b, encode.NumericCheck, false, true)
			return e
		}},
		{"js", func(b *budget.Budget) error { _, e := value.Encode(W([]any{huge}), b, 0, true, true); return e }},
		{"iter_slice", func(b *budget.Budget) error { _, e := value.Iter(W(large), b); return e }},
		{"cold_descriptor", func(b *budget.Budget) error { _, _, e := value.GetAttr(W(cold), "N", b); return e }},
		{"project_slice", func(b *budget.Budget) error { _, e := value.ToEncodeValue(W(large), b); return e }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for range 4 {
				err := tc.run(budget.New(budget.Limits{MaxWork: 64}))
				var limit *budget.Error
				if !errors.As(err, &limit) || limit.Resource != "work" {
					t.Fatalf("not rejected by work: %v", err)
				}
			}
			runtime.ReadMemStats(&after)
			if diff := after.TotalAlloc - before.TotalAlloc; diff > 512<<10 {
				t.Fatalf("allocated %d bytes before rejecting", diff)
			}
		})
	}
}
