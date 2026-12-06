package goblade_test

import (
	"bytes"
	"cmp"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/benchviews"
)

//go:generate go run ./cmd/goblade build --views internal/benchviews/views --out internal/benchviews --config internal/benchviews/build.toml

const benchmarkRows = 1_000

type benchmarkCase struct {
	name, view, stdlib string
	data               map[string]any
	deps               []string
	countTag           string
	count              int
}

func benchmarkCases() []benchmarkCase {
	typed := make([]benchviews.Row, benchmarkRows)
	dynamic := make([]map[string]any, benchmarkRows)
	for i := range typed {
		rank := benchmarkRows - 1 - i
		row := benchviews.Row{
			Name: fmt.Sprintf("City <%d> & region", rank), Rank: rank,
			Group: fmt.Sprintf("Zone %d", rank/100), Active: rank%4 != 0,
		}
		typed[i] = row
		dynamic[i] = map[string]any{"Name": row.Name, "Rank": row.Rank, "Group": row.Group, "Active": row.Active}
	}
	short := make([]string, 100)
	for i := range short {
		short[i] = fmt.Sprintf("Row %d <Go> & Blade", i)
	}
	heading := map[string]any{"Title": "Cities & regions", "Subtitle": "Browse <all> cities", "Active": true, "Archived": false}
	rows := map[string]any{"Rows": dynamic, "Class": "active"}
	shortPage := map[string]any{"Title": heading["Title"], "Rows": short}
	const cells = `<tr><td>{{.Name}}</td><td>{{.Rank}}</td></tr>`
	const table = `<table>{{range .Rows}}` + cells + `{{end}}</table>`
	const shortTable = `<table>{{range .Rows}}<tr><td>{{.}}</td></tr>{{end}}</table>`
	const head = `{{define "heading"}}<p>{{.Title}}</p>{{end}}`
	return []benchmarkCase{
		{name: "PlainText", view: "plain", stdlib: `<!doctype html><main><h1>Cities</h1><p>Browse the directory.</p></main>` + "\n"},
		{name: "Interpolation", view: "interpolation", data: heading, stdlib: `<h1>{{.Title}}</h1><p>{{.Subtitle}}</p>` + "\n"},
		{name: "Conditionals", view: "conditionals", data: heading,
			stdlib: `<header>{{if .Archived}}<h1>Archived</h1>{{else if .Active}}<h1>{{.Title}}</h1>{{else}}<h1>Inactive</h1>{{end}}</header><aside>{{if .Archived}}<p>Archived</p>{{else}}<p>{{.Subtitle}}</p>{{end}}</aside>` + "\n"},
		{name: "Loop1000", view: "loop", data: rows, countTag: "<tr>", count: benchmarkRows, stdlib: table + "\n"},
		{name: "Includes1000", view: "includes", data: rows, deps: []string{"row"}, countTag: "<tr>", count: benchmarkRows,
			stdlib: `{{define "row"}}` + cells + "\n" + `{{end}}<table>{{range .Rows}}{{template "row" .}}{{end}}</table>` + "\n"},
		{name: "Layout", view: "layout", data: heading, deps: []string{"frame"},
			stdlib: `{{define "title"}}{{.Title}}{{end}}{{define "content"}}<p>{{.Subtitle}}</p>{{end}}{{define "assets"}}<link rel="stylesheet" href="/app.css">{{end}}<head><title>{{template "title" .}}</title>{{template "assets" .}}</head><main>{{template "content" .}}</main>` + "\n"},
		{name: "Components1000", view: "components", data: rows, deps: []string{"components.row"}, countTag: "<li ", count: benchmarkRows,
			stdlib: `{{define "row"}}<li class="row {{.Class}}">{{.Row.Name}}:{{.Row.Rank}}</li>` + "\n" + `{{end}}{{range .Rows}}{{template "row" (rowAttrs . $.Class)}}{{end}}`},
		{name: "ComponentsNamedSlots1000", view: "named-slots", data: rows, deps: []string{"components.panel"}, countTag: "<article ", count: benchmarkRows,
			stdlib: `{{define "heading"}}<h2>{{.Name}}</h2>{{end}}{{define "default"}}<p>{{.Group}}</p>{{end}}{{define "panel"}}<article data-rank="{{.Rank}}">{{template "heading" .}}{{template "default" .}}</article>` + "\n" + `{{end}}{{range .Rows}}{{template "panel" .}}{{end}}`},
		{name: "CollectionPipeline1000", view: "collection", data: rows, countTag: "<li>", count: 750,
			stdlib: `{{range pipeline .Rows}}<section><h2>{{.Name}}</h2>{{range .Rows}}<li>{{.Name}}:{{.Rank}}</li>{{end}}</section>{{end}}`},
		{name: "StructToHTML1000", view: "struct-to-html", data: map[string]any{"Rows": typed}, countTag: "<tr>", count: benchmarkRows, stdlib: table + "\n"},
		{name: "Fragment", view: "fragment", data: shortPage, stdlib: head + `{{template "heading" .}}` + shortTable + "\n"},
		{name: "Region", view: "region", data: shortPage, stdlib: head + `<header>Dashboard</header>{{template "heading" .}}` + shortTable + "<footer>End</footer>\n"},
	}
}

