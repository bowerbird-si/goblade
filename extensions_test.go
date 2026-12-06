package goblade

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestExtensionsArgumentsBodiesAndComposers(t *testing.T) {
	key := NewStateKey[string]()
	var detached RenderBody
	var site string
	e := New(WithShare("label", "shared"),
		WithLoader(MemoryLoader(map[string]string{
			"layouts.page": `@check(left: label, 'pos', right: 3) @panel B @endpanel @skip@fail @endskip @repeat T @endrepeat @include('child')`,
			"child":        `{{ label }}:{{ extra }}`,
		})),
		WithCreator("layouts.*", func(c ViewContext) (map[string]any, error) {
			prev, _ := c.Lookup("label")
			return map[string]any{"label": fmt.Sprint(prev) + "+create"}, nil
		}),
		WithComposer("layouts.page", func(c ViewContext) (map[string]any, error) {
			prev, _ := c.Lookup("label")
			StateSet(c.State, key, "alive")
			return map[string]any{"label": fmt.Sprint(prev) + "+compose"}, nil
		}),
		WithComposer("child", func(c ViewContext) (map[string]any, error) {
			data, _ := StateGet(c.State, key)
			return map[string]any{"extra": data}, nil
		}),
		WithDirectiveFunc("check", func(ctx *DirectiveContext) (HTML, error) {
			if len(ctx.Args) != 3 || ctx.Args[0].Label != "left" || ctx.Args[1].Label != "" || ctx.Args[2].Label != "right" ||
				ctx.Args[0].Span.Start <= ctx.Span.Start || ctx.Args[2].Span.End > ctx.Span.End || ctx.Args[2].Value != 3 {
				t.Errorf("directive argument metadata: %#v at %#v", ctx.Args, ctx.Span)
			}
			if site != "" && site != ctx.Site {
				t.Errorf("unstable site: %s vs %s", site, ctx.Site)
			}
			site = ctx.Site
			return TrustedHTML(fmt.Sprint(ctx.Args[0].Value)), nil
		}),
		WithDirectiveFunc("fail", func(*DirectiveContext) (HTML, error) { t.Error("lazy body was not skipped"); return HTML{}, nil }),
		WithBlockDirective("panel", "endpanel", func(_ *DirectiveContext, h HTML) (HTML, error) { return TrustedHTML("[" + h.String() + "]"), nil }),
		WithLazyBlockDirective("skip", "endskip", func(_ *DirectiveContext, body RenderBody) (HTML, error) { detached = body; return HTML{}, nil }),
		WithLazyBlockDirective("repeat", "endrepeat", func(_ *DirectiveContext, body RenderBody) (HTML, error) {
			a, err := body()
			if err != nil {
				return HTML{}, err
			}
			b, err := body()
			if err != nil {
				return HTML{}, err
			}
			return TrustedHTML(a.String() + b.String()), nil
		}),
	)
	for range 2 {
		out, err := e.Render("layouts.page", map[string]any{"label": "caller"})
		want := "caller+create+compose [ B ]   T  T  caller+create+compose:alive"
		if err != nil || out != want {
			t.Fatalf("%q, %v; want %q", out, err, want)
		}
	}
	if _, err := detached(); err == nil {
		t.Fatal("body handle escaped the callback")
	}
}

func TestComponentPrefixNamespaceAndSharedState(t *testing.T) {
	key := NewStateKey[int]()
	e := New(WithTagNamespace("wire", "livewire"),
		WithLoader(MemoryLoader(map[string]string{"counter": `{{ n }}:{{ slot }}`})),
		WithComponentPrefix("livewire", func(c *ComponentContext) (HTML, error) {
			n, _ := StateGet(c.State, key)
			n++
			StateSet(c.State, key, n)
			slot, named, err := c.RenderSlots()
			if err != nil {
				return HTML{}, err
			}
			if c.Name == "counter" && c.Props["count"] != nil {
				h, ok := named["heading"].(Slot)
				if !ok || h.String() != "H" || c.Props["count"] != 2 {
					t.Errorf("prefix data: %#v %#v", c.Props, named)
				}
			}
			return c.RenderView("counter", map[string]any{"n": n, "slot": slot})
		}))
	out, err := e.RenderString(`<wire:counter :count="2"><x-slot:heading>H</x-slot:heading>A</wire:counter>|<livewire:counter>B</livewire:counter>|<x-livewire-counter>C</x-livewire-counter>|<svg:rect/>`, nil)
	if err != nil || out != "1:A|2:B|3:C|<svg:rect/>" {
		t.Fatalf("%q, %v", out, err)
	}
}

