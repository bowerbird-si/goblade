package goblade

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bowerbird-si/goblade/internal/eval"
)

func TestEngineControlFlow(t *testing.T) {
	e := New(WithStrictMissingKeys(true))
	for _, tc := range []struct{ name, src, want string }{
		{"empty", " \t\x00\v\r\n", ""},
		{"echo", " \n{{ '<' }} {{{ '&' }}} {!! '<b>' !!} @{{ x }} @@if @verbatim{{ y }}@endverbatim", "&lt; &amp; <b> {{ x }} @if {{ y }}"},
		{"conditions", "@if(false)A @elseif(true)B @else C @endif()@unless(false)U @endunless()@isset(absent)X @else M @endisset()@empty(absent)E @endempty", "B U  M E "},
		{"switch", "@switch(2)discard @case(1)NO @case(2)A @case(3)B @break @default NO @endswitch", "A B "},
		{"code", "@code(n := 0)@while(n < 3)@let(n++) {{ n }}@endwhile @for(i := 0; i < 5; i++)@continue(i == 1)@break(i == 3){{ i }}@endfor", "1 2 3 02"},
		{"go-range", "@for(k, x := range ['a','b']){{ k }}{{ x }}@endfor", "0a1b"},
		{"forelse", "@forelse(x in []){{ x }}@empty empty @endforelse", "empty "},
		{"metadata", "@foreach(k,x in {z:1,a:2}){{ k }}={{ x }}:{{ loop.Index }}:{{ loop.Iteration }}:{{ loop.Remaining }}:{{ loop.Count }}:{{ loop.First }}:{{ loop.Last }}:{{ loop.Odd }}:{{ loop.Even }}:@foreach(y in [1]){{ loop.Depth }}.{{ loop.Parent.Index }} @endforeach()@endforeach",
			"z=1:0:1:1:2:true:false:true:false:2.0 a=2:1:2:0:2:false:true:false:true:2.1 "},
		{"html", "X @class(['base', {active:true}['active'] ? 'on' : 'off']) @style({ 'color: red':true }) @checked(true) @selected(false) @readonly(true) @required(true) @disabled(false) @bool(false) @json('<') @js('<')", `X class="base on" style="color: red;" checked  readonly required  false "\u003C" '\u003C'`},
		{"use", "@use('str','text'){{ text.lower('OK') }}", "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "use" && len(eval.DefaultNamespaces()) == 0 {
				t.Skip("requires default formatting namespaces (built with goblade_no_format)")
			}
			got, err := e.RenderString(tc.src, nil)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestEngineNamedViews(t *testing.T) {
	e := New(WithLoader(MemoryLoader(map[string]string{
		"page":      `@extends('layout')@section('body')A @parent C @endsection @push('scripts')one @endpush @include('partial',{x:2})`,
		"layout":    `@section('body')B @show|@stack('scripts')`,
		"partial":   `  {{ x }}:`,
		"includes":  `@includeIf('absent')@includeWhen(true,'partial',{x:1})@includeUnless(true,'absent')@includeFirst(['absent','partial'],{x:2})@includeIsolated('partial',{x:3})@each('row',['A','B'],'item')@each('row',[],'item','empty')`,
		"row":       `{{ key }}{{ item }}`,
		"empty":     ` EMPTY`,
		"fragments": `before @fragment('first') A @endfragment between @fragment('second'){{ v }}@endfragment after`,
		"stacks":    `@push('s','p')@prepend('s','a')@prepend('s','b')@pushIf(false,'s')no @elsepush fallback @endpushif @pushOnce('s','same')O @endpushonce @prependOnce('s','same')NO @endprependonce @once('same')NO @endonce @stack('s')`,
	})))
	for _, tc := range []struct{ key, want string }{{"page", "2:A B  C |one "}, {"includes", "1:2:3:0A1BEMPTY"}, {"stacks", "bap fallback O "}} {
		t.Run(tc.key, func(t *testing.T) {
			got, err := e.Render(tc.key, nil)
			if err != nil || got != tc.want {
				t.Fatalf("%q, %v; want %q", got, err, tc.want)
			}
		})
	}
	s, err := e.RenderSections("page", nil)
	if err != nil || s["body"] != "A B  C " {
		t.Fatalf("sections: %v, %v", s, err)
	}
	var buf bytes.Buffer
	err = e.RenderTo(&buf, "fragments", map[string]any{"v": "<"}, WithFragment("second"))
	if err != nil || buf.String() != "&lt;" {
		t.Fatalf("writer: %q, %v", buf.String(), err)
	}
	got, err := e.RenderFragment("fragments", "first", nil)
	if err != nil || got != " A " {
		t.Fatalf("fragment: %q, %v", got, err)
	}
	full, err := e.Render("fragments", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err = e.RenderFragment("fragments", "missing", nil)
	if err != nil || got != full {
		t.Fatalf("missing fragment: %q, %v; want %q", got, err, full)
	}
	buf.Reset()
	err = e.RenderTo(&buf, "fragments", nil, WithFragment("missing"))
	if err != nil || buf.String() != full {
		t.Fatalf("missing fragment writer: %q, %v; want %q", buf.String(), err, full)
	}
}

func TestEngineLimitsAndPanicBoundary(t *testing.T) {
	data := map[string]any{"boom": func() string { panic("must not expose this") }}
	for _, tc := range []struct {
		name, src string
		opt       Option
	}{
		{"include-depth", `@include('page')`, MaxDepth(3)},
		{"component-depth", `<x-self/>`, MaxDepth(5)},
		{"expansion", `@include('page')`, MaxExpansion(4)},
		{"component-expansion", `<x-self/>`, MaxExpansion(4)},
		{"output", `123456789`, MaxOutputBytes(8)},
		{"work", `@while(true) @endwhile`, MaxWork(40)},
		{"iterations", `@while(true)@endwhile`, MaxIterations(3)},
		{"iteration-snapshot", `@foreach(i in rows){{ i }}@endforeach`, MaxIterations(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := New(tc.opt, WithLoader(MemoryLoader(map[string]string{"page": tc.src, "components.self": tc.src})))
			_, err := e.Render("page", map[string]any{"rows": []int{1, 2}})
			var x *Error
			if !errors.Is(err, ErrLimit) || !errors.As(err, &x) {
				t.Fatalf("got %v", err)
			}
			if tc.name == "include-depth" && len(x.Stack) != 2 {
				t.Fatalf("call stack: %#v", x)
			}
		})
	}
	e := New(WithLoader(MemoryLoader(map[string]string{"panic": "head {{ boom() }}", "view": "text"})))
	panics := []func() error{
		func() error { _, err := e.Render("panic", data); return err },
		func() error { _, err := e.RenderString("{{ boom() }}", data); return err },
		func() error { _, err := e.RenderSections("panic", data); return err },
		func() error { _, err := e.RenderFragment("panic", "a", data); return err },
		func() error { return e.RenderTo(panicWriter{}, "view", nil) },
		func() error {
			_, err := New(WithDirectiveFunc("panic", func(*DirectiveContext) (HTML, error) { panic(3) })).RenderString("@panic", nil)
			return err
		},
	}
	for i, fn := range panics {
		err := fn()
		var x *Error
		if !errors.Is(err, ErrRender) || !errors.As(err, &x) || strings.Contains(err.Error(), "must not expose") {
			t.Fatalf("panic %d: %v", i, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := e.Render("view", nil, WithContext(ctx))
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err = New().RenderString("@continue", nil); !errors.Is(err, ErrSyntax) {
		t.Fatal(err)
	}
}

type panicWriter struct{}

func (panicWriter) Write([]byte) (int, error) { panic("must not expose this") }

type mutableLoader struct{ text atomic.Pointer[string] }

func (l *mutableLoader) Load(key string) (Source, error) {
	return Source{Name: key, Revision: "fixed", Text: *l.text.Load()}, nil
}
func (l *mutableLoader) Exists(string) bool { return true }

func TestEngineConcurrentStateAndRevision(t *testing.T) {
	key := NewStateKey[int]()
	l := &mutableLoader{}
	template := `@bump @include('child') @bump`
	l.text.Store(&template)
	e := New(WithLoader(ChainLoader([]Loader{MemoryLoader(map[string]string{"child": `@bump`}), l}, nil)), WithCache(1),
		WithDirectiveFunc("bump", func(ctx *DirectiveContext) (HTML, error) {
			prev, _ := StateGet(ctx.State, key)
			StateSet(ctx.State, key, prev+1)
			return TrustedHTML(fmt.Sprint(prev + 1)), nil
		}))
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			got, err := e.Render("page", nil)
			if err != nil || got != "1 2 3" {
				t.Errorf("concurrent render: %q, %v", got, err)
			}
		})
	}
	wg.Wait()
	changed := `changed @bump`
	l.text.Store(&changed)
	if out, err := e.Render("page", nil); err != nil || out != "changed 1" {
		t.Fatalf("revision: %q, %v", out, err)
	}
}

func TestLayoutFooterWhitespace(t *testing.T) {
	e := New(WithLoader(MemoryLoader(map[string]string{"layout": "L"})))
	for _, tc := range []struct{ source, expected string }{
		{`@extends('layout')X`, "X\nL"},
		{`X @extends('layout')`, "X \nL"},
		{"X @extends('layout')\n", "X \n\nL"},
		{`X @extends('layout')@section('s')S @endsection`, "X L"},
		{"X @extends('layout')@section('s')S @endsection\n", "X \nL"},
		{`X @extends('layout'){{ 'Y' }}`, "X YL"},
		{"X @extends('layout'){{ 'Y' }}\n", "X Y\n\nL"},
		{`X @if(false) @extends('layout') @endif`, "X L"},
		{`@extends('layout')@extends('layout')`, "LL"},
	} {
		out, err := e.RenderString(tc.source, nil)
		if err != nil || out != tc.expected {
			t.Errorf("%q: got %q, %v; want %q", tc.source, out, err, tc.expected)
		}
	}
}

func TestMultiLevelTransfers(t *testing.T) {
	for _, tc := range []struct{ keyword, want string }{
		{"break", "0 tail"}, {"continue", "012 tail"},
	} {
		src := `@for(i := 0; i < 3; i++)@for(j := 0; j < 2; j++){{ i }}@` + tc.keyword + `(2)@endfor()
@endfor tail`
		out, err := New().RenderString(src, nil)
		if err != nil || out != tc.want {
			t.Fatalf("%q, %v; want %q", out, err, tc.want)
		}
	}
	_, err := New().RenderString(`@while(true)@break(2)@endwhile`, nil)
	if !errors.Is(err, ErrSyntax) {
		t.Fatal(err)
	}
}

func TestInvalidCompiledStructureIsNotExecuted(t *testing.T) {
	calls := 0
	e := New(WithDirectiveFunc("hit", func(*DirectiveContext) (HTML, error) { calls++; return HTML{}, nil }))
	for _, source := range []string{
		`@hit()@if(true)`,
		`@hit()@continue`,
		`@hit()@pushIf(false,'s')@elsePushIf(true)NO @endPushIf`,
		`@hit()@region('a')@endregion()@region('a')@endregion`,
	} {
		_, err := e.RenderString(source, nil)
		if !errors.Is(err, ErrSyntax) || calls != 0 {
			t.Errorf("%q: callbacks=%d, err=%v", source, calls, err)
		}
	}
}