type benchmarkRowAttrs struct {
	Row   map[string]any
	Class string
}

type benchmarkGroup struct {
	Name string
	Rows []map[string]any
}

// html/template has no collection pipeline. Run the corresponding native Go
// helper during Execute, so the baseline pays for filtering, sorting and grouping.
func benchmarkPipeline(rows []map[string]any) []benchmarkGroup {
	filtered := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if row["Active"].(bool) {
			filtered = append(filtered, row)
		}
	}
	slices.SortStableFunc(filtered, func(a, b map[string]any) int {
		return cmp.Compare(a["Rank"].(int), b["Rank"].(int))
	})
	var groups []benchmarkGroup
	indices := make(map[string]int)
	for _, row := range filtered {
		name := row["Group"].(string)
		index, ok := indices[name]
		if !ok {
			index = len(groups)
			indices[name] = index
			groups = append(groups, benchmarkGroup{Name: name})
		}
		groups[index].Rows = append(groups[index].Rows, row)
	}
	return groups
}

type benchmarkRender struct {
	string func(...goblade.RenderOption) (string, error)
	writer func(io.Writer, ...goblade.RenderOption) error
}

type benchmarkEngine struct {
	name string
	new  func(testing.TB) benchmarkRender
}

func (tc benchmarkCase) engines(tb testing.TB, loader goblade.Loader, catalog map[string]goblade.CompiledTemplate) []benchmarkEngine {
	tb.Helper()
	base := []goblade.Option{goblade.WithLoader(loader)}
	if tc.view == "region" {
		base = append(base, goblade.WithRegionView(tc.view), goblade.WithRegion("island", "endisland", true),
			goblade.WithDirectiveFunc("finish", func(d *goblade.DirectiveContext) (goblade.HTML, error) {
				return goblade.HTML{}, d.CompleteRegion()
			}))
	}
	var entries []goblade.CompiledTemplate
	for _, name := range append([]string{tc.view}, tc.deps...) {
		entry := catalog[name]
		if entry == nil {
			tb.Fatalf("no compiled benchmark view %q", name)
		}
		entries = append(entries, entry)
	}
	compiled := append(slices.Clone(base), goblade.WithCompiled(entries...))
	var options []goblade.RenderOption
	if tc.view == "fragment" {
		options = []goblade.RenderOption{goblade.WithFragment("heading")}
	}

	gob := func(tb testing.TB, config []goblade.Option) benchmarkRender {
		engine := goblade.New(config...)
		if tc.view == "region" {
			key, err := engine.TrustedView(tc.view)
			if err != nil {
				tb.Fatal(err)
			}
			selection, err := engine.SelectRegion(key, "heading")
			if err != nil {
				tb.Fatal(err)
			}
			return benchmarkRender{string: func(opts ...goblade.RenderOption) (string, error) {
				return engine.RenderSelectedRegion(selection, tc.data, opts...)
			}}
		}
		return benchmarkRender{
			string: func(opts ...goblade.RenderOption) (string, error) {
				return engine.Render(tc.view, tc.data, append(options, opts...)...)
			},
			writer: func(w io.Writer, opts ...goblade.RenderOption) error {
				return engine.RenderTo(w, tc.view, tc.data, append(options, opts...)...)
			},
		}
	}
	var funcs template.FuncMap
	switch tc.view {
	case "components":
		funcs = template.FuncMap{"rowAttrs": func(row map[string]any, class string) benchmarkRowAttrs {
			return benchmarkRowAttrs{Row: row, Class: class}
		}}
	case "collection":
		funcs = template.FuncMap{"pipeline": benchmarkPipeline}
	}

	return []benchmarkEngine{
		{"GobladeInterpreter", func(tb testing.TB) benchmarkRender { return gob(tb, base) }},
		{"GobladeCompiled", func(tb testing.TB) benchmarkRender { return gob(tb, compiled) }},
		{"Stdlib", func(tb testing.TB) benchmarkRender {
			tmpl := template.New("page")
			if funcs != nil {
				tmpl.Funcs(funcs)
			}
			tmpl, err := tmpl.Parse(tc.stdlib)
			if err != nil {
				tb.Fatal(err)
			}
			execute := func(w io.Writer, _ ...goblade.RenderOption) error { return tmpl.Execute(w, tc.data) }
			switch tc.view {
			case "fragment":
				execute = func(w io.Writer, _ ...goblade.RenderOption) error {
					// Like Goblade, execute the entire page before selecting its heading.
					buf := w.(*bytes.Buffer)
					start := buf.Len()
					if err := tmpl.Execute(buf, tc.data); err != nil {
						return err
					}
					cut := bytes.Index(buf.Bytes()[start:], []byte("<table>"))
					if cut < 0 {
						return fmt.Errorf("benchmark fragment: no table boundary")
					}
					buf.Truncate(start + cut)
					return nil
				}
			case "region":
				execute = func(w io.Writer, _ ...goblade.RenderOption) error {
					return tmpl.ExecuteTemplate(w, "heading", tc.data)
				}
			}
			run := benchmarkRender{string: func(_ ...goblade.RenderOption) (string, error) {
				var buf bytes.Buffer
				err := execute(&buf)
				return buf.String(), err
			}}
			if tc.view != "region" {
				run.writer = execute
			}
			return run
		}},
	}
}

