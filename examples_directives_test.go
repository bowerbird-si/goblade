package goblade_test

import (
	"errors"
	"fmt"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/translate"
)

func ExampleEngine_RenderString_branching() {
	const source = `@if(level == 2){{ 'high' }}@elseif(level == 1){{ 'medium' }}@else {{ 'low' }}@endif|` +
		`@unless(active){{ 'inactive' }}@else {{ 'active' }}@endunless|` +
		`@isset(label){{ label }}@else {{ 'unlabeled' }}@endisset|` +
		`@empty(items){{ 'empty' }}@else {{ 'stocked' }}@endempty|` +
		`@switch(level)@case(1){{ 'silver' }}@break @case(2){{ 'gold' }}@break @default {{ 'bronze' }}@endswitch`
	engine := goblade.New()
	for _, data := range []map[string]any{
		{"level": 1, "active": true, "label": "Tools", "items": []int{1}},
		{"level": 0, "active": false, "items": []int{}},
	} {
		out, err := engine.RenderString(source, data)
		if err != nil {
			panic(err)
		}
		fmt.Println(out)
	}
	// Output:
	// medium| active|Tools| stocked|silver
	// low|inactive| unlabeled|empty| bronze
}

func ExampleEngine_RenderString_loops() {
	const source = `@foreach(item in items){{ loop.Iteration }}={{ item }};@endforeach|` +
		`@foreach(index, item in items){{ index }}:{{ item }};@endforeach|` +
		`@forelse(item in emptyList){{ item }}@empty {{ 'no items' }}@endforelse|` +
		`@for(i := 0; i < 6; i++)@continue(i == 1)@break(i == 4){{ i }}@endfor|` +
		`@let(n := 0)@while(n < 3)@let(n++){{ n }}@endwhile`
	out, err := goblade.New().RenderString(source, map[string]any{
		"items":     []string{"Pen", "Paper"},
		"emptyList": []string{},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: 1=Pen;2=Paper;|0:Pen;1:Paper;| no items|023|123
}

func ExampleEngine_RenderString_localState() {
	const source = `@let(total := 2)@code total += 3 @endcode{{ total }}|` +
		`@unset(total){{ total ?? 'unset' }}|@use(arr, lists){{ lists.join(['pen', 'paper'], ', ') }}`
	out, err := goblade.New().RenderString(source, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: 5|unset|pen, paper
}

func ExampleEngine_RenderString_includes() {
	views := goblade.MemoryLoader(map[string]string{
		"label": `[{{ title ?? 'isolated' }}:{{ item }}]`,
		"row":   `<li>{{ item }}</li>`,
	})
	engine := goblade.New(goblade.WithLoader(views))
	const source = `@include('label', {item: 'include'})@includeIf('missing')` +
		`@includeIf('label', {item: 'if'})@includeFirst(['missing', 'label'], {item: 'first'})` +
		`@includeWhen(true, 'label', {item: 'when'})@includeUnless(false, 'label', {item: 'unless'})` +
		`@includeIsolated('label', {item: 'isolated'})@each('row', items, 'item', 'raw|No items')`
	out, err := engine.RenderString(source, map[string]any{"title": "Shared", "items": []string{"Pen", "Paper"}})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: [Shared:include][Shared:if][Shared:first][Shared:when][Shared:unless][isolated:isolated]<li>Pen</li><li>Paper</li>
}

func ExampleEngine_Render_sections() {
	views := goblade.MemoryLoader(map[string]string{
		"base": `@section('body'){{ 'Base' }}@show|@yield('extra')|@yield('replace')|@yield('note')|` +
			`@hasSection('body'){{ 'present' }}@elseif(false){{ 'other' }}@else {{ 'missing' }}@endif|` +
			`@sectionMissing('sidebar'){{ 'missing' }}@elseif(false){{ 'other' }}@else {{ 'present' }}@endif`,
		"page": `@extendsFirst(['custom', 'middle'])` +
			`@section('body')@parent() + {{ 'Child' }}@endsection()` +
			`@section('extra'){{ 'A' }}@stop()@section('extra'){{ 'B' }}@append()` +
			`@section('replace', 'old')@section('replace'){{ 'new' }}@overwrite()` +
			`@section('note', 'Note')`,
		"middle": `@extends('base')`,
	})
	engine := goblade.New(goblade.WithLoader(views))
	out, err := engine.Render("page", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Base + Child|AB|new|Note|present|missing
}

func ExampleEngine_RenderString_stacks() {
	const source = `@push('assets')main;@endpush()@prepend('assets')first;@endprepend()` +
		`@pushIf(false, 'assets')unused;@elsepushIf(true, 'assets')alternate;@elsepush unused;@endpushIf()` +
		`@pushIf(false, 'assets')unused;@elsepush fallback;@endpushIf()` +
		`@pushOnce('assets', 'main')once;@endPushOnce()@pushOnce('assets', 'main')duplicate;@endPushOnce()` +
		`@prependOnce('assets', 'head')head;@endPrependOnce()` +
		`@hasStack('assets')assets=@elseif(false)other=@else missing=@endif()@stack('assets')|` +
		`@once('notice'){{ 'notice' }}@endonce()@once('notice'){{ 'duplicate' }}@endonce`
	out, err := goblade.New().RenderString(source, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: assets=head;first;main;alternate; fallback;once;|notice
}

func ExampleEngine_RenderString_classicComponents() {
	engine := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"panel": `<section><h2>{{ heading }}</h2>{{ slot }}</section>`,
	})))
	const source = `@component('panel')@slot('heading'){{ 'Stock' }}@endslot<p>Ready</p>@endcomponent|` +
		`@componentFirst(['missing', 'panel'])@slot('heading', 'Orders')<p>Sent</p>@endcomponentFirst|` +
		`@componentFirst(['panel'])@slot('heading', 'Returns')<p>Open</p>@endcomponent`
	out, err := engine.RenderString(source, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <section><h2>Stock</h2><p>Ready</p></section>|<section><h2>Orders</h2><p>Sent</p></section>|<section><h2>Returns</h2><p>Open</p></section>
}

func ExampleEngine_RenderString_aware() {
	views := goblade.MemoryLoader(map[string]string{
		"components.menu": `@props({tone: 'neutral'})<nav>{{ slot }}</nav>`,
		"components.item": `@aware({tone: 'neutral'})<span class="{{ tone }}">{{ slot }}</span>`,
	})
	engine := goblade.New(goblade.WithLoader(views))
	out, err := engine.RenderString(`<x-menu tone="quiet"><x-item>Home</x-item></x-menu>`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <nav><span class="quiet">Home</span></nav>
}

func ExampleEngine_RenderString_attributes() {
	const source = `<input @class({'field': true, 'active': ready}) @style({'color: red': ready}) @checked(ready) @disabled(false)@readonly(ready) @required(ready)>` +
		`<option @selected(ready)>Ready</option><span data-ready="@bool(ready)"></span>`
	out, err := goblade.New().RenderString(source, map[string]any{"ready": true})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <input class="field active" style="color: red;" checked readonly required><option selected>Ready</option><span data-ready="true"></span>
}

func ExampleEngine_RenderString_encoding() {
	const source = `<script type="application/json">@json(label)</script>` +
		`<script>const label = @js(label);</script>`
	out, err := goblade.New().RenderString(source, map[string]any{"label": "<tag>"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <script type="application/json">"\u003Ctag\u003E"</script><script>const label = '\u003Ctag\u003E';</script>
}

func ExampleEngine_RenderString_translations() {
	dict, err := translate.New("en", "en", translate.MemoryLoader{
		"en.json": map[string]any{
			"Ready":       "Ready to ship",
			"Hello :name": "Welcome, :name",
			"Items":       "{1} One item|[2,*] :count items",
		},
	})
	if err != nil {
		panic(err)
	}
	engine := goblade.New(goblade.WithTranslator(dict))
	const source = `@lang('Ready')|@lang({name: 'reader'})Hello :name @endlang|` +
		`@lang {{ 'Ready ' }}@endlang|@choice('Items', 3)`
	out, err := engine.RenderString(source, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Ready to ship|Welcome, reader|Ready to ship|3 items
}

func ExampleEngine_RenderString_escaping() {
	const source = `@verbatim {{ copy }} @endverbatim|@@if|@{{ title }}|{{-- hidden --}}{{ title }}`
	out, err := goblade.New().RenderString(source, map[string]any{"title": "Tea & biscuits"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: {{ copy }} |@if|{{ title }}|Tea &amp; biscuits
}

func ExampleEngine_RenderString_reservedDirectives() {
	engine := goblade.New()
	for _, src := range []string{`@dump('label')`, `@dd('label')`, `@fonts('heading')`} {
		_, err := engine.RenderString(src, nil)
		fmt.Println(errors.Is(err, goblade.ErrRender), errors.Is(err, goblade.ErrDebugAbort))
	}
	_, err := engine.RenderString(`@php echo 'label'; @endphp`, nil)
	fmt.Println(errors.Is(err, goblade.ErrSyntax))
	// Output:
	// true false
	// true false
	// true false
	// true
}
