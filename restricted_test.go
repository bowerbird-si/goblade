package goblade

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
)

func assertRestrictedErr(t *testing.T, err error, wantKind error, wantCode string, wantLine, wantCol int) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error (%v / %q), got nil", wantKind, wantCode)
	}
	if wantKind != nil && !errors.Is(err, wantKind) {
		t.Fatalf("errors.Is(%v, %v) = false", err, wantKind)
	}
	var be *Error
	if !errors.As(err, &be) {
		t.Fatalf("expected *goblade.Error, got %T: %v", err, err)
	}
	if be.File != "<inline>" {
		t.Fatalf("File = %q, want <inline>", be.File)
	}
	if be.Snippet != "" || be.Help != "" || len(be.Stack) != 0 {
		t.Fatalf("diagnostic leaked snippet/help/stack: %+v", be)
	}
	if wantCode != "" && be.Message != wantCode {
		t.Fatalf("Message = %q, want %q (full: %v)", be.Message, wantCode, err)
	}
	if wantLine > 0 && be.Line != wantLine {
		t.Fatalf("Line = %d, want %d (full: %v)", be.Line, wantLine, err)
	}
	if wantCol > 0 && be.Col != wantCol {
		t.Fatalf("Col = %d, want %d (full: %v)", be.Col, wantCol, err)
	}
	if len(err.Error()) > 256 {
		t.Fatalf("diagnostic exceeds 256 bytes: %d (%q)", len(err.Error()), err.Error())
	}
}

func TestRestrictedFailClosedPolicy(t *testing.T) {
	var zeroPolicy RestrictedPolicy
	eng := NewRestricted(zeroPolicy)
	assertRestrictedErr(t, eng.CheckString("ok"), ErrPolicy, "restricted.invalid-policy", 1, 1)
	if out, err := eng.RenderString("ok", nil); out != "" {
		t.Fatalf("expected empty output, got %q", out)
	} else {
		assertRestrictedErr(t, err, ErrPolicy, "restricted.invalid-policy", 1, 1)
	}
	if out, err := eng.RenderJSON("ok", []byte(`{}`)); out != "" {
		t.Fatalf("expected empty output, got %q", out)
	} else {
		assertRestrictedErr(t, err, ErrPolicy, "restricted.invalid-policy", 1, 1)
	}

	var nilEng *RestrictedEngine
	assertRestrictedErr(t, nilEng.CheckString("ok"), ErrPolicy, "restricted.invalid-policy", 1, 1)
	if out, err := nilEng.RenderString("ok", nil); out != "" {
		t.Fatalf("expected empty output, got %q", out)
	} else {
		assertRestrictedErr(t, err, ErrPolicy, "restricted.invalid-policy", 1, 1)
	}
}

