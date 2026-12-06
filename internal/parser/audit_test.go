package parser

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/goblade/internal/ast"
)

func TestASTDepthLimit(t *testing.T) {
	for _, tc := range []struct {
		source string
		depth  int
		limit  bool
	}{
		{"{{ a.b()[0].c }}", 5, true},
		{"{{ a.b()[0] }}", 5, false},
		{"@if(ok)@if(ok){{ (a.b.c).d.e }}@endif@endif", 5, true},
		{"{{ ((a.b).c + d) + e }}", 5, true},
		{"{{ !f(!!x[0]) }}", 5, true},
		{"@code if f(x).a; z { return z } @endcode", 5, true},
		{"@for(i := range f(x).a)x@endfor", 5, true},
		{"{{ func(x) { return !x.y } }}", 5, true},
		{"<x-a label='{{ a.b.c.d }}'/>", 5, true},
		{"@if(a)@elseif(b.c.d.e.f)@endif", 5, true},
		{"<x-a><x-b><x-c><x-d><x-e>text</x-e></x-d></x-c></x-b></x-a>", 5, true},
		{"@if(a){{b}}@endif", 1, true},
	} {
		tree, ds := Parse(1, tc.source, nil, 0, tc.depth)
		if got := slices.ContainsFunc(ds, func(d ast.Diagnostic) bool { return d.Limit }); got != tc.limit {
			t.Errorf("%s: got depth diagnostic %t, want %t (%+v)", tc.source, got, tc.limit, ds)
		}
		if h := treeHeight(tree.Nodes); h > tc.depth {
			t.Errorf("%s: AST height %d exceeds %d", tc.source, h, tc.depth)
		}
	}
}

func exprHeight(e *ast.Expr) int {
	if e == nil {
		return 0
	}
	h := max(exprHeight(e.X), exprHeight(e.Y), exprHeight(e.Z), stmtsHeight(e.Body))
	for _, child := range e.Args {
		h = max(h, exprHeight(child))
	}
	for _, entry := range e.Entries {
		h = max(h, exprHeight(entry.Key), exprHeight(entry.Value))
	}
	return h + 1
}

func exprsHeight(es []*ast.Expr) int {
	h := 0
	for _, e := range es {
		h = max(h, exprHeight(e))
	}
	return h
}

func stmtHeight(s *ast.Stmt) int {
	if s == nil {
		return 0
	}
	h := max(exprsHeight(s.Left), exprsHeight(s.Right), exprHeight(s.Test),
		stmtHeight(s.Init), stmtHeight(s.Post), stmtsHeight(s.Body), stmtsHeight(s.Else))
	for _, c := range s.Cases {
		h = max(h, exprsHeight(c.Tests), stmtsHeight(c.Body))
	}
	return h + 1
}

func stmtsHeight(ss []*ast.Stmt) int {
	h := 0
	for _, s := range ss {
		h = max(h, stmtHeight(s))
	}
	return h
}

func treeHeight(nodes []*ast.Node) int {
	h := 0
	for _, n := range nodes {
		level := max(exprsHeight(n.Args), stmtsHeight(n.Steps), treeHeight(n.Body))
		for _, branch := range n.Branches {
			level = max(level, treeHeight(branch.Body), exprsHeight(branch.Args))
		}
		for _, attr := range n.Attributes {
			level = max(level, exprHeight(attr.Expr), treeHeight(attr.Parts))
		}
		h = max(h, level+1)
	}
	return h
}

