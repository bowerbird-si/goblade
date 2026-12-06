package eval_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/expr"
	"github.com/bowerbird-si/goblade/internal/parser"
	"github.com/bowerbird-si/goblade/internal/span"
	"github.com/bowerbird-si/goblade/internal/value"
)

func parse(t testing.TB, src string) *ast.Expr {
	t.Helper()
	x, ds := expr.Parse(src, span.Span{File: 1, End: len(src)}, 0)
	if len(ds) != 0 {
		t.Fatalf("parse %q: %v", src, ds)
	}
	return x
}

func statements(t testing.TB, src string) []*ast.Stmt {
	t.Helper()
	q, ds := expr.ParseStatements(src, span.Span{File: 1, End: len(src)}, 0)
	if len(ds) != 0 {
		t.Fatalf("parse %q: %v", src, ds)
	}
	return q
}

func scope(data map[string]any) *eval.Scope {
	return eval.NewScope(data, eval.Options{StrictMissingKeys: true, Repanic: true})
}

func want(t testing.TB, s *eval.Scope, src string, expected any) {
	t.Helper()
	x, err := s.EvalWithRecover(parse(t, src))
	if err != nil || !reflect.DeepEqual(x.Unwrap(), expected) {
		t.Fatalf("%s = %v (%T), %v, want %v (%T)", src, x.Unwrap(), x.Unwrap(), err, expected, expected)
	}
}

func fails(t testing.TB, s *eval.Scope, src string, kind error) *eval.Error {
	t.Helper()
	_, err := s.EvalWithRecover(parse(t, src))
	var located *eval.Error
	if !errors.Is(err, kind) || !errors.As(err, &located) || located.Span.File != 1 || located.Span.End <= located.Span.Start {
		t.Fatalf("%s: got %v, want span and %v", src, err, kind)
	}
	return located
}

type count int64
type label string
type yes bool

func TestOperatorsAndConstants(t *testing.T) {
	s := scope(map[string]any{
		"c": count(10), "i": int64(10), "u": uint64(math.MaxUint64), "large": int64(9007199254740993),
		"f32": float32(1.25), "truth": yes(true), "text": label("a"), "min": int64(math.MinInt64),
	})
	for _, tc := range []struct {
		src  string
		want any
	}{
		{"nil", nil}, {"true", true}, {"false", false}, {"3 + 4 * 5", 23}, {"(3 + 4) * 5", 35},
		{"-+7", -7}, {"10 - 5 - 2", 3}, {"9 / 2", 4}, {"-9 % 2", -1}, {"1 / 2", 0},
		{"1.0 / 2", 0.5}, {"0x1.ep+2 + .5", 8.0}, {"0xFF + 1_000 + 0b10 + 0o10", 1265},
		{"10000000000000000000000000000 - 9999999999999999999999999999", 1},
		{"1e300 / 1e300", 1.0}, {"c + 1", count(11)}, {"-c", count(-10)}, {"f32 * 2", float32(2.5)},
		{"u - 1", uint64(math.MaxUint64 - 1)}, {"u == 18446744073709551615", true},
		{"large > 9007199254740992", true}, {"large == 9007199254740992", false},
		{"'ab' + \"c\"", "abc"}, {"text + 'b'", label("ab")}, {"'`' + `x`", "\x60x"},
		{"'a\\'b\\n\\xffλ'", "a'b\n\xffλ"}, {"'a' < 'b'", true}, {"'b' >= 'b'", true},
		{"'z' != 'b'", true}, {"0 <= 0.0", true}, {"2 > 3", false}, {"7 == 7.0", true},
		{"!truth", yes(false)}, {"truth && true", yes(true)}, {"!false || false && false", true},
		{"true ? 3 : 9", 3}, {"false ?: 9", 9}, {"truth ?: false", yes(true)},
		{"nil ?? nil ?? 7", 7}, {"0 ?? 7", 0}, {"!false == true", true},
		{"min % -1", int64(0)},
	} {
		t.Run(tc.src, func(t *testing.T) { want(t, s, tc.src, tc.want) })
	}
	for _, tc := range []struct {
		src  string
		kind error
	}{
		{"c + i", goblade.ErrRender}, {"c == i", goblade.ErrRender}, {"c + '2'", goblade.ErrType},
		{"'1' + 1", goblade.ErrType}, {"'1' - '1'", goblade.ErrType}, {"c + 1.5", goblade.ErrType},
		{"u + 1", goblade.ErrRender}, {"u * 2", goblade.ErrRender}, {"-u", goblade.ErrRender},
		{"min / -1", goblade.ErrRender}, {"min - 1", goblade.ErrRender}, {"-min", goblade.ErrRender},
		{"i / 0", goblade.ErrRender}, {"1 / 0", goblade.ErrType}, {"1 % 0", goblade.ErrType},
		{"f32 * 3e38", goblade.ErrRender}, {"true < true", goblade.ErrType},
		{"1 ? 2 : 3", goblade.ErrType}, {"true && 1", goblade.ErrType}, {"1 || true", goblade.ErrType},
		{"1e1000", goblade.ErrType}, {"1e2147483647", goblade.ErrLimit},
	} {
		t.Run(tc.src, func(t *testing.T) { fails(t, s, tc.src, tc.kind) })
	}
}

