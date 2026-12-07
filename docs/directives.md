# Directives

Use Blade directives to control evaluation, compose layouts and partials, capture fragments or regions, and extend the template grammar.

## Built-in directives

| Category | Directives and example |
| --- | --- |
| Branching | `@if(ok)…@elseif(other)…@else…@endif`, `@unless(ok)…@endunless`, `@isset(v)…@endisset`, `@empty(v)…@endempty`, `@switch(x) @case(1)…@break @default…@endswitch` |
| Loops | `@foreach(item in items)…@endforeach`, `@foreach(k, v in items)…@endforeach`, `@forelse(item in items)…@empty…@endforelse`, `@for(i := 0; i < 10; i++)…@endfor`, `@while(cond)…@endwhile`, `@break(cond?)`, `@continue(cond?)` |
| Local state | `@let(title := 'Account')`, `@code … @endcode`, `@unset(title)`, `@use('str', 'text')` |
| Includes | `@include('partials.row', {item: row})`, `@includeIf`, `@includeFirst(['a', 'b'])`, `@includeWhen(ok, 'p')`, `@includeUnless(ok, 'p')`, `@includeIsolated('p', {item: row})`, `@each('row', items, 'item', 'empty')` |
| Layouts & sections | `@extends('layout')`, `@extendsFirst(['custom', 'layout'])`, `@section('body')…@endsection`, `@section('title', 'Home')`, `@yield('body', 'default')`, `@parent`, `@hasSection('nav')…@endif`, `@sectionMissing('nav')…@endif` |
| Stacks & once | `@push('assets')…@endpush`, `@prepend('assets')…@endprepend`, `@pushIf(ok, 'assets')…@endpushIf`, `@pushOnce('assets')…@endPushOnce`, `@prependOnce('assets')…@endPrependOnce`, `@stack('assets')`, `@hasStack('assets')…@endif`, `@once…@endonce` |
| HTML attributes | `@class(['card', {'active': current}])`, `@style({'color: red': urgent})`, `@checked(ok)`, `@selected(ok)`, `@disabled(ok)`, `@readonly(ok)`, `@required(ok)`, `@bool(flag)` |
| Data encoding | `@json(value)` for JSON and `@js(value)` for a JavaScript expression. Keep default encoding flags in `<script>` elements. |
| Translations | `@lang('messages.greeting', {name: name})`, `@lang({name: name})…@endlang`, `@choice('messages.items', count)` (note: raw output; prefer `{{ __('...') }}` for untrusted data) |
| Escaping & raw | `@verbatim … @endverbatim`, `@@directive`, `@{{ literal }}`, `{{-- Blade comment --}}` |
| Captures | `@fragment('results')…@endfragment`, `@region('panel')…@endregion` |

Closed Blade comments (`{{-- ... --}}`) outside `@verbatim`, `@php`, and `@code` are stripped before component tags, directives, and echoes are scanned, matching Laravel's compiler phase order.

## Loop metadata (`loop`)

Inside `@foreach` and `@forelse`, `loop` exposes `Index` (0-based), `Iteration` (1-based), `Remaining`, `Count`, `First`, `Last`, `Even`, `Odd`, `Depth`, and `Parent`:

```blade
@foreach(item in collect(tags).unique().values())
    {{ loop.Iteration }}.{{ item }}@if(!loop.Last), @endif()
@endforeach
```

## Layouts, stacks, and shared sections

A layout emits placeholders with `@yield('content')` and `@stack('scripts')`. A child template declares `@extends('layout')`, defines sections with `@section` / `@endsection`, and appends to stacks with `@push` / `@endpush`:

```blade
{{-- layout.blade.html --}}
<main>@yield('content')</main>@stack('scripts')

{{-- home.blade.html --}}
@extends('layout')
@section('content')<h1>{{ title }}</h1>@endsection
@push('scripts')<script src="/app.js"></script>@endpush
```

Two-argument `@push('assets', value)`, `@prepend('assets', value)`, and `@section('title', value)` escape `value` like an ordinary `{{ ... }}` echo unless `value` is `goblade.TrustedHTML`.

To share `@section` definitions across sequential renders in one request, pass `NewRenderState(WithSharedSections())` via `WithRenderState`:

```go
state := goblade.NewRenderState(goblade.WithSharedSections())
_, _ = engine.Render("define", nil, goblade.WithRenderState(state))
out, err := engine.Render("page", nil, goblade.WithRenderState(state))
```

## Fragments and regions

`@fragment('results')…@endfragment` captures markup while the whole view executes. Request one capture with `RenderFragment` or `WithFragment` (falling back to the full view if the named fragment never ran). Use `RenderFragments` for ordered fragments or `RenderSectionList` for ordered sections.

Regions allow direct partial entry without running the surrounding page. Register the block with `WithRegion` or `WithRegionHandler`, opt views in with `WithRegionView`, pin a revision via `Engine.TrustedView` and `SelectRegion`, and execute it with `RenderSelectedRegion`. A handler may call `CompleteRegion` only from direct output inside an opted-in region, never from a fragment, slot, or stack capture.

## Custom directives, conditions, hooks, and source transforms

- **Directives and conditions:** Register extensions with `WithDirective`, `WithDirectiveFunc`, `WithBlockDirective`, `WithLazyBlockDirective`, and `WithCondition`. A lazy block callback runs within the active render budget and must not be retained after the directive returns.
- **View hooks:** Register `WithCreator(pattern, hook)` and `WithComposer(pattern, hook)` to inject shared data when matching views render.
- **Prepended loaders:** Use `WithPrependedLoader(override)` (or `laravel.WithPrependedDir`/`FS`/`Loader`) to layer override views ahead of base loaders without mutating them.
- **Echo source transforms:** Use `WithEchoSourceTransform(fn)` to rewrite escaped `{{ ... }}` expression sources before parsing, bounded by `MaxSourceBytes` and `MaxWork`.

```go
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
```

See [Laravel for Go](laravel.md) for request-scoped directives (`@csrf`, `@method`, `@error`, `@session`, `@auth`, `@guest`, `@can`, `@vite`, `@env`, `@production`).