func TestBladeCommentsInOperands(t *testing.T) {
	for _, tc := range []struct {
		source, value string
		expression    func(*ast.Node) *ast.Expr
	}{
		{"{{ value {{-- note }} --}} }}", "value", func(n *ast.Node) *ast.Expr { return n.Args[0] }},
		{"@if(cond {{-- ) --}})yes @endif", "cond", func(n *ast.Node) *ast.Expr { return n.Args[0] }},
		{`<x-card :title="val {{-- note " --}}" />`, "val", func(n *ast.Node) *ast.Expr { return n.Attributes[0].Expr }},
		{`<x-card label="prefix {{ val {{-- note " --}} }} suffix" />`, "val", func(n *ast.Node) *ast.Expr {
			return n.Attributes[0].Parts[1].Args[0]
		}},
		{"@code return value {{-- @endcode --}} @endcode", "value", func(n *ast.Node) *ast.Expr { return n.Steps[0].Right[0] }},
	} {
		tree, ds := Parse(1, tc.source, nil, 0, 0)
		if len(ds) != 0 {
			t.Fatalf("%s: %+v", tc.source, ds)
		}
		x := tc.expression(tree.Nodes[0])
		if x == nil || x.Value != tc.value || x.Span.Slice(tc.source) != tc.value {
			t.Errorf("%s: %+v", tc.source, x)
		}
	}
	for _, source := range []string{
		"{{ val {{-- accented é --}} + § }}",
		"@if(val {{-- accented é --}} + §) @endif",
		`<x-card :title="val {{-- accented é --}} + §" />`,
	} {
		_, ds := Parse(7, source, nil, 0, 0)
		start := strings.Index(source, "§")
		if len(ds) == 0 || ds[0].Span.File != 7 || ds[0].Span.Start != start || ds[0].Span.End != start+len("§") {
			t.Errorf("%s: diagnostics %+v, want byte span %d..%d", source, ds, start, start+len("§"))
		}
	}
}

func TestAttributeDelimiterRecoveryScales(t *testing.T) {
	for _, tc := range []struct {
		name, value string
	}{
		{"echo", strings.Repeat("{{ ", 25_000) + strings.Repeat("x", 256<<10)},
		{"escaped-echo", strings.Repeat("@{{ ", 25_000) + strings.Repeat("x", 256<<10)},
		{"escaped-raw", strings.Repeat("@{!! ", 25_000) + strings.Repeat("x", 256<<10)},
		{"group-line-comment", strings.Repeat("{{ (//", 10_000) + "\n" + strings.Repeat("x", 256<<10) + "}}"},
		{"group-block-comment", strings.Repeat("{{ (/*", 10_000) + "*/" + strings.Repeat("x", 256<<10) + "}}"},
	} {
		source := `<x-card label="` + tc.value + `" />`
		start := time.Now()
		tree, ds := Parse(1, source, nil, 0, 0)
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("%s: delimiter recovery took %s", tc.name, elapsed)
		}
		if len(ds) != 0 || len(tree.Nodes) != 1 || len(tree.Nodes[0].Attributes) != 1 {
			t.Fatalf("%s: mismatched tree/diagnostics (%d nodes, %d diagnostics)", tc.name, len(tree.Nodes), len(ds))
		}
		parts := tree.Nodes[0].Attributes[0].Parts
		if len(parts) != 1 || parts[0].Text != tc.value {
			t.Fatalf("%s: malformed echoes did not survive as literal text", tc.name)
		}
	}
}

func TestGroupCommentJumpMixedClosers(t *testing.T) {
	// Outer '[' mismatches ')' after the comment newline, while inner '(' inside the comment matches it.
	s := `<x-card label="{{ [//{{ (//` + "\n" + `1) }}" />`
	tree, ds := Parse(1, s, nil, 0, 0)
	if len(ds) != 0 || len(tree.Nodes) != 1 || len(tree.Nodes[0].Attributes) != 1 {
		t.Fatalf("unexpected parse: %+v, %+v", tree, ds)
	}
	parts := tree.Nodes[0].Attributes[0].Parts
	if len(parts) != 2 || parts[0].Text != "{{ [//" || parts[1].Kind != ast.Echo {
		t.Fatalf("unexpected attribute parts: %+v", parts)
	}
}

func TestEscapedAttributeEchoCannotConsumeLaterAttributes(t *testing.T) {
	s := `<x-card label="@{{ x" other="{{ y }}"/>`
	tree, ds := Parse(1, s, nil, 0, 0)
	if len(ds) != 0 || len(tree.Nodes) != 1 || len(tree.Nodes[0].Attributes) != 2 {
		t.Fatalf("escaped opener hid the next attribute: %+v, %+v", tree, ds)
	}
	a := tree.Nodes[0].Attributes
	if len(a[0].Parts) != 1 || a[0].Parts[0].Text != "@{{ x" || len(a[1].Parts) != 1 || a[1].Parts[0].Args[0].Value != "y" {
		t.Fatalf("incorrect recovery: %+v", a)
	}
}
