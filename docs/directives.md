# Directives

Use Blade directives to control evaluation, compose views, and capture named parts.

| Task | Directives and example |
| --- | --- |
| Branch | `@if(ok)…@elseif(other)…@else…@endif`, `@unless`, `@isset`, `@empty`, `@switch` |
| Loop | `@foreach(item in items)…@endforeach`, `@forelse…@empty…@endforelse`, `@for(i := 0; i < 10; i++)`, `@while`, `@break`, `@continue` |
| Set a local | `@let(title := 'Account')`, `@code … @endcode`, `@unset(title)` |
| Include | `@include('partials.row', {item: row})`, `@includeIf`, `@includeFirst`, `@includeWhen`, `@includeUnless`, `@includeIsolated`, `@each` |
| Inherit a layout | `@extends('layout')` or `@extendsFirst`, with `@section`, `@yield`, and `@parent` |
| Collect markup | `@push('assets')…@endpush`, `@prepend`, `@pushIf`, `@pushOnce`, `@prependOnce`, `@stack`, `@once` |
| Emit attributes | `@class({'active': current})`, `@style`, `@checked(ok)`, `@selected`, `@disabled`, `@readonly`, `@required` |
| Encode data | `@json(value)` for JSON and `@js(value)` for a JavaScript expression. Keep default encoding flags in script elements. |

A layout contains `@yield('body')` and can emit a stack via
`@stack('assets')`. A child uses `@extends('layout')` and fills the
matching section with `@section('body')…@endsection`. A two-argument
`@push('assets', value)` escapes `value` as an ordinary echo does, as
do two-argument `@prepend` and stack fallbacks.

A fragment such as `@fragment('results')…@endfragment` is captured while
the entire view runs. Request it with `RenderFragment` or `WithFragment`.
If the capture is missing, the result is the full view. Use `RenderFragments`
for ordered selections, or `RenderSectionList` for ordered sections.

Regions are a separate core extension point. Register the block with
`WithRegion` or `WithRegionHandler` and allow independent entry with
`WithRegionView`. Obtain a capability from `Engine.TrustedView`. Use
`SelectRegion` to pin the current revision and `RenderSelectedRegion`
to enter without executing the rest of the page. A callback can call
`CompleteRegion` only from direct output in an opted-in region. It cannot
complete an enclosing region from a fragment, slot or stack capture.

Register inline, eager block, lazy block, and conditional extensions with
`WithDirectiveFunc`, `WithBlockDirective`, `WithLazyBlockDirective`, and
`WithCondition`. A lazy body can run zero or more times within the same
budget. Do not retain a body callback after the directive returns.
`WithCreator` and `WithComposer` register patterns for view hooks.
See [Laravel for Go](laravel.md) for request-bound directives.