func TestRegionsEarlyFinishAndCatalogue(t *testing.T) {
	l := &mutableLoader{}
	text := `@let(local := 'caller')before @island('cart', label: title){{ local ?? 'fresh' }}:{{ title }} @if(true)@stopnow()@endif()@fail @endisland after`
	l.text.Store(&text)
	var selection RegionSelection
	e := New(WithLoader(l), WithRegionView("page"),
		WithRegionHandler("island", "endisland", true, func(r *RegionContext) (HTML, error) {
			if r.Args[1].Label != "label" || r.Args[1].Value != "Cart" {
				t.Errorf("opener args: %#v", r.Args)
			}
			if !r.Standalone {
				selection = r.Selection
			}
			return r.RenderBody(nil)
		}),
		WithDirectiveFunc("stopnow", func(ctx *DirectiveContext) (HTML, error) { return TrustedHTML("done "), ctx.CompleteRegion() }),
		WithDirectiveFunc("fail", func(*DirectiveContext) (HTML, error) { t.Error("region did not stop"); return HTML{}, nil }))
	data := map[string]any{"title": "Cart"}
	out, err := e.Render("page", data)
	if err != nil || out != "before caller:Cart done  after" {
		t.Fatalf("inline: %q, %v", out, err)
	}
	trusted, err := e.TrustedView("page")
	if err != nil {
		t.Fatal(err)
	}
	out, err = e.RenderRegion(trusted, "cart", data)
	if err != nil || out != "fresh:Cart done " {
		t.Fatalf("cold: %q, %v", out, err)
	}
	out, err = e.RenderSelectedRegion(selection, data)
	if err != nil || out != "fresh:Cart done " {
		t.Fatalf("replay: %q, %v", out, err)
	}
	for _, run := range []func() error{
		func() error { _, err := e.TrustedView("unregistered"); return err },
		func() error {
			_, err := New(WithLoader(l), WithRegionView("page")).RenderRegion(trusted, "cart", data)
			return err
		},
		func() error { _, err := e.RenderRegion(trusted, "missing", data); return err },
		func() error { _, err := e.RenderRegion(TrustedViewKey{}, "cart", data); return err },
	} {
		if err = run(); !errors.Is(err, ErrMissingView) {
			t.Fatalf("untrusted region: %v", err)
		}
	}
	text = strings.ReplaceAll(text, "before", "changed")
	l.text.Store(&text)
	_, err = e.RenderSelectedRegion(selection, data)
	if !errors.Is(err, ErrMissingView) {
		t.Fatalf("stale selection: %v", err)
	}
}

func TestRegionRejectsCompletionInCaptures(t *testing.T) {
	e := New(WithRegion("region", "endregion", true),
		WithDirectiveFunc("finish", func(ctx *DirectiveContext) (HTML, error) { return HTML{}, ctx.CompleteRegion() }))
	for _, src := range []string{
		`@finish`,
		`@region('one')@fragment('f')@finish()@endfragment()@endregion`,
		`@region('one')@push('s')@finish()@endpush()@endregion`,
	} {
		if _, err := e.RenderString(src, nil); !errors.Is(err, ErrRender) {
			t.Fatalf("%s: %v", src, err)
		}
	}
	out, err := e.RenderString(`@region('one')A @region('two')B @finish()ignored @endregion C @endregion D`, nil)
	if err != nil || out != "A B  C  D" {
		t.Fatalf("nested: %q, %v", out, err)
	}
}

func TestCallbackBudgetsAndCancellation(t *testing.T) {
	e := New(MaxOutputBytes(3), WithLazyBlockDirective("same", "endsame", func(_ *DirectiveContext, body RenderBody) (HTML, error) { return body() }))
	out, err := e.RenderString("@same()abc @endsame", nil)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("capture overflow: %q, %v", out, err)
	}
	out, err = e.RenderString("@same()abc@endsame", nil)
	if !errors.Is(err, ErrSyntax) {
		t.Fatalf("word boundary: %q, %v", out, err)
	}
	out, err = e.RenderString("@same()a-b\n@endsame", nil)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("newline overflow: %q, %v", out, err)
	}
	out, err = e.RenderString("@same()ab\n@endsame", nil)
	if err != nil || out != "ab\n" {
		t.Fatalf("unchanged capture should transfer: %q, %v", out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e = New(WithDirectiveFunc("cancel", func(d *DirectiveContext) (HTML, error) {
		cancel()
		return TrustedHTML("ignored"), d.ChargeWork(1)
	}))
	_, err = e.RenderString("@cancel", nil, WithContext(ctx))
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRegionEarlyCompletionSkipsOwnLayoutOnly(t *testing.T) {
	e := New(WithLoader(MemoryLoader(map[string]string{
		"page":  `@extends('outer')@region('one')@extends('missing')X @finish()ignored @endregion Z`,
		"outer": "OUT",
	})), WithRegionView("page"), WithRegion("region", "endregion", true),
		WithDirectiveFunc("finish", func(d *DirectiveContext) (HTML, error) { return HTML{}, d.CompleteRegion() }))
	x, err := e.TrustedView("page")
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.RenderRegion(x, "one", nil)
	if err != nil || out != "X " {
		t.Fatalf("independent region: %q, %v", out, err)
	}
	out, err = e.Render("page", nil)
	if err != nil || out != "X  Z\nOUT" {
		t.Fatalf("inline region: %q, %v", out, err)
	}
}

func TestExtensionPreservesSectionMarkersOnForward(t *testing.T) {
	e := New(WithLoader(MemoryLoader(map[string]string{
		"page":  `@extends('outer')@section('text')@pass A @parent Z @endpass @endsection`,
		"outer": `@section('text')parent @show`,
	})), WithLazyBlockDirective("pass", "endpass", func(_ *DirectiveContext, b RenderBody) (HTML, error) { return b() }))
	out, err := e.Render("page", nil)
	if err != nil || out != "A parent  Z  " {
		t.Fatalf("%q, %v", out, err)
	}
}