type contextKey struct{}
type example struct {
	Name string `blade:"label"`
	Any  any
}

func (e *example) Add(ctx context.Context, n count) (count, error) {
	if ctx.Value(contextKey{}) != "passed" {
		return 0, errors.New("context not injected")
	}
	if n == 0 {
		return 0, errors.New("cannot add zero")
	}
	return n + 1, nil
}

type nested struct{ Example *example }
type aliasedKey string
type numericKey uint64

func TestLookupCallsAndNils(t *testing.T) {
	obj := &example{Name: "Jane Van Placeholder", Any: (*example)(nil)}
	var calls int
	bag, err := goblade.NewAttributeBag(goblade.Attribute{Name: "id", Value: "save"})
	if err != nil {
		t.Fatal(err)
	}
	s := eval.NewScope(map[string]any{
		"user": obj, "nested": &nested{Example: obj}, "typedNil": (*example)(nil), "nilMap": map[string]string(nil),
		"items": []int{10, 20, 30}, "str": "abc", "present": map[string]any{"nil": nil, "zero": 0},
		"m": map[aliasedKey]string{"X": "yes"}, "big": map[numericKey]string{math.MaxUint64: "max"},
		"byName": map[string]example{"x": *obj}, "first": func() *example { calls++; return nil },
		"aria": bag, "panicFn": func() int { panic("not evaluated") },
		"variadic": func(prefix string, v ...count) count { return count(len(prefix)) + v[0] + v[1] },
	}, eval.Options{Context: context.WithValue(context.Background(), contextKey{}, "passed"), StrictMissingKeys: true, Repanic: true})
	for _, tc := range []struct {
		src  string
		want any
	}{
		{"user.Name", obj.Name}, {"user.label", obj.Name}, {"user.Add(4)", count(5)},
		{"nested.Example.Add(6)", count(7)}, {"m.X", "yes"}, {"m['X']", "yes"}, {"big[18446744073709551615]", "max"},
		{"typedNil == nil", true}, {"user.Any == nil", false}, {"user.Any ?? 'fallback'", "fallback"},
		{"nilMap == nil", true}, {"present['nil'] == nil", true}, {"present.zero ?? panicFn()", 0},
		{"'a' ?? panicFn()", "a"}, {"false && panicFn()", false}, {"true || panicFn()", true},
		{"true ? 2 : panicFn()", 2}, {"false ?: 2", 2}, {"first()?.Add(panicFn()) ?? 7", 7},
		{"typedNil?.Name.Label", nil}, {"present.missing.Name ?? 'fallback'", "fallback"},
		{"present['missing'] ?? 'fallback'", "fallback"}, {"unknown['x'].y ?? 10", 10},
		{"items[1]", 20}, {"items[:2]", []int{10, 20}}, {"items[1:]", []int{20, 30}}, {"items[1:2]", []int{20}},
		{"str[1]", byte('b')}, {"str[1:2]", "b"}, {"[4,5][0]", 4}, {"{'x':1, x:2, ['y']:3}.x", 2},
		{"variadic('x',2,3)", count(6)}, {"aria.Get('id')", "save"}, {"aria.id", "save"},
		{"aria.Has('id')", true}, {"aria.IsEmpty()", false}, {"aria.HTML()", goblade.TrustedHTML(`id="save"`)},
	} {
		t.Run(tc.src, func(t *testing.T) { want(t, s, tc.src, tc.want) })
	}
	if calls != 1 {
		t.Fatalf("receiver evaluated %d times", calls)
	}
	for _, tc := range []struct {
		src  string
		kind error
	}{
		{"present.missing", goblade.ErrMissingKey}, {"present['missing']", goblade.ErrMissingKey},
		{"user.name", goblade.ErrMissingKey}, {"byName.x.Add(4)", goblade.ErrMissingKey},
		{"user.Add(0)", goblade.ErrRender}, {"user.Add(4,5)", goblade.ErrRender}, {"user.Add('x')", goblade.ErrType},
		{"typedNil.Name", goblade.ErrRender}, {"items[-1]", goblade.ErrRender}, {"items[2:1]", goblade.ErrRender},
		{"items[3] ?? 2", goblade.ErrRender}, {"aria.GobladeAttributeAt(0)", goblade.ErrMissingKey},
		{"panicFn()", goblade.ErrRender},
	} {
		t.Run(tc.src, func(t *testing.T) { fails(t, s, tc.src, tc.kind) })
	}
	loose := eval.NewScope(map[string]any{"m": map[string]int{}}, eval.Options{Repanic: true})
	want(t, loose, "m.absent", nil)
	want(t, loose, "unknown.x", nil)
}

