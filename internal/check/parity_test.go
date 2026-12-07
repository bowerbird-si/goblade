package check

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/eval"
)

type Badge struct{ Label string }

func (b *Badge) PointerLabel() string { return b.Label }

type Guest struct {
	Badge
	Name string `blade:"display_name"`
	//lint:ignore U1000 exercised via reflection and type checker parity tests
	hidden string
	Score  int64
}

func (g Guest) Greeting(ctx context.Context, prefix string) (string, error) {
	if ctx == nil {
		panic("expected context injection")
	}
	return prefix + g.Name, nil
}
func (g Guest) Plain() string                               { return g.Name }
func (g Guest) Variadic(prefix string, times ...int) string { return prefix + g.Name }
func (Guest) Late(_ string, _ context.Context) string       { return "" }
func (Guest) Missing()                                      {}
func (Guest) Extra() (int, int, error)                      { return 0, 0, nil }
func (Guest) WrongSecond() (int, bool)                      { return 0, false }
func (Guest) Unsupported(_ chan int) string                 { return "" }

//lint:ignore U1000 exercised via reflection and type checker parity tests
func (Guest) hiddenMethod() string { return "" }

type contextImporter struct{}

func (contextImporter) Import(path string) (*types.Package, error) {
	p := types.NewPackage(path, "context")
	obj := types.NewTypeName(token.NoPos, p, "Context", nil)
	types.NewNamed(obj, types.NewInterfaceType(nil, nil).Complete(), nil)
	p.Scope().Insert(obj)
	p.MarkComplete()
	return p, nil
}
func model(t *testing.T) *types.Package {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "model.go", `package model
import "context"
type Badge struct {Label string}
func (*Badge) PointerLabel() string { panic("") }
type Guest struct { Badge; Name string `+"`blade:\"display_name\"`"+`; hidden string; Score int64 }
func (Guest) Greeting(context.Context, string) (string,error) { panic("") }
func (Guest) Plain() string { panic("") }
func (Guest) Variadic(string,...int) string { panic("") }
func (Guest) Late(string,context.Context) string { panic("") }
func (Guest) Missing() {}
func (Guest) Extra() (int,int,error) { panic("") }
func (Guest) WrongSecond() (int,bool) { panic("") }
func (Guest) Unsupported(chan int) string { panic("") }
func (Guest) hiddenMethod() string { panic("") }
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := types.Config{Importer: contextImporter{}}
	p, err := c.Check("fixture/model", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDispatchParity(t *testing.T) {
	guestType := model(t).Scope().Lookup("Guest").Type()
	strType, intType := types.Typ[types.String], types.Typ[types.Int]
	data := map[string]any{
		"guest":   Guest{Badge: Badge{"Gold"}, Name: "Jane", Score: 9},
		"person":  &Guest{Badge: Badge{"Gold"}, Name: "Jane", Score: 9},
		"people":  map[string]Guest{"a": {Name: "Jane"}},
		"guests":  []Guest{{Badge: Badge{"Gold"}, Name: "Jane"}},
		"names":   []string{"a", "b", "c"},
		"numbers": map[string]int64{"one": 1},
		"label":   "Jane",
		"flag":    true,
		"add":     func(s string, n int) string { return s },
		"word":    "hello",
		"badKeys": map[Guest]string{{Name: "Jane"}: "x"},
	}
	bindings := map[string]types.Type{
		"guest": guestType, "person": types.NewPointer(guestType),
		"people": types.NewMap(strType, guestType), "guests": types.NewSlice(guestType),
		"names": types.NewSlice(strType), "numbers": types.NewMap(strType, types.Typ[types.Int64]),
		"label": strType, "word": strType, "flag": types.Typ[types.Bool],
		"badKeys": types.NewMap(guestType, strType),
		"add": types.NewSignatureType(nil, nil, nil,
			types.NewTuple(types.NewVar(token.NoPos, nil, "s", strType), types.NewVar(token.NoPos, nil, "n", intType)),
			types.NewTuple(types.NewVar(token.NoPos, nil, "", strType)), false),
	}
	cases := []struct {
		name, src string
		valid     bool
	}{
		{"constant arithmetic", `{{ 1 / 2 }} {{ 1.0 / 2 }} {{ guest.Score + 1 }}`, true},
		{"go operators", `{{ flag && true }} {{ guest.Score >= 9 }} {{ "a" + "b" }}`, true},
		{"numeric range", `@foreach (i in 0..'2.5'){{ i }}@endforeach`, true},
		{"nil fallback", `{{ nil ?? "x" }} {{ person?.Name ?? "missing" }}`, true},
		{"ternary", `{{ flag ? "ok" : "no" }}`, true},
		{"fields tags and embedding", `{{ guest.Name }} {{ guest.display_name }} {{ guest.Label }}`, true},
		{"context and error result", `{{ guest.Greeting("Hi ") }}`, true},
		{"direct and variadic methods", `{{ guest.Plain() }} {{ guest.Variadic("Hi ", 1, 2) }}`, true},
		{"pointer method", `{{ person.PointerLabel() }}`, true},
		{"addressable slice element", `{{ guests[0].PointerLabel() }}`, true},
		{"index and slice", `{{ names[0] }} {{ names[1:][0] }} {{ word[0:2] }} {{ numbers["one"] }}`, true},
		{"literal collections", `{{ {a: 'one'}.a }} {{ [1,2][0] }}`, true},
		{"expression closure", `{{ (func(x) => x + 1)(2) }}`, true},
		{"statement closure", `{{ (func(x) { if x > 0 { return x + 1 }; return x })(2) }}`, true},
		{"let and code", `@let(x := 1)@code x += 2; x++ @endcode{{ x }}`, true},
		{"code range", `@code sum := 0; for _, x := range [1,2] { sum += x; continue } @endcode{{ sum }}`, true},
		{"template foreach", `@foreach (k, v in numbers){{ k }} {{ v + 1 }}@endforeach`, true},
		{"template range", `@for (i, n := range [1,2]){{ i }} {{ n }}@endfor`, true},
		{"template integer range unsupported", `@for (i := range 3){{ i }}@endfor`, false},
		{"template classic for", `@for (i := 0; i < 2; i++){{ i }}@endfor`, true},
		{"collection callback", `{{ collect([1,2]).map(func(x) => x * 2).count() }}`, true},
		{"collection times closure", `{{ collection.times(3, func(i) => i).count() }}`, true},
		{"collection times string count", `{{ collection.times("2").count() }}`, true},
		{"collection times string count with closure", `{{ collection.times("2", func(i) => i).count() }}`, true},
		{"collection times noncallable", `{{ collection.times(1, 7).count() }}`, false},
		{"collection times callback arity", `{{ collection.times(1, func(a, b) => a).count() }}`, false},
		{"collection invalid range", `{{ collection.range(1, 2, 0).count() }}`, false},
		{"collection invalid map keys", `{{ collection.wrap(badKeys).count() }}`, false},
		{"collection valid json", `{{ collection.fromJson("[1, 2]").count() }}`, true},
		{"collection invalid json", `{{ collection.fromJson("not JSON").count() }}`, false},
		{"collection factories", `{{ collect().count() }} {{ collection.make(names).count() }} {{ arr.join(names, ",") }}`, true},
		{"formatter namespaces", `{{ str.upper("abc") }} {{ php.strlen("a") }} {{ number.format(1000, 2) }} {{ carbon.year(carbon.now()) }} {{ js.from("a") }}`, true},
		{"formatter alias", `@use(str, words){{ words.upper("hello") }}`, true},
		{"builtins", `{{ len(names) }} {{ isset(guest.Name) }} {{ empty("") }} {{ e("<x>") }} {{ json([1,2]) }} {{ js("a") }}`, true},
		{"go function", `{{ add("a", 1) }}`, true},
		{"component", `<x-card :title="label">{{ guest.Name }}</x-card>`, true},
		{"constant dynamic component", `<x-dynamic-component :component='"card"' :title="label" />`, true},
		{"component attributes API", `<x-box title="ok" />`, true},
		{"named slot", `<x-panel><x-slot:header>{{ label }}</x-slot:header></x-panel>`, true},
		{"include and layout", `@extends("layout")@section("content")@include("row", {title: label})@endsection`, true},
		{"first available include", `@includeFirst(["missing", "row"], {title: label})`, true},
		{"isolated include", `@includeIsolated("row", {title: label})`, true},
		{"optional missing include", `@includeIf("missing")`, true},
		{"unknown member", `{{ guest.Unknown }}`, false},
		{"unexported field", `{{ guest.hidden }}`, false},
		{"unexported method", `{{ guest.hiddenMethod() }}`, false},
		{"pointer on copied struct", `{{ guest.PointerLabel() }}`, false},
		{"pointer on map element", `{{ people["a"].PointerLabel() }}`, false},
		{"late context", `{{ guest.Late("bad") }}`, false},
		{"host method wrong arity", `{{ guest.Greeting() }}`, false},
		{"host method wrong argument", `{{ guest.Greeting(1) }}`, false},
		{"host method no result", `{{ guest.Missing() }}`, false},
		{"host method extra result", `{{ guest.Extra() }}`, false},
		{"host method wrong second result", `{{ guest.WrongSecond() }}`, false},
		{"host method channel parameter", `{{ guest.Unsupported(nil) }}`, false},
		{"not callable", `{{ guest.Name() }}`, false},
		{"mixed addition", `{{ "a" + 1 }}`, false},
		{"mixed ordering", `{{ "a" < 1 }}`, false},
		{"zero divisor", `{{ 1 / 0 }}`, false},
		{"bool test", `@if (3)bad@endif`, false},
		{"wrong map key", `{{ numbers[0] }}`, false},
		{"wrong slice bound", `{{ names["a":] }}`, false},
		{"constant index bounds", `{{ [1][2] }}`, false},
		{"non iterable", `@foreach (x in true){{ x }}@endforeach`, false},
		{"invalid range binding", `@code for i, x := range 2 { } @endcode`, false},
		{"assignment count", `@code x, y := 1 @endcode`, false},
		{"assignment type", `@code x := 1; x = "no" @endcode`, false},
		{"assignment to host", `@code guest.Name = "changed" @endcode`, false},
		{"break outside loop", `@code break @endcode`, false},
		{"continue outside loop", `@code continue @endcode`, false},
		{"closure arity", `{{ (func(x) => x)() }}`, false},
		{"closure operand type", `{{ (func(x) => x + 1)("no") }}`, false},
		{"bad formatting argument", `{{ str.upper(1) }}`, false},
		{"bad formatting arity", `{{ php.strlen("a","b") }}`, false},
		{"bad numeric helper argument", `{{ number.format(true) }}`, false},
		{"bad date argument", `{{ carbon.year("yesterday") }}`, false},
		{"bad collection operation", `{{ collect().nonesuch() }}`, false},
		{"missing component", `<x-missing />`, false},
		{"component required prop", `<x-card />`, false},
		{"unknown include", `@include("missing")`, false},
		{"unknown layout", `@extends("missing")`, false},
		{"syntax", `{{ 1 + }}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if (tc.name == "formatter namespaces" || tc.name == "formatter alias") && len(eval.DefaultNamespaces()) == 0 {
				t.Skip("built with goblade_no_format")
			}
			views := map[string]string{"root": tc.src}
			switch tc.name {
			case "component", "constant dynamic component", "component required prop":
				views["components.card"] = `@props(["title"])<p>{{ title }} {{ slot }}</p>`
			case "component attributes API":
				views["components.box"] = `<p {{ attributes.InsertBound("id", "tag").HTML() }}>ok</p>`
			case "named slot":
				views["components.panel"] = `{{ header }} {{ slot }}`
			case "include and layout", "first available include", "isolated include":
				views["row"] = `{{ title }}`
				if tc.name == "include and layout" {
					views["layout"] = `main @yield("content")`
				}
			}
			got, err := Check(t.Context(), Config{Sources: views, Bindings: map[string]map[string]types.Type{"root": bindings}, Policy: PolicyStrict})
			if err != nil {
				t.Fatal(err)
			}
			want := OutcomeInvalid
			if tc.valid {
				want = OutcomeValid
			}
			if got.Outcome != want || got.Failed == tc.valid {
				for _, d := range got.Diagnostics {
					if d.Outcome != OutcomeValid {
						t.Logf("%s:%d:%d %s %s", d.File, d.Line, d.Column, d.Outcome, d.Message)
					}
				}
				t.Errorf("checker outcome = %s, failed = %v, want %s", got.Outcome, got.Failed, want)
			}
			env := goblade.NewEnvironment(goblade.WithLoader(goblade.MemoryLoader(views)), goblade.WithStrictMissingKeys(true))
			if out, err := env.Render("root", data); (err == nil) != tc.valid {
				t.Errorf("renderer output = %q, error = %v, wanted valid=%v", out, err, tc.valid)
			}
		})
	}
}
