package check

import (
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReassignedObjectCollect(t *testing.T) {
	r, err := Check(t.Context(), Config{
		Sources: map[string]string{"root": `@code value := {a: 1}; value = {b: 2} @endcode{{ collect(value).count() }}`},
		Policy:  PolicyStrict,
	})
	if err != nil || r.Outcome != OutcomeValid || r.Failed {
		t.Fatalf("reassigned object should remain collectable: %+v, %v", r, err)
	}
}

func TestIncludeHTMLInsertionContext(t *testing.T) {
	pkg := types.NewPackage(corePath, "goblade")
	h := types.NewNamed(types.NewTypeName(0, pkg, "HTML", nil), types.NewStruct(nil, nil), nil)
	for _, directive := range []string{
		`@include("partial")`, `@includeIf("partial")`, `@includeWhen(true, "partial")`,
		`@includeUnless(false, "partial")`, `@includeFirst(["missing", "partial"])`,
	} {
		t.Run(directive, func(t *testing.T) {
			cfg := Config{
				Sources:  map[string]string{"root": directive, "partial": `{!! htmlVal !!}`},
				Bindings: map[string]map[string]types.Type{"root": {"htmlVal": h}},
				Policy:   PolicyStrict,
			}
			r, err := Check(t.Context(), cfg)
			if err != nil || r.Outcome != OutcomeValid || r.Failed {
				t.Fatalf("body include: %+v, %v", r, err)
			}
			for _, tc := range []struct {
				content, code string
				want          Outcome
			}{
				{`<div title="` + directive + `"></div>`, "raw-attribute", OutcomeInvalid},
				{`<div title=` + directive + `></div>`, "unquoted-attribute", OutcomeInvalid},
				{`<script>` + directive + `</script>`, "html-context-dynamic", OutcomeDynamic},
			} {
				// Check both calls in one run to exercise view-context deduplication.
				cfg.Sources["root"] = directive + tc.content
				r, err := Check(t.Context(), cfg)
				ds := diagnostics(r, tc.code)
				if err != nil || r.Outcome != tc.want || !r.Failed || len(ds) != 1 || ds[0].View != "partial" {
					t.Fatalf("%s: %+v, %v", tc.content, r, err)
				}
			}
		})
	}
}

func TestOpaqueDirectiveInAttribute(t *testing.T) {
	r, err := Check(t.Context(), Config{Sources: map[string]string{"root": `<div title="@yield('title')"></div>`}, Policy: PolicyStrict})
	if err != nil || r.Outcome != OutcomeDynamic || !r.Failed || len(diagnostics(r, "html-context-dynamic")) != 1 {
		t.Fatalf("opaque insertion: %+v, %v", r, err)
	}
}

func TestEachRawFallbackInHTMLContext(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      Outcome
		code      string
	}{
		{"body raw fallback", `@each('item', items, 'x', 'raw|bad"quote')`, OutcomeValid, ""},
		{"safe quoted attr fallback", `<div title="@each('item', items, 'x', 'raw|empty')"></div>`, OutcomeValid, ""},
		{"quoted attr quote breakout", `<div title="@each('item', items, 'x', 'raw|bad"quote')"></div>`, OutcomeDynamic, "html-context-dynamic"},
		{"unquoted attr space breakout", `<div title=@each('item', items, 'x', 'raw|a b')></div>`, OutcomeDynamic, "html-context-dynamic"},
		{"unquoted attr empty breakout", `<div title=@each('item', items, 'x', 'raw|') data-x="1"></div>`, OutcomeDynamic, "html-context-dynamic"},
		{"raw tag breakout", `<script>@each('item', items, 'x', 'raw|</script>')</script>`, OutcomeDynamic, "html-context-dynamic"},
		{"non-literal raw prefix is view name", `@each('item', items, 'x', 'raw|' + 'empty')`, OutcomeInvalid, "unknown-view"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Check(t.Context(), Config{
				Sources:  map[string]string{"root": tc.src, "item": `ok`},
				Bindings: map[string]map[string]types.Type{"root": {"items": types.NewSlice(text.t)}},
				Policy:   PolicyStrict,
			})
			if err != nil || r.Outcome != tc.want || r.Failed != (tc.want != OutcomeValid) {
				t.Fatalf("want %s, got %+v, %v", tc.want, r, err)
			}
			if tc.code != "" && len(diagnostics(r, tc.code)) != 1 {
				t.Fatalf("expected 1 %s diagnostic, got %+v", tc.code, r.Diagnostics)
			}
		})
	}
}

