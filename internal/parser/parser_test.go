package parser

import (
	"github.com/bowerbird-si/goblade/internal/testfixture"
	"slices"

	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/lexer"
)

func TestComponentsSlotsAndAttributes(t *testing.T) {
	s := `<x-pkg::panel :count="n + 1" :$user ::wire:key="a" label='x {{ "y" }} z' {{ attrs }} @class({'top': true})>
left<x-slot:heading class="head">Title</x-slot:heading>!right
</x-pkg::panel>
Tail`
	tree, ds := Parse(1, s, nil, 0, 0)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	n := tree.Nodes[0]
	if n.Kind != ast.Component || n.Name != "pkg::panel" || len(n.Attributes) != 6 {
		t.Fatalf("%+v", n)
	}
	a := n.Attributes
	if !a[0].Bound || a[0].Expr.Op != "+" || a[1].Expr.Value != "user" || a[2].Name != ":wire:key" ||
		len(a[3].Parts) != 3 || a[3].Parts[1].Args[0].Value != `"y"` || a[4].Expr.Value != "attrs" || a[5].Expr.Kind != ast.Map {
		t.Fatalf("%+v", a)
	}
	if len(n.Body) != 4 || n.Body[1].Text != " " || n.Body[2].Kind != ast.Slot || n.Body[2].Name != "heading" ||
		n.Body[2].Body[0].Text != " " || n.Body[2].Body[2].Text != " " || tree.Nodes[1].Text != "Tail" {
		t.Fatalf("%+v", tree)
	}
}

func TestDirectiveFamiliesAndExtensions(t *testing.T) {
	var table lexer.Table
	table.RegisterCondition("weekend")
	table.RegisterDirective("badge", true)
	table.RegisterBlock("repeat", "done", true)
	table.RegisterRegion("highlight", "unhighlight", true)
	table.RegisterTagNamespace("ui", "pkg::prefix")
	s := "@props({'active': true})\r\n@aware({'tone': 'base'})\r\n" +
		"@UNLESSWEEKEND('Mon') @repeat(2)<ui:item/> @done @elseweekend('Sun') @highlight @badge('sun') @unhighlight @endweekend " +
		"@forelse(k, value in items){{ k }} {{ value }} @empty none @endforelse " +
		"@for(i := 0; i < 2; i++) @continue(i == 1) @endfor " +
		"@slot('head', nil, {'class': 'x'}) title @endslot @section('main', 'inline')"
	n, ds := Parse(1, s, &table, 0, 0)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	var dirs []*ast.Node
	for _, x := range n.Nodes {
		if x.Kind == ast.Directive {
			dirs = append(dirs, x)
		}
	}
	if len(dirs) != 7 || dirs[0].Name != "props" || dirs[1].Name != "aware" || len(dirs[2].Branches) != 1 ||
		dirs[3].Bindings[1] != "value" || dirs[3].Branches[0].Name != "empty" || dirs[4].Steps[0].Post.Op != "++" ||
		dirs[5].Close != "endslot" || dirs[6].Close != "" {
		t.Fatalf("%+v", dirs)
	}
}

func TestRecoveryKeepsLaterNodes(t *testing.T) {
	s := "@if(true) <x-chip> {{ 1 + }} @endif @endif <x-tail />"
	tree, ds := Parse(1, s, nil, 0, 0)
	if len(ds) != 3 {
		t.Fatalf("%+v", ds)
	}
	if ds[0].Span.Start >= ds[1].Span.Start || ds[1].Span.Start >= ds[2].Span.Start {
		t.Fatal(ds)
	}
	if len(tree.Nodes) < 2 || tree.Nodes[len(tree.Nodes)-1].Name != "tail" || tree.Nodes[0].Close != "endif" {
		t.Fatalf("%+v", tree)
	}
}

func TestBladeDepthLimit(t *testing.T) {
	for _, pair := range [][2]string{{"@if(true)", "@endif "}, {"<x-a>", "</x-a>"}} {
		s := strings.Repeat(pair[0], 10000) + strings.Repeat(pair[1], 10000) + "<x-tail/>"
		tree, ds := Parse(1, s, nil, 0, 32)
		if len(ds) == 0 || slices.ContainsFunc(ds, func(d ast.Diagnostic) bool { return !d.Limit }) {
			t.Fatalf("%+v", ds)
		}
		if tail := tree.Nodes[len(tree.Nodes)-1]; tail.Name != "tail" {
			t.Fatal(tail)
		}
	}
}

func TestSwitchPrefixAndDiagnostics(t *testing.T) {
	n, ds := Parse(1, "A @switch(x)\r\n /* ignored */ \u00a0 @case(1)\r\nX @default D @default E @endswitch\r\nB", nil, 0, 0)
	if len(ds) != 2 || !strings.Contains(ds[0].Message, "non-ASCII") || !strings.Contains(ds[1].Message, "duplicate") {
		t.Fatal(ds)
	}
	s := n.Nodes[1]
	if len(s.Body) != 0 || len(s.Branches) != 3 || s.Branches[0].Body[0].Text != "X " || n.Nodes[2].Text != "B" {
		t.Fatal(s)
	}
}

func TestPHPIsInert(t *testing.T) {
	n, ds := Parse(1, "@php echo 'x'; @endphp\r<?php echo 'y'; ?>\r@code x := 'z' @endcode\r{{ x }}", nil, 0, 0)
	if len(ds) != 2 || len(n.Nodes) != 4 || n.Nodes[0].Kind != ast.PHP || n.Nodes[1].Kind != ast.PHP ||
		n.Nodes[2].Steps[0].Op != ":=" || n.Nodes[3].Args[0].Value != "x" {
		t.Fatalf("%+v %+v", n, ds)
	}
}

