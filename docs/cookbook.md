# Cookbook

Compiled recipes for layouts and fragments, components and slots, Go-first formatting helpers, custom directives and regions, limits and Laravel for Go views.

Every snippet below is compiled and verified in [cookbook_test.go](../cookbook_test.go) and [laravel/cookbook_test.go](../laravel/cookbook_test.go).

## 1. Compose layouts, stacks and partial fragments

Use `@extends`, `@section`, `@yield` and `@push`/`@stack` for full page renders, and wrap dynamic lists in `@fragment('rows')` so HTMX or partial-update endpoints can return just the fragment via `RenderFragment`.

```go
package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade"
)

func main() {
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
		panic(err)
	}
	partial, err := engine.RenderFragment("orders.index", "rows", data)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(full), strings.TrimSpace(partial))
	// <ul><li>Starter</li><li>Pro</li></ul>
}
```

## 2. Build anonymous components with `@props`, `@aware` and named slots

Place reusable components under `components.*`, merge caller classes with `attributes.Merge`, declare named slots with `<x-slot:heading>`, and let nested child components read parent props with `@aware`.

```go
package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade"
)

func main() {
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
		panic(err)
	}
	fmt.Println(out)
	// Contains: <section class="panel summary">
	//           <h2>System Status</h2>
	//           <span class="badge-info">Live</span> All checks passed &amp; ready
}
```

## 3. Use Go-first expressions, struct tags, collections and formatting helpers

Access exported Go struct fields (hiding sensitive fields with `blade:"-"`), safely guard nil values with `?.` and `??`, format slugs/currency/dates with built-in `str`, `number` and `carbon` helpers, and embed JSON safely in scripts with `@js`.

```go
package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bowerbird-si/goblade"
)

func main() {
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
		panic(err)
	}
	fmt.Println(out)
}
```

## 4. Register custom directives, conditions, composers and regions

Extend an `Engine` with `WithCondition`, `WithDirectiveFunc`, `WithComposer`, and independently addressable regions (`WithRegion`, `WithRegionView`, `TrustedView`, `SelectRegion`, `RenderSelectedRegion`).

```go
package main

import (
	"fmt"

	"github.com/bowerbird-si/goblade"
)

func main() {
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
		panic(err)
	}
	fmt.Println(full) // <span>3</span>|<b>Beta</b>|<em class="tag">v0.1</em>|Catalog

	// Pin a trusted region selection and re-render only that region.
	key, err := engine.TrustedView("page")
	if err != nil {
		panic(err)
	}
	sel, err := engine.SelectRegion(key, "counter")
	if err != nil {
		panic(err)
	}
	updated, err := engine.RenderSelectedRegion(sel, map[string]any{"count": 42})
	if err != nil {
		panic(err)
	}
	fmt.Println(updated) // <span>42</span>
}
```

## 5. Enforce render budgets, strict missing keys and structured diagnostics

Tighten `MaxIterations` or enable `WithStrictMissingKeys(true)` to catch runaway loops and typos, then inspect failures with `errors.Is` and `errors.As`.

```go
package main

import (
	"errors"
	"fmt"

	"github.com/bowerbird-si/goblade"
)

func main() {
	views := goblade.MemoryLoader(map[string]string{
		"loop":    `@for(i := 0; i < 50; i++){{ i }}@endfor`,
		"missing": `<p>{{ missingKey }}</p>`,
	})
	engine := goblade.New(
		goblade.WithLoader(views),
		goblade.MaxIterations(10),
		goblade.WithStrictMissingKeys(true),
	)

	if _, err := engine.Render("loop", nil); errors.Is(err, goblade.ErrLimit) {
		var bladeErr *goblade.Error
		if errors.As(err, &bladeErr) {
			fmt.Printf("limit hit in %s:%d:%d\n", bladeErr.View, bladeErr.Line, bladeErr.Col)
		}
	}

	if _, err := engine.Render("missing", map[string]any{}); errors.Is(err, goblade.ErrMissingKey) {
		fmt.Println("strict missing key caught")
	}
}
```

## 6. Wire `goblade/laravel` into Laravel for Go and assert with `bladetest`

Register `blade.Package(...)` with allowlisted config and authorization gates, return fragment responses with `blade.View(...).WithFragment(...)`, and verify rendered views without rerendering using `bladetest.Recorder` and `bladetest.Assert`.

```go
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/bladetest"
	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

type cookbookUser struct {
	ID int
}

func (u cookbookUser) AuthIdentifier() string    { return strconv.Itoa(u.ID) }
func (u cookbookUser) AuthPassword() string      { return "" }
func (u cookbookUser) AuthRememberToken() string { return "" }

func configureBladeApp(recorder *bladetest.Recorder, onResponse func(*web.Response)) laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			blade.Package(
				blade.WithConfig("app.name", "Town Hall"),
				blade.WithGate(func(ctx context.Context, ability string, _ ...any) (bool, error) {
					return auth.ID(ctx) != "" && ability == "edit-account", nil
				}),
				blade.WithExtensions(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
					"account": strings.Join([]string{
						`<header>{{ config('app.name') }}</header>`,
						`@fragment('form')`,
						`<form method="post" action="{{ route('account.update') }}">`,
						`@method('PATCH')`,
						`<h1>{{ title }}</h1>`,
						`@can('edit-account')<button>Save</button>@endcan`,
						`</form>`,
						`@endfragment`,
					}, "\n"),
				}))),
			),
		},
		Routes: laravel.Routes{
			Web: func(rt *routing.Router, _ *config.Config) {
				rt.Patch("/account", func(*web.Request) *web.Response {
					return web.NoContent()
				}).Name("account.update")
				rt.Get("/account", func(r *web.Request) *web.Response {
					user := cookbookUser{ID: 7}
					ctx := auth.WithUser(recorder.Context(r.Context()), &user)
					res := blade.View(ctx, "account", map[string]any{"title": "Account"}).
						WithFragment("form").
						ToResponse()
					onResponse(res)
					return res
				})
			},
		},
	}
}

func main() {
	fmt.Println("See laravel/cookbook_test.go for the runnable test.")
}
```

## Next steps

- [Getting started](getting-started.md) — loaders, render entry points, and typed errors.
- [Ahead-of-time view generation](codegen.md) — compile views into Go with `goblade build`.
- [Laravel for Go](laravel.md) — `blade.Package(...)`, fragments, and `bladetest` assertions.
- [Migration CLI](migration.md) — convert PHP Blade views and language files.
- [Troubleshooting](troubleshooting.md) — `goblade.Err*` reference table and common fixes.
