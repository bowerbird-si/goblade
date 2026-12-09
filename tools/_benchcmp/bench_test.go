package benchcmp

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"strings"
	"testing"

	"github.com/CloudyKit/jet/v6"
	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/benchviews"
	"github.com/flosch/pongo2/v6"
)

const benchmarkRows = 1_000

type cmpCase struct {
	name, view string
	deps       []string
	data       map[string]any
	stdlib     string
	pongoFiles map[string]string
	jetFiles   map[string]string
}

func cases() []cmpCase {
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
	heading := map[string]any{"Title": "Cities & regions", "Subtitle": "Browse <all> cities", "Active": true, "Archived": false}
	rows := map[string]any{"Rows": dynamic}
	typedRows := map[string]any{"Rows": typed}

	return []cmpCase{
		{
			name:   "PlainText",
			view:   "plain",
			stdlib: "<!doctype html><main><h1>Cities</h1><p>Browse the directory.</p></main>\n",
			pongoFiles: map[string]string{
				"main": "<!doctype html><main><h1>Cities</h1><p>Browse the directory.</p></main>\n",
			},
			jetFiles: map[string]string{
				"main": "<!doctype html><main><h1>Cities</h1><p>Browse the directory.</p></main>\n",
			},
		},
		{
			name:   "Interpolation",
			view:   "interpolation",
			data:   heading,
			stdlib: "<h1>{{.Title}}</h1><p>{{.Subtitle}}</p>\n",
			pongoFiles: map[string]string{
				"main": "<h1>{{ Title }}</h1><p>{{ Subtitle }}</p>\n",
			},
			jetFiles: map[string]string{
				"main": "<h1>{{ Title }}</h1><p>{{ Subtitle }}</p>\n",
			},
		},
		{
			name:   "Conditionals",
			view:   "conditionals",
			data:   heading,
			stdlib: "<header>{{if .Archived}}<h1>Archived</h1>{{else if .Active}}<h1>{{.Title}}</h1>{{else}}<h1>Inactive</h1>{{end}}</header><aside>{{if .Archived}}<p>Archived</p>{{else}}<p>{{.Subtitle}}</p>{{end}}</aside>\n",
			pongoFiles: map[string]string{
				"main": "<header>{% if Archived %}<h1>Archived</h1>{% elif Active %}<h1>{{ Title }}</h1>{% else %}<h1>Inactive</h1>{% endif %}</header><aside>{% if Archived %}<p>Archived</p>{% else %}<p>{{ Subtitle }}</p>{% endif %}</aside>\n",
			},
			jetFiles: map[string]string{
				"main": "<header>{{ if Archived }}<h1>Archived</h1>{{ else if Active }}<h1>{{ Title }}</h1>{{ else }}<h1>Inactive</h1>{{ end }}</header><aside>{{ if Archived }}<p>Archived</p>{{ else }}<p>{{ Subtitle }}</p>{{ end }}</aside>\n",
			},
		},
		{
			name:   "Loop1000",
			view:   "loop",
			data:   rows,
			stdlib: "<table>{{range .Rows}}<tr><td>{{.Name}}</td><td>{{.Rank}}</td></tr>{{end}}</table>\n",
			pongoFiles: map[string]string{
				"main": "<table>{% for r in Rows %}<tr><td>{{ r.Name }}</td><td>{{ r.Rank }}</td></tr>{% endfor %}</table>\n",
			},
			jetFiles: map[string]string{
				"main": "<table>{{ range _, r := Rows }}<tr><td>{{ r.Name }}</td><td>{{ r.Rank }}</td></tr>{{ end }}</table>\n",
			},
		},
		{
			name:   "Includes1000",
			view:   "includes",
			deps:   []string{"row"},
			data:   rows,
			stdlib: `{{define "row"}}<tr><td>{{.Name}}</td><td>{{.Rank}}</td></tr>` + "\n" + `{{end}}<table>{{range .Rows}}{{template "row" .}}{{end}}</table>` + "\n",
			pongoFiles: map[string]string{
				"row":  "<tr><td>{{ row.Name }}</td><td>{{ row.Rank }}</td></tr>\n",
				"main": `<table>{% for row in Rows %}{% include "row" %}{% endfor %}</table>` + "\n",
			},
			jetFiles: map[string]string{
				"row":  "<tr><td>{{ .Name }}</td><td>{{ .Rank }}</td></tr>\n",
				"main": `<table>{{ range _, row := Rows }}{{ include "row" row }}{{ end }}</table>` + "\n",
			},
		},
		{
			name:   "Layout",
			view:   "layout",
			deps:   []string{"frame"},
			data:   heading,
			stdlib: `{{define "title"}}{{.Title}}{{end}}{{define "content"}}<p>{{.Subtitle}}</p>{{end}}{{define "assets"}}<link rel="stylesheet" href="/app.css">{{end}}<head><title>{{template "title" .}}</title>{{template "assets" .}}</head><main>{{template "content" .}}</main>` + "\n",
			pongoFiles: map[string]string{
				"frame": `<head><title>{% block title %}{% endblock %}</title>{% block assets %}{% endblock %}</head><main>{% block content %}{% endblock %}</main>` + "\n",
				"main":  `{% extends "frame" %}{% block title %}{{ Title }}{% endblock %}{% block assets %}<link rel="stylesheet" href="/app.css">{% endblock %}{% block content %}<p>{{ Subtitle }}</p>{% endblock %}`,
			},
			jetFiles: map[string]string{
				"frame": `<head><title>{{ block title() }}{{ end }}</title>{{ block assets() }}{{ end }}</head><main>{{ block body() }}{{ end }}</main>` + "\n",
				"main":  `{{ extends "frame" }}{{ block title() }}{{ Title }}{{ end }}{{ block assets() }}<link rel="stylesheet" href="/app.css">{{ end }}{{ block body() }}<p>{{ Subtitle }}</p>{{ end }}`,
			},
		},
		{
			name:   "StructToHTML1000",
			view:   "struct-to-html",
			data:   typedRows,
			stdlib: "<table>{{range .Rows}}<tr><td>{{.Name}}</td><td>{{.Rank}}</td></tr>{{end}}</table>\n",
			pongoFiles: map[string]string{
				"main": "<table>{% for r in Rows %}<tr><td>{{ r.Name }}</td><td>{{ r.Rank }}</td></tr>{% endfor %}</table>\n",
			},
			jetFiles: map[string]string{
				"main": "<table>{{ range _, r := Rows }}<tr><td>{{ r.Name }}</td><td>{{ r.Rank }}</td></tr>{{ end }}</table>\n",
			},
		},
	}
}

