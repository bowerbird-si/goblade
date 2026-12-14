package goblade_test

import (
	"errors"
	"fmt"
	"html"
	"strings"

	"github.com/bowerbird-si/goblade"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	views := goblade.MemoryLoader(map[string]string{
		"welcome": "<p>Hello {{ name }}</p>",
	})
	engine := goblade.New(goblade.WithLoader(views))
	output, err := engine.Render("welcome", map[string]any{"name": "Reader & Guest"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <p>Hello Reader &amp; Guest</p>
}

func ExampleNewEnvironment() {
	views := goblade.MemoryLoader(map[string]string{"home": "Hello {{ name }}"})
	env := goblade.NewEnvironment(goblade.WithLoader(views))
	output, err := env.Render("home", map[string]any{"name": "Go & Blade"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: Hello Go &amp; Blade
}

func ExampleEngine_RenderString() {
	env := goblade.NewEnvironment(goblade.MaxOutputBytes(1024))
	output, err := env.RenderString(`<p>{{ user?.Name ?? "Guest" }}</p>`, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <p>Guest</p>
}

func ExampleTrustedHTML() {
	env := goblade.New()
	data := map[string]any{
		"badge": goblade.TrustedHTML("<strong>New</strong>"), // Application-owned markup.
		"label": "<em>Account</em>",                          // Untrusted text.
	}
	output, err := env.RenderString("{{ badge }} {{ label }}", data)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <strong>New</strong> &lt;em&gt;Account&lt;/em&gt;
}

func ExampleNewAttributeBag() {
	bag, err := goblade.NewAttributeBag(goblade.Attribute{Name: "class", Value: "active"})
	if err != nil {
		fmt.Println(err)
		return
	}
	bag, err = bag.Merge(goblade.Attributes{{Name: "class", Value: "card"}}, true)
	if err != nil {
		fmt.Println(err)
		return
	}
	bag, err = bag.InsertBound("title", `"Go" & Blade`)
	if err != nil {
		fmt.Println(err)
		return
	}
	markup, err := bag.RenderHTML()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("<div %s></div>\n", markup)
	// Output: <div class="card active" title="&quot;Go&quot; &amp; Blade"></div>
}

func ExampleEngine_RenderFragment() {
	env := goblade.NewEnvironment(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"cart": `<header>Shop</header>@fragment('item')<b>{{ item }}</b>@endfragment()<footer>Cart</footer>`,
	})))
	output, err := env.RenderFragment("cart", "item", map[string]any{"item": "Pen & Paper"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <b>Pen &amp; Paper</b>
}

func ExampleWithPrependedLoader() {
	base := goblade.MemoryLoader(map[string]string{
		"banner": "<p>Default banner</p>",
		"footer": "<p>Base footer</p>",
	})
	override := goblade.MemoryLoader(map[string]string{
		"banner": "<p>Override banner</p>",
	})
	engine := goblade.New(
		goblade.WithLoader(base),
		goblade.WithPrependedLoader(override),
	)
	top, err := engine.Render("banner", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	bottom, err := engine.Render("footer", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(top + bottom)
	// Output: <p>Override banner</p><p>Base footer</p>
}

func ExampleWithSharedSections() {
	views := goblade.MemoryLoader(map[string]string{
		"define": `@section('notice', 'Maintenance at 02:00 UTC')`,
		"page":   `<aside>@yield('notice')</aside>`,
	})
	engine := goblade.New(goblade.WithLoader(views))
	state := goblade.NewRenderState(goblade.WithSharedSections())

	if _, err := engine.Render("define", nil, goblade.WithRenderState(state)); err != nil {
		fmt.Println(err)
		return
	}
	out, err := engine.Render("page", nil, goblade.WithRenderState(state))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: <aside>Maintenance at 02:00 UTC</aside>
}

func ExampleWithEchoSourceTransform() {
	engine := goblade.New(
		goblade.WithEchoSourceTransform(func(expr string) (string, error) {
			if strings.TrimSpace(expr) == "label" {
				return "shout(label)", nil
			}
			return expr, nil
		}),
		goblade.WithShare("shout", strings.ToUpper),
	)
	out, err := engine.RenderString(`<p>{{ label }}</p>`, map[string]any{"label": "ready"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: <p>READY</p>
}

type exampleAccount struct {
	Handle string
	Active bool
}

func (a exampleAccount) DisplayName() string { return "@" + a.Handle }

func ExampleWithShare() {
	engine := goblade.New(
		goblade.WithShare("formatCents", func(cents int) string {
			return fmt.Sprintf("$%d.%02d", cents/100, cents%100)
		}),
	)
	out, err := engine.RenderString(
		`<p>{{ account.DisplayName() }}: {{ formatCents(total) }}</p>`,
		map[string]any{
			"account": exampleAccount{Handle: "reader", Active: true},
			"total":   1250,
		},
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: <p>@reader: $12.50</p>
}

func ExampleWithDirectiveFunc() {
	engine := goblade.New(
		goblade.WithDirectiveFunc("pill", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
			if len(ctx.Args) != 1 {
				return goblade.HTML{}, fmt.Errorf("@pill expects one label")
			}
			return goblade.TrustedHTML(`<span class="pill">` + html.EscapeString(fmt.Sprint(ctx.Args[0].Value)) + `</span>`), nil
		}),
		goblade.WithCondition("feature", func(ctx *goblade.DirectiveContext) (bool, error) {
			return len(ctx.Args) == 1 && ctx.Args[0].Value == "beta", nil
		}),
	)
	out, err := engine.RenderString(`@feature('beta')@pill('v0.6 & ready')@endfeature`, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: <span class="pill">v0.6 &amp; ready</span>
}

func ExampleEngine_Render_layoutsAndStacks() {
	views := goblade.MemoryLoader(map[string]string{
		"layout": `<main>@yield('content')</main>@stack('scripts')`,
		"home": "@extends('layout')\n" +
			"@section('content')<h1>{{ title }}</h1>@endsection\n" +
			"@push('scripts')<script src=\"/app.js\"></script>@endpush",
	})
	engine := goblade.New(goblade.WithLoader(views))
	out, err := engine.Render("home", map[string]any{"title": "Dashboard"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: <main><h1>Dashboard</h1></main><script src="/app.js"></script>
}

func ExampleEngine_Render_componentsAndSlots() {
	views := goblade.MemoryLoader(map[string]string{
		"components.panel": `@props({tone: 'neutral'})<section {{ attributes.Merge({class: 'panel'}) }}><h2>{{ heading }}</h2><div>{{ slot }}</div><small>{{ tone }}</small></section>`,
		"page":             `<x-panel tone="info" class="summary"><x-slot:heading>{{ title }}</x-slot:heading><p>{{ body }}</p></x-panel>`,
	})
	engine := goblade.New(goblade.WithLoader(views))
	out, err := engine.Render("page", map[string]any{"title": "Status", "body": "All checks passed"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: <section class="panel summary"><h2>Status</h2><div><p>All checks passed</p></div><small>info</small></section>
}

func ExampleEngine_Render_loopsAndCollections() {
	engine := goblade.New()
	src := `@foreach(item in collect(tags).unique().values())` +
		`{{ loop.Iteration }}.{{ item }}@if(!loop.Last), @endif()` +
		`@endforeach`
	out, err := engine.RenderString(src, map[string]any{
		"tags": []string{"go", "blade", "go"},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: 1.go, 2.blade
}

type exampleAlert struct {
	Tone    string
	Message string
	Visible bool
}

func (a exampleAlert) ShouldRender() bool { return a.Visible }
func (a exampleAlert) Template() string {
	return `<div {{ attributes.Except('tone', 'message').Merge({class: 'alert-' + Tone}) }}>{{ Message }}</div>`
}

func ExampleWithComponent() {
	engine := goblade.New(
		goblade.WithComponent("alert", func(ctx *goblade.ComponentContext) (goblade.Component, error) {
			msg, ok := ctx.Props["message"].(string)
			return exampleAlert{
				Tone:    fmt.Sprint(ctx.Props["tone"]),
				Message: msg,
				Visible: ok && msg != "",
			}, nil
		}),
	)
	out, err := engine.RenderString(`<x-alert tone="info" message="Saved" class="banner" />`, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: <div class="alert-info banner">Saved</div>
}

func ExampleNewAttributeBag_prepends() {
	bag, err := goblade.NewAttributeBag(
		goblade.Attribute{Name: "class", Value: "active"},
		goblade.Attribute{Name: "data-controller", Value: "modal"},
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	bag, err = bag.Merge(goblade.Attributes{
		{Name: "class", Value: "card"},
		{Name: "data-controller", Value: bag.Prepends("base")},
	}, true)
	if err != nil {
		fmt.Println(err)
		return
	}
	markup, err := bag.RenderHTML()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(markup)
	// Output: class="card active" data-controller="base modal"
}

func ExampleMaxWork() {
	engine := goblade.New(goblade.MaxWork(10))
	_, err := engine.RenderString(`@for(i := 0; i < 100; i++){{ i }}@endfor`, nil)
	fmt.Println(errors.Is(err, goblade.ErrLimit))
	// Output: true
}

func ExampleNewRestricted() {
	restricted := goblade.NewRestricted(goblade.RestrictedPolicyV1())
	out, err := restricted.RenderJSON(
		`<p>Hello {{ user?.name ?? 'guest' }} (@bool(ready))</p>`,
		[]byte(`{"user":{"name":"Reader & Guest"},"ready":true}`),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output: <p>Hello Reader &amp; Guest (true)</p>
}

func ExampleWithComponentPrefixOptions() {
	engine := goblade.New(
		goblade.WithComponentPrefixOptions("ui", func(ctx *goblade.ComponentContext) (goblade.HTML, error) {
			body, _, err := ctx.RenderSlots()
			if err != nil {
				return goblade.HTML{}, err
			}
			tag := ""
			if op := ctx.Opener(); op != nil {
				tag = op.SourceName()
			}
			return goblade.TrustedHTML(`<div data-tag="` + html.EscapeString(tag) + `">` + body.String() + `</div>`), nil
		}, goblade.PreserveSlots(), goblade.PreserveClosingNewline()),
	)
	out, err := engine.RenderString("<ui:box>  kept  </ui:box>\nnext", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(out)
	// Output:
	// <div data-tag="box">  kept  </div>
	// next
}
