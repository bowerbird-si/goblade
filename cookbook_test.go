package goblade_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/goblade"
)

func TestHomeExamples(t *testing.T) {
	views := goblade.MemoryLoader(map[string]string{
		"welcome": "<p>Hello {{ name }}</p>",
	})
	engine := goblade.New(goblade.WithLoader(views))
	output, err := engine.Render("welcome", map[string]any{"name": "Go & Blade"})
	if err != nil {
		t.Fatal(err)
	}
	if output != "<p>Hello Go &amp; Blade</p>" {
		t.Fatalf("got %q", output)
	}
}

func TestCookbookLayoutsStacksAndFragments(t *testing.T) {
	views := goblade.MemoryLoader(map[string]string{
		"layouts.app": `<!doctype html><html><head>@stack('styles')</head><body>@yield('body')</body></html>`,
		"orders.index": strings.Join([]string{
			`@extends('layouts.app')`,
			`@push('styles')<link rel="stylesheet" href="/orders.css">@endpush`,
			`@section('body')`,
			`<main>`,
			`@fragment('rows')`,
			`<ul>@foreach(item in items)<li>{{ item }}</li>@endforeach</ul>`,
			`@endfragment`,
			`</main>`,
			`@endsection`,
		}, "\n"),
	})
	engine := goblade.New(goblade.WithLoader(views))
	data := map[string]any{"items": []string{"Starter", "Pro"}}

	full, err := engine.Render("orders.index", data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full, `<link rel="stylesheet" href="/orders.css">`) ||
		!strings.Contains(full, `<ul><li>Starter</li><li>Pro</li></ul>`) {
		t.Fatalf("unexpected full render: %q", full)
	}

	partial, err := engine.RenderFragment("orders.index", "rows", data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(partial) != `<ul><li>Starter</li><li>Pro</li></ul>` {
		t.Fatalf("unexpected fragment: %q", partial)
	}
}

func TestCookbookComponentsSlotsAndAware(t *testing.T) {
	views := goblade.MemoryLoader(map[string]string{
		"components.panel": strings.Join([]string{
			`@props({tone: 'neutral'})`,
			`<section {{ attributes.Merge({class: 'panel'}) }}>`,
			`<h2>{{ heading }}</h2>`,
			`<div>{{ slot }}</div>`,
			`</section>`,
		}, "\n"),
		"components.badge": strings.Join([]string{
			`@aware({tone: 'neutral'})`,
			`<span class="badge-{{ tone }}">{{ slot }}</span>`,
		}, "\n"),
		"dashboard": strings.Join([]string{
			`<x-panel tone="info" class="summary">`,
			`<x-slot:heading>{{ title }}</x-slot:heading>`,
			`<p><x-badge>Live</x-badge> {{ body }}</p>`,
			`</x-panel>`,
		}, "\n"),
	})
	engine := goblade.New(goblade.WithLoader(views))
	out, err := engine.Render("dashboard", map[string]any{
		"title": "System Status",
		"body":  "All checks passed & ready",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<section class="panel summary">`,
		`<h2>System Status</h2>`,
		`<span class="badge-info">Live</span> All checks passed &amp; ready`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCookbookExpressionsCollectionsAndFormatting(t *testing.T) {
	if !formatBridgeEnabled {
		t.Skip("requires default formatting namespaces (built with goblade_no_format)")
	}
	type Product struct {
		Name   string `blade:"title"`
		Price  float64
		Secret string `blade:"-"`
	}
	views := goblade.MemoryLoader(map[string]string{
		"catalog": strings.Join([]string{
			`<h1>{{ str.slug(heading) }}</h1>`,
			`<p>{{ seller?.Label ?? 'Direct' }} · {{ number.currency(product.Price, 'EUR') }}</p>`,
			`<p>Total items: {{ collect(tags).count() }}</p>`,
			`<p>Hidden: {{ product.Secret ?? 'redacted' }}</p>`,
			`<time>{{ carbon.format(issued, 'Y-m-d') }}</time>`,
			`<script>const cfg = @js(meta);</script>`,
		}, "\n"),
	})
	engine := goblade.New(goblade.WithLoader(views))
	out, err := engine.Render("catalog", map[string]any{
		"heading": "Winter Field Gear",
		"seller":  nil,
		"product": Product{Name: "Lantern", Price: 49.5, Secret: "cost-12"},
		"tags":    []string{"camp", "light", "winter"},
		"issued":  time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC),
		"meta":    map[string]any{"currency": "EUR", "tax": 21},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<h1>winter-field-gear</h1>",
		"<p>Direct · €49.50</p>",
		"<p>Total items: 3</p>",
		"<p>Hidden: redacted</p>",
		"<time>2026-12-06</time>",
		`JSON.parse('{\u0022currency\u0022:\u0022EUR\u0022,\u0022tax\u0022:21}')`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCookbookExtensionsAndRegions(t *testing.T) {
	views := goblade.MemoryLoader(map[string]string{
		"page": `@region('counter')<span>{{ count }}</span>@endregion|@feature('beta')<b>Beta</b>@endfeature|@badge('v0.1')|{{ sharedLabel }}`,
	})
	engine := goblade.New(
		goblade.WithLoader(views),
		goblade.WithRegion("region", "endregion", false),
		goblade.WithRegionView("page"),
		goblade.WithCondition("feature", func(ctx *goblade.DirectiveContext) (bool, error) {
			return len(ctx.Args) > 0 && ctx.Args[0].Value == "beta", nil
		}),
		goblade.WithDirectiveFunc("badge", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
			label, _ := ctx.Args[0].Value.(string)
			return goblade.TrustedHTML(`<em class="tag">` + label + `</em>`), nil
		}),
		goblade.WithComposer("page", func(goblade.ViewContext) (map[string]any, error) {
			return map[string]any{"sharedLabel": "Catalog"}, nil
		}),
	)

	full, err := engine.Render("page", map[string]any{"count": 3})
	if err != nil {
		t.Fatal(err)
	}
	if full != `<span>3</span>|<b>Beta</b>|<em class="tag">v0.1</em>|Catalog` {
		t.Fatalf("full = %q", full)
	}

	// Pin a trusted region selection and re-render only that region without the rest of the page.
	key, err := engine.TrustedView("page")
	if err != nil {
		t.Fatal(err)
	}
	sel, err := engine.SelectRegion(key, "counter")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := engine.RenderSelectedRegion(sel, map[string]any{"count": 42})
	if err != nil {
		t.Fatal(err)
	}
	if updated != `<span>42</span>` {
		t.Fatalf("updated region = %q", updated)
	}
}

func TestCookbookLimitsStrictKeysAndDiagnostics(t *testing.T) {
	views := goblade.MemoryLoader(map[string]string{
		"loop":    `@for(i := 0; i < 50; i++){{ i }}@endfor`,
		"missing": `<p>{{ missingKey }}</p>`,
	})
	engine := goblade.New(
		goblade.WithLoader(views),
		goblade.MaxIterations(10),
		goblade.WithStrictMissingKeys(true),
	)

	_, err := engine.Render("loop", nil)
	if !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("expected ErrLimit, got %v", err)
	}
	var bladeErr *goblade.Error
	if !errors.As(err, &bladeErr) || bladeErr.View != "loop" {
		t.Fatalf("expected *goblade.Error for view loop, got %+v", bladeErr)
	}

	_, err = engine.Render("missing", map[string]any{})
	if !errors.Is(err, goblade.ErrMissingKey) {
		t.Fatalf("expected ErrMissingKey on strict missing key, got %v", err)
	}
}