type memPongoLoader map[string]string

func (m memPongoLoader) Abs(_, name string) string { return name }
func (m memPongoLoader) Get(path string) (io.Reader, error) {
	s, ok := m[path]
	if !ok {
		return nil, fmt.Errorf("missing pongo2 template %q", path)
	}
	return strings.NewReader(s), nil
}

func normalizeHTML(s string) string {
	// Normalize engine-specific quote/entity spelling (&#34; vs &quot;, &#39; vs &#039;).
	r := strings.NewReplacer("&#34;", "&quot;", "&#39;", "&#039;", "&apos;", "&#039;")
	return strings.TrimSpace(r.Replace(s))
}

type engineRunner struct {
	name string
	run  func() (string, error)
}

func buildEngines(tb testing.TB, tc cmpCase, loader goblade.Loader, catalog map[string]goblade.CompiledTemplate) []engineRunner {
	tb.Helper()
	interp := goblade.New(goblade.WithLoader(loader))
	var entries []goblade.CompiledTemplate
	for _, name := range append([]string{tc.view}, tc.deps...) {
		entries = append(entries, catalog[name])
	}
	compiled := goblade.New(goblade.WithLoader(loader), goblade.WithCompiled(entries...))
	std := template.Must(template.New("page").Parse(tc.stdlib))

	pongoSet := pongo2.NewSet("bench", memPongoLoader(tc.pongoFiles))
	pongoTmpl, err := pongoSet.FromFile("main")
	if err != nil {
		tb.Fatalf("pongo2 parse %s: %v", tc.name, err)
	}
	pongoCtx := pongo2.Context(tc.data)

	jetLoader := jet.NewInMemLoader()
	for k, v := range tc.jetFiles {
		jetLoader.Set(k, v)
	}
	jetSet := jet.NewSet(jetLoader)
	jetTmpl, err := jetSet.GetTemplate("main")
	if err != nil {
		tb.Fatalf("jet parse %s: %v", tc.name, err)
	}
	jetVars := make(jet.VarMap)
	for k, v := range tc.data {
		jetVars.Set(k, v)
	}

	return []engineRunner{
		{"GobladeInterpreter", func() (string, error) { return interp.Render(tc.view, tc.data) }},
		{"GobladeCompiled", func() (string, error) { return compiled.Render(tc.view, tc.data) }},
		{"Stdlib", func() (string, error) {
			var buf bytes.Buffer
			err := std.Execute(&buf, tc.data)
			return buf.String(), err
		}},
		{"Pongo2", func() (string, error) { return pongoTmpl.Execute(pongoCtx) }},
		{"Jet", func() (string, error) {
			var buf bytes.Buffer
			err := jetTmpl.Execute(&buf, jetVars, nil)
			return buf.String(), err
		}},
	}
}

func TestMultiEngineParity(t *testing.T) {
	loader, err := benchviews.Loader()
	if err != nil {
		t.Fatal(err)
	}
	catalog := map[string]goblade.CompiledTemplate{}
	for _, entry := range benchviews.Templates() {
		catalog[entry.View()] = entry
	}
	for _, tc := range cases() {
		t.Run(tc.name, func(t *testing.T) {
			var want string
			for _, eng := range buildEngines(t, tc, loader, catalog) {
				got, err := eng.run()
				if err != nil {
					t.Fatalf("%s/%s: %v", tc.name, eng.name, err)
				}
				norm := normalizeHTML(got)
				if want == "" {
					want = norm
				} else if norm != want {
					t.Fatalf("%s/%s output mismatch:\ngot:  %q\nwant: %q", tc.name, eng.name, norm[:min(len(norm), 200)], want[:min(len(want), 200)])
				}
			}
		})
	}
}

func BenchmarkMultiEngine(b *testing.B) {
	loader, err := benchviews.Loader()
	if err != nil {
		b.Fatal(err)
	}
	catalog := map[string]goblade.CompiledTemplate{}
	for _, entry := range benchviews.Templates() {
		catalog[entry.View()] = entry
	}

	for _, tc := range cases() {
		b.Run(tc.name, func(b *testing.B) {
			var want string
			for _, eng := range buildEngines(b, tc, loader, catalog) {
				got, err := eng.run()
				if err != nil {
					b.Fatalf("%s/%s: %v", tc.name, eng.name, err)
				}
				if want == "" {
					want = normalizeHTML(got)
				} else if normalizeHTML(got) != want {
					b.Fatalf("%s/%s output mismatch:\ngot:  %q\nwant: %q", tc.name, eng.name, normalizeHTML(got)[:min(len(normalizeHTML(got)), 200)], want[:min(len(want), 200)])
				}
				b.Run(eng.name, func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for range b.N {
						out, err := eng.run()
						if err != nil || len(out) == 0 {
							b.Fatalf("render failed: %v", err)
						}
					}
				})
			}
		})
	}
}