func benchmarkCatalog(tb testing.TB) (goblade.Loader, map[string]goblade.CompiledTemplate) {
	tb.Helper()
	loader, err := benchviews.Loader()
	if err != nil {
		tb.Fatal(err)
	}
	catalog := map[string]goblade.CompiledTemplate{}
	for _, entry := range benchviews.Templates() {
		catalog[entry.View()] = entry
	}
	return loader, catalog
}

func checkBenchmark(tc benchmarkCase, tb testing.TB, engines []benchmarkEngine) []benchmarkRender {
	tb.Helper()
	warm := make([]benchmarkRender, 0, len(engines))
	var want string
	for _, engine := range engines {
		run := engine.new(tb)
		var stats goblade.CompiledStats
		got, err := run.string(goblade.WithCompiledStats(&stats))
		if err != nil {
			tb.Fatalf("%s: %v", engine.name, err)
		}
		if engine.name == "GobladeInterpreter" {
			want = got
			if want == "" || tc.count > 0 && strings.Count(want, tc.countTag) != tc.count ||
				tc.view == "collection" && strings.Count(want, "<section>") != 10 {
				tb.Fatal("unexpected benchmark output shape")
			}
		}
		checkBenchmarkHTML(tb, engine.name, got, want)
		if engine.name == "GobladeCompiled" {
			checkBenchmarkStats(tc, tb, stats)
		}
		if run.writer != nil {
			var out bytes.Buffer
			if err := run.writer(&out, goblade.WithCompiledStats(&stats)); err != nil {
				tb.Fatalf("%s writer: %v", engine.name, err)
			}
			checkBenchmarkHTML(tb, engine.name+" writer", out.String(), want)
			if engine.name == "GobladeCompiled" {
				checkBenchmarkStats(tc, tb, stats)
			}
		}
		warm = append(warm, run)
	}
	return warm
}

func checkBenchmarkStats(tc benchmarkCase, tb testing.TB, stats goblade.CompiledStats) {
	tb.Helper()
	if stats.CompiledViews == 0 || stats.FastOps == 0 {
		tb.Fatalf("generated path not exercised: %+v", stats)
	}
	if tc.view == "struct-to-html" && (stats.FallbackOps != 1 || stats.InterpreterFallbacks != 0) {
		tb.Fatalf("expected only the shared iterable expression to fall back, not field access: %+v", stats)
	}
}

func checkBenchmarkHTML(tb testing.TB, mode, got, want string) {
	tb.Helper()
	if got == want {
		return
	}
	i := 0
	for i < min(len(got), len(want)) && got[i] == want[i] {
		i++
	}
	tb.Fatalf("%s differs at byte %d (got %d bytes, want %d)\ngot:  %q\nwant: %q",
		mode, i, len(got), len(want), got[max(0, i-20):min(len(got), i+80)], want[max(0, i-20):min(len(want), i+80)])
}

func TestM7BenchmarkParity(t *testing.T) {
	loader, catalog := benchmarkCatalog(t)
	for _, tc := range benchmarkCases() {
		t.Run(tc.name, func(t *testing.T) {
			checkBenchmark(tc, t, tc.engines(t, loader, catalog))
		})
	}
}

func BenchmarkM7(b *testing.B) {
	loader, catalog := benchmarkCatalog(b)
	for _, tc := range benchmarkCases() {
		b.Run(tc.name, func(b *testing.B) {
			engines := tc.engines(b, loader, catalog)
			warm := checkBenchmark(tc, b, engines)
			b.Run("WarmString", func(b *testing.B) {
				for i, engine := range engines {
					b.Run(engine.name, func(b *testing.B) {
						b.ReportAllocs()
						for b.Loop() {
							if _, err := warm[i].string(); err != nil {
								b.Fatal(err)
							}
						}
					})
				}
			})
			if tc.view != "region" {
				b.Run("WarmWriter", func(b *testing.B) {
					for i, engine := range engines {
						b.Run(engine.name, func(b *testing.B) {
							var buf bytes.Buffer
							b.ReportAllocs()
							for b.Loop() {
								buf.Reset()
								if err := warm[i].writer(&buf); err != nil {
									b.Fatal(err)
								}
							}
						})
					}
				})
			}
			b.Run("ColdString", func(b *testing.B) {
				for _, engine := range engines {
					b.Run(engine.name, func(b *testing.B) {
						b.ReportAllocs()
						for b.Loop() {
							if _, err := engine.new(b).string(); err != nil {
								b.Fatal(err)
							}
						}
					})
				}
			})
		})
	}
}