// The projector is deliberately limited to the whitespace probes. It is not a renderer.
func project(t *testing.T, nodes []*ast.Node, data map[string]any, fixture string) string {
	t.Helper()
	var out strings.Builder
	const phpTrim = " \t\r\n\x00\v"
	value := func(e *ast.Expr) string {
		if e.Kind == ast.Ident {
			if v, ok := data[e.Value].(string); ok {
				return v
			}
			if v, ok := data[e.Value].(map[string]any); ok {
				return v["$html"].(string)
			}
			t.Fatalf("no fixture value: %v", e)
		}
		if len(e.Value) >= 2 && e.Value[0] == '\'' {
			return e.Value[1 : len(e.Value)-1]
		}
		v, err := strconv.Unquote(e.Value)
		if err != nil {
			t.Fatalf("unhandled fixture value: %v", e)
		}
		return v
	}
	for _, n := range nodes {
		switch n.Kind {
		case ast.Text:
			out.WriteString(n.Text)
		case ast.Comment:
		case ast.Echo:
			out.WriteString(value(n.Args[0]))
		case ast.Directive:
			switch n.Name {
			case "if", "unless":
				test := n.Args[0].Value == "true"
				if n.Name == "unless" {
					test = !test
				}
				if test {
					out.WriteString(project(t, n.Body, data, fixture))
				} else {
					for _, b := range n.Branches {
						if b.Name == "else" {
							out.WriteString(project(t, b.Body, data, fixture))
							break
						}
					}
				}
			case "switch":
				for _, b := range n.Branches {
					if b.Name == "default" || value(b.Args[0]) == value(n.Args[0]) {
						out.WriteString(project(t, b.Body, data, fixture))
						break
					}
				}
			case "break":
				return out.String()
			case "include":
				path := filepath.Join(fixture, "views", value(n.Args[0])+".blade.html")
				out.WriteString(strings.TrimLeft(project(t, fixtureTree(t, path), data, fixture), phpTrim))
			default:
				t.Fatalf("unhandled fixture directive: %s", n.Name)
			}
		case ast.Component:
			input := map[string]any{}
			var body []*ast.Node
			for _, child := range n.Body {
				if child.Kind == ast.Slot {
					input[child.Name] = strings.Trim(project(t, child.Body, data, fixture), phpTrim)
				} else {
					body = append(body, child)
				}
			}
			input["slot"] = strings.Trim(project(t, body, data, fixture), phpTrim)
			path := filepath.Join(fixture, "views", "components", n.Name+".blade.html")
			out.WriteString(strings.TrimLeft(project(t, fixtureTree(t, path), input, fixture), phpTrim))
		default:
			t.Fatalf("unhandled fixture node: %s", n.Kind)
		}
	}
	return out.String()
}

func fixtureTree(t *testing.T, path string) []*ast.Node {
	t.Helper()
	s, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tree, ds := Parse(1, string(s), nil, 0, 0)
	if len(ds) > 0 {
		t.Fatalf("%s: %+v", filepath.Base(path), ds)
	}
	return tree.Nodes
}

func TestOracleWhitespaceBytes(t *testing.T) {
	root := testfixture.Path(t, filepath.Join("..", "..", "..", "oxblade", "conformance"), "cases", "whitespace")
	cases, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		name := c.Name()
		// Class/style and inheritance need runtime operations outside this projector.
		if !c.IsDir() || strings.HasPrefix(name, "w02-class-style") || strings.HasPrefix(name, "w12-extends-boundary") {
			continue
		}
		t.Run(name, func(t *testing.T) {
			fixture := filepath.Join(root, name)
			ds, err := os.ReadFile(filepath.Join(fixture, "data.json"))
			if err != nil {
				t.Fatal(err)
			}
			var data map[string]any
			if err := json.Unmarshal(ds, &data); err != nil {
				t.Fatal(err)
			}
			body := fixtureTree(t, filepath.Join(fixture, "template.blade.html"))
			got := strings.TrimLeft(project(t, body, data, fixture), " \t\r\n\x00\v")
			want, err := os.ReadFile(filepath.Join(fixture, "expected.html"))
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func FuzzTemplateRecovery(f *testing.F) {
	f.Add("<x-widget label='{{ \"quoted\" }}'>@if(true) {{ x }} @endif</x-widget>")
	f.Add("@forelse(value in items) {{ value }} @empty <x-a/> @endforelse")
	f.Add("@if( ['broken') <x-unclosed>")
	f.Fuzz(func(t *testing.T, s string) {
		tree, ds := Parse(1, s, nil, 64<<10, 24)
		if tree == nil {
			t.Fatal("missing partial template")
		}
		for i := 1; i < len(ds); i++ {
			if ds[i-1].Span.Start > ds[i].Span.Start {
				t.Fatal("unordered diagnostics")
			}
		}
	})
}

func TestCommentsBeforeWhitespaceAndDirectiveBoundary(t *testing.T) {
	s := "K{{-- gone --}}@endif <x-a/>\r{{-- gone --}}\nX {{ 'y' }}\r{{-- gone --}}\nB"
	n, ds := Parse(1, s, nil, 0, 0)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	var text strings.Builder
	for _, x := range n.Nodes {
		if x.Kind == ast.Text {
			text.WriteString(x.Text)
		}
	}
	if got := text.String(); got != "K@endif X \r\nB" {
		t.Fatalf("literal text: %q", got)
	}
}