func TestTernaryAggregateRefinement(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      Outcome
	}{
		{"constant member", `{{ (false ? {left: 1} : {right: 2}).right }}`, OutcomeValid},
		{"constant wrong arm", `{{ (false ? {left: 1} : {right: 2}).left }}`, OutcomeInvalid},
		{"constant index", `{{ (false ? [1] : [1, 2])[1] }}`, OutcomeValid},
		{"shared field", `{{ (cond ? {shared: {name: "x"}, left: 1} : {shared: {name: "y"}, right: 2}).shared.name }}`, OutcomeValid},
		{"left-only field", `{{ (cond ? {left: 1} : {right: 2}).left }}`, OutcomeDynamic},
		{"right-only key", `{{ (cond ? {left: 1} : {right: 2})["right"] }}`, OutcomeDynamic},
		{"divergent index element", `{{ (cond ? [{left: 1}] : [{right: 2}])[0].left }}`, OutcomeDynamic},
		{"common list element", `{{ (cond ? [1, 2] : [3, 4])[1] + 1 }}`, OutcomeValid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Check(t.Context(), Config{Sources: map[string]string{"root": tc.src},
				Bindings: map[string]map[string]types.Type{"root": {"cond": boolean.t}}, Policy: PolicyStrict})
			if err != nil || r.Outcome != tc.want || r.Failed != (tc.want != OutcomeValid) {
				t.Fatalf("want %s, got %+v, %v", tc.want, r, err)
			}
		})
	}
}

func TestIncludeBindingPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, include string
		want          Outcome
	}{
		{"open scope", `@include("partial", values)`, OutcomeDynamic},
		{"closed scope", `@include("partial", {user: 1})`, OutcomeValid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Check(t.Context(), Config{Sources: map[string]string{
				"root": tc.include, "partial": `{{ str.upper("a") }} {{ len([1]) }} {{ collect([1]).count() }}`,
			}, Bindings: map[string]map[string]types.Type{"root": {"values": types.NewMap(text.t, anyType)}}, Policy: PolicyStrict})
			if err != nil || r.Outcome != tc.want || r.Failed != (tc.want != OutcomeValid) {
				t.Fatalf("want %s, got %+v, %v", tc.want, r, err)
			}
		})
	}
}

func TestSymlinkedViews(t *testing.T) {
	write := func(t *testing.T, path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(t *testing.T, target, path string) {
		t.Helper()
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("in root file and directory aliases", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "file.txt"), `{{ "alias" }}`)
		write(t, filepath.Join(dir, "nested", "view.blade.html"), `{{ "nested" }}`)
		link(t, "file.txt", filepath.Join(dir, "alias.blade.html"))
		link(t, "nested", filepath.Join(dir, "aliasdir"))
		write(t, filepath.Join(dir, "root.blade.html"), `@include("alias")@include("aliasdir.view")`)
		r, err := Check(t.Context(), Config{Views: dir, Policy: PolicyStrict})
		if err != nil || r.Outcome != OutcomeValid || r.Failed {
			t.Fatalf("aliases should resolve: %+v, %v", r, err)
		}
	})
	t.Run("escaped file rejected", func(t *testing.T) {
		dir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside.blade.html")
		write(t, outside, `{{ "outside" }}`)
		rel, err := filepath.Rel(dir, outside)
		if err != nil {
			t.Fatal(err)
		}
		link(t, rel, filepath.Join(dir, "escape.blade.html"))
		if _, err := Check(t.Context(), Config{Views: dir}); err == nil || !strings.Contains(err.Error(), "escape.blade.html") {
			t.Fatalf("expected confinement error, got %v", err)
		}
	})
	t.Run("directory cycle bounded", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "root.blade.html"), "plain")
		link(t, ".", filepath.Join(dir, "loop"))
		r, err := Check(t.Context(), Config{Views: dir})
		if err != nil || r.Failed || len(diagnostics(r, "view-directory-cycle")) != 1 || len(diagnostics(r, "template")) != 1 {
			t.Fatalf("expected one cycle report and one checked view: %+v, %v", r, err)
		}
	})
}

func TestEquivalentIncludeContextsDoNotExhaustBudget(t *testing.T) {
	cfg := Config{
		Sources: map[string]string{
			"root":    strings.Repeat(`@include("partial", {n: 1})`, 70),
			"partial": `{{ n + 1 }}`,
		},
		Policy: PolicyStrict,
	}
	r, err := Check(t.Context(), cfg)
	if err != nil || r.Outcome != OutcomeValid || r.Failed {
		t.Fatalf("identical calls should share analysis: %+v, %v", r, err)
	}
	cfg.Sources["root"] += `@include("partial", {n: "bad"})`
	r, err = Check(t.Context(), cfg)
	if err != nil || r.Outcome != OutcomeInvalid || !r.Failed ||
		len(diagnostics(r, "operator")) != 1 || len(diagnostics(r, "view-recursion")) != 0 {
		t.Fatalf("distinct 71st binding should be checked: outcome %s, error %v", r.Outcome, err)
	}
}