func TestBuiltinsCollectionsAndNamespaces(t *testing.T) {
	var seenCtx context.Context
	b := budget.New(budget.Limits{MaxWork: 30_000})
	ctx := context.WithValue(context.Background(), contextKey{}, "render")
	s := eval.NewScope(map[string]any{"panicFn": func() bool { panic("evaluated") }}, eval.Options{
		Context: ctx, Budget: b, StrictMissingKeys: true, Repanic: true,
		Namespaces: map[string]eval.Namespace{
			"str": {"twice": func(ctx context.Context, meter *budget.Budget, a []value.Value) (value.Value, error) {
				seenCtx = ctx
				if meter != b {
					return value.Value{}, errors.New("different budget")
				}
				return value.Add(a[0], a[0], meter)
			}},
		},
	})
	for _, tc := range []struct {
		src  string
		want any
	}{
		{"str.twice('hi')", "hihi"}, {"len('λ')", 2}, {"count([1,2])", 2}, {"len(collect())", 0},
		{"isset(0, false, '')", true}, {"isset(missing, panicFn())", false}, {"empty(missing.member)", true},
		{"empty([])", true}, {"empty('0')", false}, {"!isset(nil)", true},
		{"e('<&')", "&lt;&amp;"}, {"string(12)", "12"}, {"int('12')", 12}, {"int(-2.9)", -2},
		{"float(2)", 2.0}, {"float('2.5')", 2.5}, {"bool([])", false}, {"bool([0])", true},
		{"json(['<', nil])", `["\u003C",null]`}, {"json('<',0)", `"<"`}, {"js('<')", `'\u003C'`},
		{"json({['0']:1})", `{"0":1}`}, {"json({first:1,last:2,first:3})", `{"first":3,"last":2}`},
		{"json(0..'2.5')", "[0,1,2]"}, {"json(5..'2.5')", "[5,4,3]"},
		{"json(9007199254740992..'9007199254740994')", "[9007199254740992,9007199254740993,9007199254740994]"},
		{"json(range('08',12,2))", "[8,10,12]"}, {"json(range(0.25,1,0.25))", "[0.25,0.5,0.75,1]"},
		{"json(collect([5,2,3,4]).filter(func(x) => x > 2).map(func(x) => x * 2).sortBy(func(x) => x).values())", "[6,8,10]"},
		{"collect([1,2,3]).reduce(func(a,x) { return a + x }, 0)", 6},
		{"collection.times(2,func(x) => x * 2).last()", int64(4)},
		{"json(collection.range(1,3))", "[1,2,3]"},
		{"arr.get({x:1}, 'x')", 1},
	} {
		t.Run(tc.src, func(t *testing.T) { want(t, s, tc.src, tc.want) })
	}
	if seenCtx != ctx {
		t.Fatal("helper missing render context")
	}
	fails(t, s, "str.unknown('x')", goblade.ErrMissingKey)
	fails(t, s, "range(1,2,0)", goblade.ErrRender)
	fails(t, s, "1 .. 'not numeric'", goblade.ErrRender)
	fails(t, s, "int('2.3')", goblade.ErrRender)
}