func TestRestrictedAcceptanceTable(t *testing.T) {
	eng := NewRestricted(RestrictedPolicyV1())

	cases := []struct {
		name string
		src  string
		data map[string]any
		want string
	}{
		{
			name: "double encode escaped and triple",
			src:  `Hello {{ name }} / {{{ name }}}`,
			data: map[string]any{"name": `<&amp;>"'`},
			want: `Hello &lt;&amp;amp;&gt;&quot;&#039; / &lt;&amp;amp;&gt;&quot;&#039;`,
		},
		{
			name: "attribute and body escaping",
			src:  `<p title="{{ name }}">{{ name }}</p>`,
			data: map[string]any{"name": `<&amp;>"'`},
			want: `<p title="&lt;&amp;amp;&gt;&quot;&#039;">&lt;&amp;amp;&gt;&quot;&#039;</p>`,
		},
		{
			name: "comment verbatim and literal echo data",
			src:  `A{{-- hidden --}}@verbatim{{ name }}@endverbatim/{{ name }}`,
			data: map[string]any{"name": `{{ name }}`},
			want: `A{{ name }}/{{ name }}`,
		},
		{
			name: "escaped directive spelling stays text",
			src:  `@@if(true)@@class('x')@{{ name }}`,
			data: map[string]any{"name": "A"},
			want: `@if(true)@class('x'){{ name }}`,
		},
		{
			name: "url amp escaped without scheme check",
			src:  `<a href="{{ url }}">link</a>`,
			data: map[string]any{"url": "/p?a=1&b=2"},
			want: `<a href="/p?a=1&amp;b=2">link</a>`,
		},
		{
			name: "if elseif else branch true",
			src:  `@if(false)[a]@elseif(!off && ready)[b]@else[c]@endif`,
			data: map[string]any{"off": false, "ready": true},
			want: `[b]`,
		},
		{
			name: "if elseif else fallback",
			src:  `@if(false)[a]@elseif(!off && ready)[b]@else[c]@endif`,
			data: map[string]any{"off": false, "ready": false},
			want: `[c]`,
		},
		{
			name: "unless",
			src:  `@unless(off)[a]@else[b]@endunless`,
			data: map[string]any{"off": false},
			want: `[a]`,
		},
		{
			name: "index optional select and optional index",
			src:  `{{ rows[0].name }} / {{ missing?.name ?? 'fallback' }} / {{ empty?.[0] ?? 'none' }}`,
			data: map[string]any{
				"rows":  []any{map[string]any{"name": "A"}},
				"empty": []any{},
			},
			want: `A / fallback / none`,
		},
		{
			name: "dynamic map index logic and nil",
			src:  `{{ fields[key] }} / {{ 1 != 2 }} / {{ false || true }} / {{ nil }}`,
			data: map[string]any{"fields": map[string]any{"a": "A"}, "key": "a"},
			want: `A / true / true / `,
		},
		{
			name: "foreach escaping",
			src:  `@foreach(x in rows)[{{ x }}]@endforeach`,
			data: map[string]any{"rows": []any{"A", "<B>"}},
			want: `[A][&lt;B&gt;]`,
		},
		{
			name: "forelse empty restores enclosing scope",
			src:  `@forelse(x in rows)[{{ x }}]@empty[{{ x }}]@endforelse[{{ x }}]`,
			data: map[string]any{"x": "outer", "rows": []any{}},
			want: `[outer][outer]`,
		},
		{
			name: "forelse nonempty restores enclosing scope",
			src:  `@forelse(x in rows)[{{ x }}]@empty[{{ x }}]@endforelse[{{ x }}]`,
			data: map[string]any{"x": "outer", "rows": []any{"inner"}},
			want: `[inner][outer]`,
		},
		{
			name: "six inline directives true and false",
			src:  `@checked(ok) @selected(ok) @disabled(ok) @readonly(ok) @required(ok) @bool(no)|@checked(no)@selected(no)@disabled(no)@readonly(no)@required(no)@bool(ok)`,
			data: map[string]any{"ok": true, "no": false},
			want: `checked selected disabled readonly required false|true`,
		},
		{
			name: "no ambient errors user or loop",
			src:  `{{ errors ?? 'absent' }}/{{ user ?? 'absent' }}@foreach(x in rows)/{{ loop ?? 'absent' }}@endforeach`,
			data: map[string]any{"rows": []any{1}},
			want: `absent/absent/absent`,
		},
		{
			name: "supplied keys named errors user loop work as ordinary data",
			src:  `{{ errors }}/{{ user }}@foreach(x in rows)/{{ loop }}@endforeach`,
			data: map[string]any{"rows": []any{1}, "errors": "<e>", "user": "u", "loop": "l"},
			want: `&lt;e&gt;/u/l`,
		},
		{
			name: "literal html class and style attributes stay text",
			src:  `<p class="x" style="display:none">ok</p>`,
			data: map[string]any{},
			want: `<p class="x" style="display:none">ok</p>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := eng.CheckString(tc.src); err != nil {
				t.Fatalf("CheckString failed: %v", err)
			}
			got, err := eng.RenderString(tc.src, tc.data)
			if err != nil {
				t.Fatalf("RenderString failed: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRestrictedDeniedConstructs(t *testing.T) {
	eng := NewRestricted(RestrictedPolicyV1())

	denied := []struct {
		name string
		src  string
		kind error
		code string
	}{
		{"raw echo", `{!! nil !!}`, ErrPolicy, "restricted.raw-echo"},
		{"let", `@let(x = 1)`, ErrPolicy, "restricted.code"},
		{"code block", `@code x := 1 @endcode`, ErrPolicy, "restricted.code"},
		{"php block", `@php echo 1; @endphp`, ErrSyntax, "restricted.php"},
		{"php tag", `<?php echo 1; ?>`, ErrSyntax, "restricted.php"},
		{"class literal", `@class('x')`, ErrPolicy, "restricted.css-directive"},
		{"style literal", `@style('display:none')`, ErrPolicy, "restricted.css-directive"},
		{"class data", `@class(classes)`, ErrPolicy, "restricted.css-directive"},
		{"style data", `@style(styles)`, ErrPolicy, "restricted.css-directive"},
		{"list literal", `{{ [a, a] }}`, ErrPolicy, "restricted.list-literal"},
		{"map literal", `{{ {a: 1} }}`, ErrPolicy, "restricted.map-literal"},
		{"range", `{{ 0..2 }}`, ErrPolicy, "restricted.binary-op"},
		{"keyed foreach", `@foreach(k, v in rows){{ v }}@endforeach`, ErrPolicy, "restricted.loop-pattern"},
		{"blank foreach", `@foreach(_ in rows)x@endforeach`, ErrPolicy, "restricted.loop-pattern"},
		{"bare call", `{{ e(name) }}`, ErrPolicy, "restricted.call"},
		{"json call", `{{ json(name) }}`, ErrPolicy, "restricted.call"},
		{"js call", `{{ js(name) }}`, ErrPolicy, "restricted.call"},
		{"method call", `{{ name.upper() }}`, ErrPolicy, "restricted.call"},
		{"ternary", `{{ ok ? 'a' : 'b' }}`, ErrPolicy, "restricted.ternary"},
		{"slice", `{{ rows[0:1] }}`, ErrPolicy, "restricted.slice"},
		{"closure", `{{ func(x) => x }}`, ErrPolicy, "restricted.closure"},
		{"unary minus", `{{ -n }}`, ErrPolicy, "restricted.unary-op"},
		{"unary plus", `{{ +n }}`, ErrPolicy, "restricted.unary-op"},
		{"addition", `{{ a + b }}`, ErrPolicy, "restricted.binary-op"},
		{"ordering", `{{ a < b }}`, ErrPolicy, "restricted.binary-op"},
		{"else args", `@if(true)[a]@else(true)[b]@endif`, ErrPolicy, "restricted.branch-args"},
		{"endif args", `@if(true)[a]@endif(1)`, ErrPolicy, "restricted.closer-args"},
		{"endunless args", `@unless(false)[a]@endunless(1)`, ErrPolicy, "restricted.closer-args"},
		{"endforeach args", `@foreach(x in rows)[a]@endforeach(1)`, ErrPolicy, "restricted.closer-args"},
		{"forelse empty args", `@forelse(x in rows)[a]@empty(true)[b]@endforelse`, ErrPolicy, "restricted.branch-args"},
		{"endforelse args", `@forelse(x in rows)[a]@empty[b]@endforelse(1)`, ErrPolicy, "restricted.closer-args"},
		{"forelse missing empty", `@forelse(x in rows)[a]@endforelse`, ErrSyntax, "restricted.missing-empty-branch"},
		{"branch after else", `@if(true)[a]@else[b]@elseif(false)[c]@endif`, ErrSyntax, "restricted.branch-after-else"},
		{"dead branch raw echo", `@if(false){!! name !!}@endif`, ErrPolicy, "restricted.raw-echo"},
		{"dead empty call", `@forelse(x in rows)[x]@empty{{ e(x) }}@endforelse`, ErrPolicy, "restricted.call"},
		{"short circuit or call", `{{ true || e(x) }}`, ErrPolicy, "restricted.call"},
		{"short circuit and call", `{{ false && e(x) }}`, ErrPolicy, "restricted.call"},
		{"short circuit coalesce call", `{{ 'ok' ?? e(x) }}`, ErrPolicy, "restricted.call"},
		{"flag call", `@checked(e(x))`, ErrPolicy, "restricted.call"},
		{"flag two args", `@checked(a, b)`, ErrPolicy, "restricted.directive-arity"},
		{"if two args", `@if(a, b)x@endif`, ErrPolicy, "restricted.directive-arity"},
		{"include", `@include('row')`, ErrPolicy, "restricted.directive"},
		{"includeFirst", `@includeFirst(['row'])`, ErrPolicy, "restricted.directive"},
		{"extends", `@extends('page')`, ErrPolicy, "restricted.directive"},
		{"each", `@each('row', rows, 'item', 'raw|empty')`, ErrPolicy, "restricted.directive"},
		{"component", `<x-card />`, ErrPolicy, "restricted.component"},
		{"inject", `@inject('s', 'Service')`, ErrPolicy, "restricted.directive"},
		{"auth", `@auth x @endauth`, ErrPolicy, "restricted.directive"},
		{"isset", `@isset(x) a @endisset`, ErrPolicy, "restricted.directive"},
		{"conditional empty", `@empty(x) a @endempty`, ErrPolicy, "restricted.directive"},
		{"for loop", `@for(i := 0; i < 3; i++) x @endfor`, ErrPolicy, "restricted.directive"},
		{"while loop", `@while(true) x @endwhile`, ErrPolicy, "restricted.directive"},
		{"switch", `@switch(x)@case(1)a@endswitch`, ErrPolicy, "restricted.directive"},
		{"section", `@section('a') x @endsection`, ErrPolicy, "restricted.directive"},
		{"csrf", `@csrf`, ErrPolicy, "restricted.directive"},
		{"json directive", `@json(x)`, ErrPolicy, "restricted.directive"},
		{"js directive", `@js(x)`, ErrPolicy, "restricted.directive"},
		{"dump", `@dump(x)`, ErrPolicy, "restricted.directive"},
		{"props", `@props(['x'])`, ErrPolicy, "restricted.directive"},
	}

	for _, tc := range denied {
		t.Run(tc.name, func(t *testing.T) {
			assertRestrictedErr(t, eng.CheckString(tc.src), tc.kind, tc.code, 0, 0)
			out, err := eng.RenderString(tc.src, map[string]any{"rows": []any{1}, "name": "s", "x": true})
			if out != "" {
				t.Fatalf("expected empty output on rejection, got %q", out)
			}
			assertRestrictedErr(t, err, tc.kind, tc.code, 0, 0)
		})
	}
}

func TestRestrictedContainerMatrix(t *testing.T) {
	eng := NewRestricted(RestrictedPolicyV1())
	containers := []struct {
		name   string
		wrap   func(body string) string
		prefix string
		data   map[string]any
	}{
		{"root", func(b string) string { return b }, "", map[string]any{}},
		{"if", func(b string) string { return "@if(on)" + b + "@endif" }, "", map[string]any{"on": true}},
		{"unless", func(b string) string { return "@unless(off)" + b + "@endunless" }, "", map[string]any{"off": false}},
		{"elseif", func(b string) string { return "@if(false)@elseif(on)" + b + "@endif" }, "", map[string]any{"on": true}},
		{"else", func(b string) string { return "@if(false)@else " + b + "@endif" }, " ", map[string]any{}},
		{"foreach", func(b string) string { return "@foreach(outer in items)" + b + "@endforeach" }, "", map[string]any{"items": []any{1}}},
		{"forelse_body", func(b string) string { return "@forelse(outer in items)" + b + "@empty\n@endforelse" }, "", map[string]any{"items": []any{1}}},
		{"forelse_empty", func(b string) string { return "@forelse(outer in items)@empty " + b + "@endforelse" }, " ", map[string]any{"items": []any{}}},
	}

	for _, c := range containers {
		t.Run(c.name+"/allowed_echo", func(t *testing.T) {
			src := c.wrap(`{{ '<' }}`)
			got, err := eng.RenderString(src, c.data)
			if err != nil {
				t.Fatalf("RenderString(%q) failed: %v", src, err)
			}
			if got != c.prefix+"&lt;" {
				t.Fatalf("got %q, want %q", got, c.prefix+"&lt;")
			}
		})
		for _, denied := range []struct {
			name string
			body string
			code string
		}{
			{"raw_echo", `{!! '<' !!}`, "restricted.raw-echo"},
			{"class_lit", `@class('x')`, "restricted.css-directive"},
			{"style_lit", `@style('color:red')`, "restricted.css-directive"},
			{"component", `<x-badge />`, "restricted.component"},
			{"call", `{{ e('x') }}`, "restricted.call"},
		} {
			t.Run(c.name+"/denied_"+denied.name, func(t *testing.T) {
				src := c.wrap(denied.body)
				assertRestrictedErr(t, eng.CheckString(src), ErrPolicy, denied.code, 0, 0)
			})
		}
	}
}

func TestRestrictedRuntimeTypeErrors(t *testing.T) {
	eng := NewRestricted(RestrictedPolicyV1())
	cases := []struct {
		name string
		src  string
		data map[string]any
		code string
	}{
		{"select on int", `{{ profile.name }}`, map[string]any{"profile": 0}, "restricted.select-receiver"},
		{"optional select on int", `{{ profile?.name ?? 'x' }}`, map[string]any{"profile": 0}, "restricted.select-receiver"},
		{"echo object", `{{ rows }}`, map[string]any{"rows": map[string]any{"a": 1}}, "restricted.echo-non-scalar"},
		{"echo array", `{{ rows }}`, map[string]any{"rows": []any{1}}, "restricted.echo-non-scalar"},
		{"foreach on object", `@foreach(x in rows)[x]@endforeach`, map[string]any{"rows": map[string]any{"a": 1}}, "restricted.loop-iterable"},
		{"if non-bool int", `@if(n)[ok]@endif`, map[string]any{"n": 1}, "restricted.expected-bool"},
		{"flag non-bool string", `@checked(s)`, map[string]any{"s": "yes"}, "restricted.expected-bool"},
		{"not non-bool", `{{ !nil }}`, map[string]any{}, "restricted.expected-bool"},
		{"compare int and string", `{{ 1 == '1' }}`, map[string]any{}, "restricted.compare-type"},
		{"compare nil and string", `{{ nil == '' }}`, map[string]any{}, "restricted.compare-type"},
		{"compare arrays", `{{ a == b }}`, map[string]any{"a": []any{1}, "b": []any{1}}, "restricted.compare-type"},
		{"negative array index", `{{ rows[idx] }}`, map[string]any{"rows": []any{"a"}, "idx": -1}, "restricted.index-key"},
		{"float array index", `{{ rows[0.0] }}`, map[string]any{"rows": []any{"a"}}, "restricted.index-key"},
		{"int object index", `{{ obj[0] }}`, map[string]any{"obj": map[string]any{"0": "a"}}, "restricted.index-key"},
		{"missing key nonoptional", `{{ missing }}`, map[string]any{}, "restricted.missing-key"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := eng.RenderString(tc.src, tc.data)
			if out != "" {
				t.Fatalf("expected empty output, got %q", out)
			}
			assertRestrictedErr(t, err, ErrRender, tc.code, 0, 0)
		})
	}
}

func TestRestrictedNumericAndJSONPreflight(t *testing.T) {
	eng := NewRestricted(RestrictedPolicyV1())

	t.Run("exact int64 vs float64 equality", func(t *testing.T) {
		got, err := eng.RenderJSON(
			`{{ n }} / {{ n == 1.0 }} / {{ 1.0 == n }} / {{ n != 1.0 }}`,
			[]byte(`{"n": 1}`),
		)
		if err != nil {
			t.Fatalf("RenderJSON failed: %v", err)
		}
		if got != `1 / true / true / false` {
			t.Fatalf("got %q", got)
		}

		got, err = eng.RenderJSON(
			`{{ big }} / {{ big == rounded }} / {{ max == two63 }} / {{ min }} / {{ min == neg63 }}`,
			[]byte(`{"big": 9007199254740993, "rounded": 9007199254740992.0, "max": 9223372036854775807, "two63": 9223372036854775808.0, "min": -9223372036854775808, "neg63": -9223372036854775808.0}`),
		)
		if err != nil {
			t.Fatalf("RenderJSON failed: %v", err)
		}
		if got != `9007199254740993 / false / false / -9223372036854775808 / true` {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("out of range numbers rejected cold and warm on empty template", func(t *testing.T) {
		// Prime cache slot with empty template.
		if got, err := eng.RenderString("", map[string]any{}); err != nil || got != "" {
			t.Fatalf("prime failed: %q, %v", got, err)
		}
		beforeEvals := eng.evalRuns.Load()

		badJSONs := []string{
			`{"n": 9223372036854775808}`,
			`{"n": -9223372036854775809}`,
			`{"n": 18446744073709551615}`,
			`{"n": 99999999999999999999999999}`,
			`{"n": 1e999}`,
		}
		for _, raw := range badJSONs {
			_, err := eng.RenderJSON("", []byte(raw))
			assertRestrictedErr(t, err, ErrRender, "restricted.number-out-of-range", 1, 1)
			// Also test cold on a fresh engine.
			coldEng := NewRestricted(RestrictedPolicyV1())
			_, err = coldEng.RenderJSON("", []byte(raw))
			assertRestrictedErr(t, err, ErrRender, "restricted.number-out-of-range", 1, 1)
			if coldEng.evalRuns.Load() != 0 {
				t.Fatalf("eval ran on failed preflight")
			}
		}

		// Also test json.Number and uint64 in RenderString.
		_, err := eng.RenderString("", map[string]any{"n": json.Number("9223372036854775808")})
		assertRestrictedErr(t, err, ErrRender, "restricted.number-out-of-range", 1, 1)
		_, err = eng.RenderString("", map[string]any{"n": uint64(math.MaxUint64)})
		assertRestrictedErr(t, err, ErrRender, "restricted.number-out-of-range", 1, 1)
		if eng.evalRuns.Load() != beforeEvals {
			t.Fatalf("eval ran despite failed preflight")
		}
	})

	t.Run("number byte length 128 accepted 129 rejected", func(t *testing.T) {
		num128 := "0." + strings.Repeat("1", 126) // 128 bytes
		num129 := "0." + strings.Repeat("1", 127) // 129 bytes
		if _, err := eng.RenderString("", map[string]any{"n": json.Number(num128)}); err != nil {
			t.Fatalf("128-byte json.Number rejected: %v", err)
		}
		_, err := eng.RenderString("", map[string]any{"n": json.Number(num129)})
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-number-bytes", 1, 1)

		if _, err := eng.RenderJSON("", []byte(`{"n":`+num128+`}`)); err != nil {
			t.Fatalf("128-byte raw JSON number rejected: %v", err)
		}
		_, err = eng.RenderJSON("", []byte(`{"n":`+num129+`}`))
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-number-bytes", 1, 1)

		_, err = eng.RenderString("", map[string]any{"n": json.Number("01")})
		assertRestrictedErr(t, err, ErrRender, "restricted.number-invalid", 1, 1)
	})

	t.Run("non-JSON Go types and cycles rejected", func(t *testing.T) {
		type customString string
		type customStruct struct{ Name string }
		cyclicMap := map[string]any{}
		cyclicMap["self"] = cyclicMap
		cyclicSlice := make([]any, 1)
		cyclicSlice[0] = cyclicSlice

		badValues := []struct {
			name string
			val  any
			code string
		}{
			{"TrustedHTML", TrustedHTML("<b>x</b>"), "restricted.data-type"},
			{"AttributeBag", AttributeBag{}, "restricted.data-type"},
			{"struct", customStruct{Name: "a"}, "restricted.data-type"},
			{"named string", customString("a"), "restricted.data-type"},
			{"typed slice", []string{"a"}, "restricted.data-type"},
			{"typed map", map[string]string{"a": "b"}, "restricted.data-type"},
			{"NaN", math.NaN(), "restricted.number-non-finite"},
			{"Inf", math.Inf(1), "restricted.number-non-finite"},
			{"cyclic map", cyclicMap, "restricted.data-cycle"},
			{"cyclic slice", cyclicSlice, "restricted.data-cycle"},
		}
		for _, tc := range badValues {
			t.Run(tc.name, func(t *testing.T) {
				_, err := eng.RenderString("ok", map[string]any{"v": tc.val})
				assertRestrictedErr(t, err, ErrRender, tc.code, 1, 1)
			})
		}
	})
}

func TestRestrictedCacheAndPermit(t *testing.T) {
	eng := NewRestricted(RestrictedPolicyV1())

	// Cold CheckString does not populate slot.
	if err := eng.CheckString(`{{ name }}`); err != nil {
		t.Fatalf("CheckString: %v", err)
	}
	if eng.compileRuns.Load() != 1 || eng.slot != nil {
		t.Fatalf("cold CheckString should compile once without populating slot: runs=%d slot=%v", eng.compileRuns.Load(), eng.slot != nil)
	}

	// Cold RenderString compiles and publishes.
	got, err := eng.RenderString(`{{ name }}`, map[string]any{"name": "<b>"})
	if err != nil || got != "&lt;b&gt;" {
		t.Fatalf("got %q, %v", got, err)
	}
	if eng.compileRuns.Load() != 2 || eng.slot == nil {
		t.Fatalf("expected slot populated")
	}

	// Warm CheckString reuses slot without C.
	if err := eng.CheckString(`{{ name }}`); err != nil {
		t.Fatalf("warm CheckString: %v", err)
	}
	if eng.compileRuns.Load() != 2 {
		t.Fatalf("warm CheckString should not recompile")
	}

	// Rejected admission NEVER replaces warm slot.
	assertRestrictedErr(t, eng.CheckString(`{!! name !!}`), ErrPolicy, "restricted.raw-echo", 1, 1)
	if _, err := eng.RenderString(`{!! name !!}`, map[string]any{"name": "x"}); err == nil {
		t.Fatalf("expected raw echo failure")
	}
	compilesBefore := eng.compileRuns.Load()
	got, err = eng.RenderString(`{{ name }}`, map[string]any{"name": "ok"})
	if err != nil || got != "ok" {
		t.Fatalf("warm render after rejected admission failed: %q, %v", got, err)
	}
	if eng.compileRuns.Load() != compilesBefore {
		t.Fatalf("warm slot was evicted by rejected admission!")
	}

	// Nonblocking compile permit returns ErrLimit immediately when busy.
	eng.compilePerm <- struct{}{}
	assertRestrictedErr(t, eng.CheckString(`{{ other }}`), ErrLimit, "restricted.limit-compile-busy", 1, 1)
	_, err = eng.RenderString(`{{ other }}`, map[string]any{"other": "x"})
	assertRestrictedErr(t, err, ErrLimit, "restricted.limit-compile-busy", 1, 1)
	<-eng.compilePerm

	// Over maxRetainedBytes still runs uncached without replacing slot.
	c := defaultRestrictedCeilings()
	c.maxRetainedBytes = 16
	smallSlotEng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)
	got, err = smallSlotEng.RenderString(`{{ name }}`, map[string]any{"name": "ok"})
	if err != nil || got != "ok" {
		t.Fatalf("uncached run failed: %q, %v", got, err)
	}
	if smallSlotEng.slot != nil {
		t.Fatalf("artifact above maxRetainedBytes should not populate slot")
	}
}

func TestRestrictedBoundaries(t *testing.T) {
	t.Run("source size exact vs over", func(t *testing.T) {
		eng := NewRestricted(RestrictedPolicyV1())
		exact := strings.Repeat("a", 64<<10)
		if err := eng.CheckString(exact); err != nil {
			t.Fatalf("exact 64 KiB failed: %v", err)
		}
		assertRestrictedErr(t, eng.CheckString(exact+"a"), ErrLimit, "restricted.limit-source-bytes", 1, 1)
		assertRestrictedErr(t, eng.CheckString("\xff"), ErrSyntax, "restricted.invalid-utf8", 1, 1)
	})

	t.Run("JSON depth, width, values, scalar bytes, string bytes", func(t *testing.T) {
		c := defaultRestrictedCeilings()
		c.maxJSONDepth = 4
		c.maxJSONWidth = 3
		c.maxJSONValues = 6
		c.maxJSONStringBytes = 8
		c.maxJSONScalarBytes = 12
		eng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)

		// Depth 4 ok: root(1) -> a(2) -> b(3) -> c(4)
		okDepth := map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{}}}}
		if _, err := eng.RenderString("", okDepth); err != nil {
			t.Fatalf("depth 4 failed: %v", err)
		}
		badDepth := map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{"d": map[string]any{}}}}}
		_, err := eng.RenderString("", badDepth)
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-json-depth", 1, 1)

		// Width 3 ok vs 4 over
		if _, err := eng.RenderString("", map[string]any{"a": 1, "b": 2, "c": 3}); err != nil {
			t.Fatalf("width 3 failed: %v", err)
		}
		_, err = eng.RenderString("", map[string]any{"a": 1, "b": 2, "c": 3, "d": 4})
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-json-width", 1, 1)

		// Total values: root(1) + arr(2) + 3 ints(5) + arr2(6) ok vs +1 over
		if _, err := eng.RenderString("", map[string]any{"a": []any{1, 2, 3}, "b": []any{}}); err != nil {
			t.Fatalf("6 values failed: %v", err)
		}
		_, err = eng.RenderString("", map[string]any{"a": []any{1, 2, 3}, "b": []any{4}})
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-json-values", 1, 1)

		// String bytes: key "k"(1) + val(8) = 9 <= 12 ok; val(9) > 8 fails single-string cap
		if _, err := eng.RenderString("", map[string]any{"k": "12345678"}); err != nil {
			t.Fatalf("8-byte string failed: %v", err)
		}
		_, err = eng.RenderString("", map[string]any{"k": "123456789"})
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-json-string-bytes", 1, 1)

		// Scalar bytes: "a"(1)+"12345"(5)+"b"(1)+"12345"(5) = 12 ok; +1 over
		if _, err := eng.RenderString("", map[string]any{"a": "12345", "b": "12345"}); err != nil {
			t.Fatalf("12 scalar bytes failed: %v", err)
		}
		_, err = eng.RenderString("", map[string]any{"a": "12345", "b": "123456"})
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-json-scalar-bytes", 1, 1)
	})

	t.Run("blade tokens including stripped comment splits", func(t *testing.T) {
		c := defaultRestrictedCeilings()
		c.maxBladeTokens = 10
		eng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)
		// 5 repeats of "{{--x--}}a": 5 comments + 5 text segments = 10 Blade tokens
		if err := eng.CheckString(strings.Repeat("{{--x--}}a", 5)); err != nil {
			t.Fatalf("10 blade tokens failed: %v", err)
		}
		assertRestrictedErr(t, eng.CheckString(strings.Repeat("{{--x--}}a", 6)), ErrLimit, "restricted.limit-blade-tokens", 1, 1)
	})

	t.Run("inner syntax tokens across echoes", func(t *testing.T) {
		c := defaultRestrictedCeilings()
		c.maxSyntaxTokens = 12
		eng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)
		// Each "{{ a }}" has 3 inner tokens: ident("a"), ";", "eof". 4 echoes = 12 tokens.
		if err := eng.CheckString(strings.Repeat("{{ a }}", 4)); err != nil {
			t.Fatalf("12 syntax tokens failed: %v", err)
		}
		assertRestrictedErr(t, eng.CheckString(strings.Repeat("{{ a }}", 5)), ErrLimit, "restricted.limit-syntax-tokens", 0, 0)
	})

	t.Run("postfix chain and grouping depth boundaries", func(t *testing.T) {
		c := defaultRestrictedCeilings()
		c.maxCompileDepth = 6
		eng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)
		// Echo(1) + a(1) + 4 .b wraps = height 6 (ok)
		if err := eng.CheckString(`{{ a.b.b.b.b }}`); err != nil {
			t.Fatalf("depth 6 chain failed: %v", err)
		}
		// Echo(1) + a(1) + 5 .b wraps = height 7 (over)
		assertRestrictedErr(t, eng.CheckString(`{{ a.b.b.b.b.b }}`), ErrLimit, "restricted.limit-compile-depth", 1, 0)
		// Grouping consumes depth: Echo(1) + 4 parens + a(1) = 6 (ok), 5 parens = 7 (over)
		if err := eng.CheckString(`{{ ((((a)))) }}`); err != nil {
			t.Fatalf("depth 6 parens failed: %v", err)
		}
		assertRestrictedErr(t, eng.CheckString(`{{ (((((a))))) }}`), ErrLimit, "restricted.limit-compile-depth", 1, 0)
	})

	t.Run("silent equal-string loop hits eval work ceiling", func(t *testing.T) {
		c := defaultRestrictedCeilings()
		c.evalWork = 5000
		eng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)
		src := "@foreach(x in rows)@if(left == right)@endif\n@endforeach"
		if err := eng.CheckString(src); err != nil {
			t.Fatalf("CheckString failed: %v", err)
		}
		rows := make([]any, 200)
		for i := range rows {
			rows[i] = i
		}
		longStr := strings.Repeat("z", 100)
		out, err := eng.RenderString(src, map[string]any{
			"rows":  rows,
			"left":  longStr,
			"right": longStr,
		})
		if out != "" {
			t.Fatalf("expected empty output on work limit, got %q", out)
		}
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-eval-work", 1, 0)
	})

	t.Run("output bytes exact fit vs over returns zero output", func(t *testing.T) {
		c := defaultRestrictedCeilings()
		c.evalOutputBytes = 10
		eng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)
		// "<>" escapes to "&lt;&gt;" (8 bytes) + "ab" = 10 bytes
		got, err := eng.RenderString(`{{ s }}ab`, map[string]any{"s": "<>"})
		if err != nil || got != "&lt;&gt;ab" {
			t.Fatalf("exact fit failed: %q, %v", got, err)
		}
		out, err := eng.RenderString(`{{ s }}abc`, map[string]any{"s": "<>"})
		if out != "" {
			t.Fatalf("expected empty output on overflow, got %q", out)
		}
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-output-bytes", 1, 0)
	})
}

func TestRestrictedDiagnosticsLocationsAndNoLeak(t *testing.T) {
	eng := NewRestricted(RestrictedPolicyV1())

	// CRLF + multibyte characters: é(line 1) \r\n β (col 1) ' '(col 2) {!! n !!}(col 3)
	rawSrc := "é\r\nβ {!! n !!}"
	assertRestrictedErr(t, eng.CheckString(rawSrc), ErrPolicy, "restricted.raw-echo", 2, 3)
	_, err := eng.RenderString(rawSrc, map[string]any{"n": "TOP_SECRET_VALUE"})
	assertRestrictedErr(t, err, ErrPolicy, "restricted.raw-echo", 2, 3)
	if strings.Contains(err.Error(), "TOP_SECRET_VALUE") {
		t.Fatalf("secret leaked in diagnostic: %v", err)
	}

	// Runtime error location: é \r\n β(1) ' '(2) {{(3-4) ' '(5) n.field(6)
	selSrc := "é\r\nβ {{ n.field }}"
	_, err = eng.RenderString(selSrc, map[string]any{"n": 0, "secret_key": "TOP_SECRET_VALUE"})
	assertRestrictedErr(t, err, ErrRender, "restricted.select-receiver", 2, 6)
	if strings.Contains(err.Error(), "TOP_SECRET_VALUE") || strings.Contains(err.Error(), "secret_key") || strings.Contains(err.Error(), "field") {
		t.Fatalf("data or identifier leaked in diagnostic: %v", err)
	}
	// Repeat warm (from cache slot): exact same location.
	_, err = eng.RenderString(selSrc, map[string]any{"n": 0})
	assertRestrictedErr(t, err, ErrRender, "restricted.select-receiver", 2, 6)
}

func TestRestrictedAuditHardening(t *testing.T) {
	t.Run("RenderJSON charges prepAlloc for strings, unescape, maps, and slices", func(t *testing.T) {
		c := defaultRestrictedCeilings()
		c.prepAlloc = 512
		eng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)

		// Long plain string exceeds prepAlloc
		_, err := eng.RenderJSON("", []byte(`{"a":"`+strings.Repeat("x", 1024)+`"}`))
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-prep-alloc", 1, 1)

		// Escaped string exceeds prepAlloc
		_, err = eng.RenderJSON("", []byte(`{"a":"`+strings.Repeat(`\n`, 600)+`"}`))
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-prep-alloc", 1, 1)

		// Slice elements exceed prepAlloc
		_, err = eng.RenderJSON("", []byte(`{"a":[`+strings.Repeat("1,", 60)+`1]}`))
		assertRestrictedErr(t, err, ErrLimit, "restricted.limit-prep-alloc", 1, 1)
	})

	t.Run("preflightMap allows acyclic subslice and rejects cyclic subslice", func(t *testing.T) {
		eng := NewRestricted(RestrictedPolicyV1())
		acyclic := []any{"ok", nil}
		acyclic[1] = acyclic[:1]
		got, err := eng.RenderString(`{{ s[1][0] }}`, map[string]any{"s": acyclic})
		if err != nil || got != "ok" {
			t.Fatalf("acyclic subslice failed: got=%q err=%v", got, err)
		}

		cyclic := []any{nil, nil}
		cyclic[0] = cyclic[:1]
		_, err = eng.RenderString(`{{ s[0] }}`, map[string]any{"s": cyclic})
		assertRestrictedErr(t, err, ErrRender, "restricted.data-cycle", 1, 1)
	})

	t.Run("adjacent comments do not overcount Blade token splits", func(t *testing.T) {
		c := defaultRestrictedCeilings()
		c.maxBladeTokens = 4
		eng := newRestrictedWithCeilings(RestrictedPolicyV1(), c)
		// "a{{--1--}}{{--2--}}b": 2 text pieces ("a", "b") + 2 comments = 4 Blade tokens.
		if err := eng.CheckString(`a{{--1--}}{{--2--}}b`); err != nil {
			t.Fatalf("expected 4 tokens to fit maxBladeTokens=4, got %v", err)
		}
	})

	t.Run("ordinary Engine optional indexing matches restricted semantics", func(t *testing.T) {
		eng := New()
		for _, tc := range []struct {
			name string
			src  string
			data map[string]any
			want string
		}{
			{"empty slice", `{{ empty?.[0] ?? 'none' }}`, map[string]any{"empty": []any{}}, "none"},
			{"empty array", `{{ empty?.[0] ?? 'none' }}`, map[string]any{"empty": [0]int{}}, "none"},
			{"empty string", `{{ empty?.[0] ?? 'none' }}`, map[string]any{"empty": ""}, "none"},
			{"in-bounds slice", `{{ xs?.[1] ?? 'none' }}`, map[string]any{"xs": []string{"a", "b"}}, "b"},
		} {
			got, err := eng.RenderString(tc.src, tc.data)
			if err != nil || got != tc.want {
				t.Fatalf("%s: got=%q err=%v want=%q", tc.name, got, err, tc.want)
			}
		}
		if _, err := eng.RenderString(`{{ empty?.[-1] ?? 'none' }}`, map[string]any{"empty": []any{}}); err == nil {
			t.Fatal("expected error for negative optional index")
		}
	})

	t.Run("concurrent CheckString RenderString RenderJSON under race", func(t *testing.T) {
		eng := NewRestricted(RestrictedPolicyV1())
		templates := []string{
			`Hello {{ name }}`,
			`@if(ok)[{{ name }}]@else[no]@endif`,
			`{!! name !!}`,
			`@foreach(x in rows)[{{ x }}]@endforeach`,
		}
		var wg sync.WaitGroup
		for g := 0; g < 16; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					src := templates[(id+i)%len(templates)]
					_ = eng.CheckString(src)
					out, err := eng.RenderString(src, map[string]any{"name": "<b>", "ok": true, "rows": []any{1, 2}})
					if err != nil && out != "" {
						t.Errorf("non-empty output on error: %q (%v)", out, err)
					}
					out, err = eng.RenderJSON(src, []byte(`{"name":"<b>","ok":true,"rows":[1,2]}`))
					if err != nil && out != "" {
						t.Errorf("non-empty output on JSON error: %q (%v)", out, err)
					}
				}
			}(g)
		}
		wg.Wait()
	})
}

func FuzzRestricted(f *testing.F) {
	f.Add(`Hello {{ name }}`, `{"name":"<world>"}`)
	f.Add(`@foreach(x in rows)[{{ x }}]@endforeach`, `{"rows":[1,"<a>",true,null]}`)
	f.Add(`@if(ok){{ a?.b?.[0] ?? 'none' }}@endif`, `{"ok":true,"a":{"b":[]}}`)
	f.Add(`{!! raw !!}`, `{"raw":"x"}`)
	f.Add(`é\r\nβ {{ n.field }}`, `{"n":0}`)
	f.Add(`{{ 9223372036854775808 }}`, `{}`)

	eng := NewRestricted(RestrictedPolicyV1())
	f.Fuzz(func(t *testing.T, src, rawJSON string) {
		if len(src) > 70000 || len(rawJSON) > 70000 {
			return
		}
		if err := eng.CheckString(src); err != nil {
			if len(err.Error()) > 256 {
				t.Fatalf("CheckString error > 256 bytes: %d", len(err.Error()))
			}
		}
		out, err := eng.RenderJSON(src, []byte(rawJSON))
		if err != nil {
			if out != "" {
				t.Fatalf("non-empty output on error: %q (%v)", out, err)
			}
			if len(err.Error()) > 256 {
				t.Fatalf("RenderJSON error > 256 bytes: %d", len(err.Error()))
			}
		}
	})
}
