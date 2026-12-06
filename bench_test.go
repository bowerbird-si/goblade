package goblade_test

import (
	"bytes"
	"fmt"
	"html/template"
	"testing"

	"github.com/bowerbird-si/goblade"
)

var benchmarkString string

func BenchmarkInterpreter(b *testing.B) {
	rows := make([]string, 100)
	for i := range rows {
		rows[i] = fmt.Sprintf("Row %d <Go> & Blade", i)
	}
	data := map[string]any{"Text": "Go < Blade & HTML", "Class": "active", "Rows": rows}
	const bladeRows = `@foreach(row in Rows)<tr><td>{{ row }}</td></tr>@endforeach`
	const goRows = `{{range .Rows}}<tr><td>{{.}}</td></tr>{{end}}`
	cases := []struct {
		name, blade, standard string
		extra                 map[string]string
	}{
		{name: "Echo", blade: `<p>{{ Text }}</p>`, standard: `<p>{{.Text}}</p>`},
		{name: "Table100", blade: "<table>" + bladeRows + "</table>", standard: "<table>" + goRows + "</table>"},
		{
			name:     "Layout",
			blade:    `@extends('layout')@section('content')<p>{{ Text }}</p>@endsection()@push('assets')<link rel="stylesheet" href="/app.css">@endpush`,
			extra:    map[string]string{"layout": `<head>@stack('assets')</head><main>@yield('content')</main>`},
			standard: `{{define "assets"}}<link rel="stylesheet" href="/app.css">{{end}}{{define "content"}}<p>{{.Text}}</p>{{end}}<head>{{template "assets" .}}</head><main>{{template "content" .}}</main>`,
		},
		{
			name:  "Components",
			blade: `<x-panel :class="Class" :title="Text"><x-slot:heading>{{ Text }}</x-slot:heading><x-content>{{ Text }}</x-content></x-panel>`,
			extra: map[string]string{
				"components.panel":   `<section {{ attributes.Merge({class:'panel'}) }}><h2>{{ heading }}</h2>{{ slot }}</section>`,
				"components.content": `<p>{{ slot }}</p>`,
			},
			standard: `{{define "heading"}}{{.Text}}{{end}}{{define "content"}}<p>{{.Text}}</p>{{end}}{{define "panel"}}<section class="panel {{.Class}}" title="{{.Text}}"><h2>{{template "heading" .}}</h2>{{template "content" .}}</section>{{end}}{{template "panel" .}}`,
		},
		{
			name:     "Fragment",
			blade:    `@fragment('heading')<p>{{ Text }}</p>@endfragment()<table>` + bladeRows + "</table>",
			standard: `{{define "heading"}}<p>{{.Text}}</p>{{end}}{{template "heading" .}}<table>` + goRows + "</table>",
		},
		{
			name:     "Region",
			blade:    `<header>Dashboard</header>@region('heading')<p>{{ Text }}</p>@finish()<table>` + bladeRows + "</table>@endregion<footer>End</footer>",
			standard: `{{define "heading"}}<p>{{.Text}}</p>{{end}}<header>Dashboard</header>{{template "heading" .}}<table>` + goRows + "</table><footer>End</footer>",
		},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			views := map[string]string{"page": tc.blade}
			for name, source := range tc.extra {
				views[name] = source
			}
			engine := goblade.New(goblade.WithLoader(goblade.MemoryLoader(views)), goblade.WithRegionView("page"),
				goblade.WithRegion("region", "endregion", true),
				goblade.WithDirectiveFunc("finish", func(d *goblade.DirectiveContext) (goblade.HTML, error) {
					return goblade.HTML{}, d.CompleteRegion()
				}))
			standard := template.Must(template.New("page").Parse(tc.standard))
			var opts []goblade.RenderOption
			render := func() (string, error) { return engine.Render("page", data, opts...) }
			execute := func(buf *bytes.Buffer) error { return standard.Execute(buf, data) }
			switch tc.name {
			case "Fragment":
				opts = []goblade.RenderOption{goblade.WithFragment("heading")}
				// html/template has no fragment capture. Execute the full page
				// and select the prefix before the table from its output.
				execute = func(buf *bytes.Buffer) error {
					if err := standard.Execute(buf, data); err != nil {
						return err
					}
					buf.Truncate(bytes.Index(buf.Bytes(), []byte("<table>")))
					return nil
				}
			case "Region":
				key, err := engine.TrustedView("page")
				if err != nil {
					b.Fatal(err)
				}
				selection, err := engine.SelectRegion(key, "heading")
				if err != nil {
					b.Fatal(err)
				}
				render = func() (string, error) { return engine.RenderSelectedRegion(selection, data) }
				// A named template makes an explicit short execution path.
				execute = func(buf *bytes.Buffer) error { return standard.ExecuteTemplate(buf, "heading", data) }
			}

			// Compile lazily compiled templates and check equivalent output
			// before starting any timer.
			want, err := render()
			if err != nil {
				b.Fatal(err)
			}
			var probe bytes.Buffer
			if err := execute(&probe); err != nil {
				b.Fatal(err)
			}
			if value := probe.String(); value != want {
				b.Fatalf("output mismatch\nGoblade: %q\nstdlib: %q", want, value)
			}

			b.Run("GobladeString", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := render(); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("StdlibString", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					var buf bytes.Buffer
					if err := execute(&buf); err != nil {
						b.Fatal(err)
					}
					benchmarkString = buf.String()
				}
			})
			if tc.name == "Region" {
				return // There is no RenderSelectedRegionTo.
			}
			probe.Reset()
			if err := engine.RenderTo(&probe, "page", data, opts...); err != nil || probe.String() != want {
				b.Fatalf("writer output mismatch: %q, %v", probe.String(), err)
			}
			b.Run("GobladeWriter", func(b *testing.B) {
				var buf bytes.Buffer
				b.ReportAllocs()
				for b.Loop() {
					buf.Reset()
					if err := engine.RenderTo(&buf, "page", data, opts...); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("StdlibWriter", func(b *testing.B) {
				var buf bytes.Buffer
				b.ReportAllocs()
				for b.Loop() {
					buf.Reset()
					if err := execute(&buf); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}