func TestCodeAndLet(t *testing.T) {
	s := scope(map[string]any{"x": 100, "m": map[string]int{"x": 1}})
	src := `@let(x, y := 2, 1)
@code
x, y = y, x
y *= 3
y /= 2
y %= 2
y -= 1
if temp := 2; temp > 3 { x = 7 } else if temp == 2 { x += 2 } else { x = 4 }
for i := 0; i < 10; i++ {
	if i == 2 { continue }
	if i == 4 { break }
	x += i
}
for x < 10 { x++ }
for _, val := range [1, 2] { x += val }
for i := range 3 { x += i }
for k, _ := range "λA" { x += k }
switch n := x; n {
default: x = 0
case 17, 18: x = 40; break
case 19: x = 50
}
switch {
case y == 0: y = 9
default: y = 7
}
@endcode`
	tree, ds := parser.Parse(1, src, nil, 0, 0)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	for _, n := range tree.Nodes {
		if n.Name == "let" || n.Kind == ast.Code {
			if err := s.Exec(n.Steps); err != nil {
				t.Fatal(err)
			}
		}
	}
	want(t, s, "x", 40)
	want(t, s, "y", 9)
	fails(t, s, "temp", goblade.ErrMissingKey)
	fails(t, s, "i", goblade.ErrMissingKey)
	child := s.Child()
	if err := child.Exec(statements(t, "x := 8; x, z := 7, 3")); err != nil {
		t.Fatal(err)
	}
	want(t, child, "x", 7)
	want(t, s, "x", 40)
	other := scope(map[string]any{"x": 1})
	for _, src := range []string{"x = 2", "m['x'] = 7", "x := 2; x := 3", "z,z := 1,2", "return 1", "break", "continue"} {
		t.Run(src, func(t *testing.T) {
			if err := other.Child().Exec(statements(t, src)); !errors.Is(err, goblade.ErrType) {
				t.Fatalf("got %v, want ErrType", err)
			}
		})
	}
}

func TestClosuresAndIterationCells(t *testing.T) {
	s := scope(nil)
	if err := s.Exec(statements(t, `
x := 1
f := func(n) { x += n; return x }
x = 5
g := func(n) => n == 0 ? 1 : n * g(n - 1)
a := collect()
for i := 0; i < 3; i++ { a.push(func() => i) }
b := collect()
for key, item := range ({z:10, a:20}) { b.push(func() => key + string(item)) }
`)); err != nil {
		t.Fatal(err)
	}
	want(t, s, "f(2)", 7)
	want(t, s, "f(3)", 10)
	want(t, s, "x", 10)
	want(t, s, "g(6)", 720)
	want(t, s, "a.get(0)() + a.get(1)() * 10 + a.get(2)() * 100", 210)
	want(t, s, "b.get(0)() + b.get(1)()", "z10a20")
	fails(t, s, "f()", goblade.ErrRender)
	fails(t, s, "func(x,x) => x", goblade.ErrType)
}
