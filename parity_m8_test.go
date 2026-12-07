package goblade_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
)

func TestSharedSectionsAcrossRenders(t *testing.T) {
	t.Parallel()
	views := goblade.MemoryLoader(map[string]string{
		"seed":   "@section('head')child @parent @endsection\n@section('body', 'seed-body')",
		"parent": "@section('head', 'from-parent')\n@section('body') +more @append",
		"page":   "[@yield('head')]|[@yield('body')]|[@yield('missing', 'fallback @@parent')]|@section('inline')inline @@parent @show",
	})
	e := goblade.New(goblade.WithLoader(views))

	state := goblade.NewRenderState(goblade.WithSharedSections())
	if got, err := e.Render("seed", nil, goblade.WithRenderState(state)); err != nil || got != "" {
		t.Fatalf("seed = %q, %v", got, err)
	}
	if got, err := e.Render("parent", nil, goblade.WithRenderState(state)); err != nil || got != "" {
		t.Fatalf("parent = %q, %v", got, err)
	}
	got, err := e.Render("page", nil, goblade.WithRenderState(state))
	if err != nil {
		t.Fatal(err)
	}
	want := "[child from-parent ]|[seed-body +more ]|[fallback @parent]|inline @parent "
	if got != want {
		t.Fatalf("page = %q, want %q", got, want)
	}

	// RenderSections observes shared sections accumulated in state.
	sections, err := e.RenderSections("page", nil, goblade.WithRenderState(state))
	if err != nil {
		t.Fatal(err)
	}
	if sections["head"] != "child from-parent " || sections["body"] != "seed-body +more " {
		t.Fatalf("RenderSections = %#v", sections)
	}

	// Without WithSharedSections, each render starts with an empty section table.
	isolated := goblade.NewRenderState()
	if _, err := e.Render("seed", nil, goblade.WithRenderState(isolated)); err != nil {
		t.Fatal(err)
	}
	gotIsolated, err := e.Render("page", nil, goblade.WithRenderState(isolated))
	if err != nil {
		t.Fatal(err)
	}
	wantIsolated := "[]|[]|[fallback @parent]|inline @parent "
	if gotIsolated != wantIsolated {
		t.Fatalf("isolated = %q, want %q", gotIsolated, wantIsolated)
	}
}

func TestPrependedLoaderPrecedence(t *testing.T) {
	t.Parallel()
	base := goblade.ChainLoader([]goblade.Loader{
		goblade.MemoryLoader(map[string]string{
			"page":   "@include('header')|@include('footer')|@include('pkg::badge')",
			"header": "base-header",
			"footer": "base-footer",
		}),
	}, map[string]goblade.Loader{
		"pkg": goblade.MemoryLoader(map[string]string{
			"badge": "pkg-badge",
		}),
	})
	firstOverride := goblade.MemoryLoader(map[string]string{
		"header": "first-header",
		"footer": "first-footer",
	})
	secondOverride := goblade.MemoryLoader(map[string]string{
		"header": "second-header",
	})

	e := goblade.New(
		goblade.WithLoader(base),
		goblade.WithPrependedLoader(firstOverride),
		goblade.WithPrependedLoader(secondOverride),
	)
	got, err := e.Render("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "second-header|first-footer|pkg-badge"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEchoSourceTransform(t *testing.T) {
	t.Parallel()
	views := goblade.MemoryLoader(map[string]string{
		"page": `{{ token }}|{!! raw !!}|@{{ token }}|@verbatim{{ token }}@endverbatim|{{-- {{ token }} --}}`,
	})
	e := goblade.New(
		goblade.WithLoader(views),
		goblade.WithEchoSourceTransform(func(expr string) (string, error) {
			if strings.TrimSpace(expr) == "token" {
				return "step1", nil
			}
			return expr, nil
		}),
		goblade.WithEchoSourceTransform(func(expr string) (string, error) {
			if strings.TrimSpace(expr) == "step1" {
				return "'rewritten'", nil
			}
			return expr, nil
		}),
	)
	got, err := e.Render("page", map[string]any{
		"token": "original",
		"raw":   goblade.TrustedHTML("<b>ok</b>"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "rewritten|<b>ok</b>|{{ token }}|{{ token }}|"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Oversized transform output enforces ErrLimit.
	limited := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{"big": `{{ x }}`})),
		goblade.MaxSourceBytes(32),
		goblade.WithEchoSourceTransform(func(string) (string, error) {
			return "'" + strings.Repeat("a", 64) + "'", nil
		}),
	)
	if _, err := limited.Render("big", nil); !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("expected ErrLimit, got %v", err)
	}
}

func TestPHPCollectionStringAndObjectKeys(t *testing.T) {
	if !formatBridgeEnabled {
		t.Skip("requires default formatting namespaces (built with goblade_no_format)")
	}
	t.Parallel()
	e := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"page": `{{ php.strval(collect([])) }}|@foreach(k, v in php.json_decode('{"2":"obj"}')){{ php.is_string(k) ? k : 'int' }}={{ v }}@endforeach|@foreach(k, v in php.json_decode('{"2":"arr"}', true)){{ php.is_string(k) ? 'str' : k }}={{ v }}@endforeach`,
	})))
	got, err := e.Render("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[]|2=obj|2=arr"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
