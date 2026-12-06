package expr

import (
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/span"
)

func region(s string) span.Span { return span.Span{File: 1, End: len(s)} }

func TestPrattPrecedence(t *testing.T) {
	s := "left()?.Value[0:2] ?? alt() ?? zero ? a + b * -c : d || e && f"
	e, ds := Parse(s, region(s), 0)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	if e.Kind != ast.Ternary || e.X.Op != "??" || e.X.Y.Op != "??" || e.X.X.Kind != ast.Slice || e.X.X.X.Op != "?." ||
		e.Y.Op != "+" || e.Y.Y.Op != "*" || e.Y.Y.Y.Kind != ast.Unary || e.Z.Op != "||" || e.Z.Y.Op != "&&" {
		t.Fatalf("%+v", e)
	}
}

func TestCollectionsAndClosures(t *testing.T) {
	s := "func(x, y) => {'first': [x,y], [x + 'z']: func(z) { return z + y }, y}"
	e, ds := Parse(s, region(s), 0)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	if e.Kind != ast.Closure || len(e.Params) != 2 || e.X.Kind != ast.Map {
		t.Fatal(e)
	}
	m := e.X.Entries
	if len(m) != 3 || m[0].Value.Kind != ast.List || !m[1].Computed || m[1].Value.Body[0].Op != "return" || !m[2].Shorthand {
		t.Fatal(m)
	}
}

func TestStatements(t *testing.T) {
	s := `x, y := 0, 1
for i := 0; i < 10; i++ {
 if i == 2 { continue } else if i == 9 { break }
 x += i
}
for _, value := range [1, 2] { x += value }
switch x {
case 0, 1: x--
default: x %= 7
}
y = x
y *= 2
y /= 2
y -= 1
return x, y`
	b, ds := ParseStatements(s, region(s), 0)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	if len(b) != 9 || b[1].Post.Op != "++" || b[2].Op != "range" || len(b[3].Cases) != 2 || b[8].Op != "return" {
		t.Fatalf("%+v", b)
	}
}

func TestLiteralKindsAndRange(t *testing.T) {
	s := "9007199254740992..'9007199254740994', 0x1.fp2, 0b1010_0101, .5, true, nil, `x\ny`, '\\u00e9'"
	e, ds := ParseList(s, region(s), 0)
	if len(e) != 8 || len(ds) != 0 {
		t.Fatalf("%+v %+v", e, ds)
	}
	if e[0].X.Value != "9007199254740992" || e[0].Y.Value != "'9007199254740994'" {
		t.Fatal(e[0])
	}
}

func TestComparisonAndRecovery(t *testing.T) {
	s := "a < b == c"
	_, ds := Parse(s, region(s), 0)
	if len(ds) != 1 || !strings.Contains(ds[0].Message, "chained") {
		t.Fatal(ds)
	}
	s = "a := ;\nb := 2"
	b, ds := ParseStatements(s, region(s), 0)
	if len(ds) == 0 || len(b) != 2 || b[1].Left[0].Value != "b" {
		t.Fatalf("%+v %+v", b, ds)
	}
}

func TestDepthGuard(t *testing.T) {
	for _, s := range []string{strings.Repeat("(", 10000) + "x" + strings.Repeat(")", 10000), strings.Repeat("!", 10000) + "x", "x" + strings.Repeat(".y", 10000)} {
		_, ds := Parse(s, region(s), 24)
		if len(ds) != 1 || !ds[0].Limit {
			t.Fatal(ds)
		}
	}
	s := strings.Repeat("if x { ", 10000) + strings.Repeat(" }", 10000)
	_, ds := ParseStatements(s, region(s), 24)
	if len(ds) != 1 || !ds[0].Limit {
		t.Fatal(ds)
	}
}

func FuzzParsing(f *testing.F) {
	f.Add("func(x) { if x { return 1 } else { return 2 } }")
	f.Add("{[a[0]]: '\"}}', word}")
	f.Add("42 ?? !")
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 64<<10 {
			return
		}
		Parse(s, region(s), 32)
		ParseStatements(s, region(s), 32)
	})
}

func TestInvalidAssignments(t *testing.T) {
	for _, tc := range []struct{ source, diagnostic, token string }{
		{"a, b += 1, 2", "compound assignment requires one target and one value", "+="},
		{"a += 1, 2", "compound assignment requires one target and one value", "+="},
		{"a, b -= 1", "compound assignment requires one target and one value", "-="},
		{"if i := range items; true {}", "range assignment is only valid in a for header", "range"},
		{"switch i := range items; i {}", "range assignment is only valid in a for header", "range"},
		{"i := range items", "range assignment is only valid in a for header", "range"},
		{"for ; true; i = range items {}", "range assignment is only valid in a for header", "range"},
	} {
		_, ds := ParseStatements(tc.source, region(tc.source), 0)
		if len(ds) != 1 || ds[0].Message != tc.diagnostic || ds[0].Span.Slice(tc.source) != tc.token {
			t.Errorf("%s: %+v", tc.source, ds)
		}
	}
	s := "i := range items"
	x, ds := ParseForHeader(s, region(s), 0)
	if len(ds) != 0 || x.Op != "range" || x.Init.Right[0].Value != "items" {
		t.Fatalf("valid range header: %+v, %+v", x, ds)
	}
}

func TestPHPMigrationHelp(t *testing.T) {
	for _, tc := range []struct{ source, token, help string }{
		{"$name", "$name", "use name without the $ prefix"},
		{"value->name", "->", "use .Field or .Method() for member access"},
		{"Type::member", "::", "use a registered Go helper or .Member on a value"},
		{"{'a' => 1}", "=>", "use key: value in a map or func(x) => expr for a closure"},
	} {
		_, ds := Parse(tc.source, region(tc.source), 0)
		if len(ds) == 0 || ds[0].Help != tc.help || ds[0].Span.Slice(tc.source) != tc.token {
			t.Errorf("%s: %+v", tc.source, ds)
		}
	}
	s := "func(x) => x.name"
	x, ds := Parse(s, region(s), 0)
	if len(ds) != 0 || x.Kind != ast.Closure || x.X.Kind != ast.Select {
		t.Fatalf("valid arrow closure: %+v, %+v", x, ds)
	}
}
