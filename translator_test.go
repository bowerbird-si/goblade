package goblade_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/translate"
)

func ExampleWithTranslator() {
	files := translate.MemoryLoader{
		"en/messages.json": map[string]any{
			"greeting": "<b>Hello, :Name!</b>",
			"items":    "{0} No items|{1} One item|[2,*] :count items",
		},
		"nl/messages.json": map[string]any{
			"greeting": "<b>Hallo, :Name!</b>",
		},
	}
	tr, err := translate.New("en", "en", files)
	if err != nil {
		panic(err)
	}
	engine := goblade.New(goblade.WithTranslator(tr))
	ctx := translate.WithLocale(context.Background(), "nl")
	out, err := engine.RenderString(
		"{{ __('messages.greeting', {name: name}) }}\n"+
			"<p>@lang('messages.greeting', {name: name})</p>\n"+
			"{{ trans_choice('messages.items', items) }}",
		map[string]any{"name": "guest", "items": 2},
		goblade.WithContext(ctx),
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output:
	// &lt;b&gt;Hallo, Guest!&lt;/b&gt;
	// <p><b>Hallo, Guest!</b></p>
	// 2 items
}

func TestTranslationRender(t *testing.T) {
	engine := goblade.New()
	for _, tc := range []struct{ name, source, want string }{
		{"raw and escaped", `@choice('{1}<b>:count</b>|other', 1) {{ trans_choice('{1}<b>:count</b>|other', [42]) }}`, "<b>1</b> &lt;b&gt;1&lt;/b&gt;"},
		{"nested", `<p>@lang({name: 'outer'})Outer :name [@lang({name: 'inner'})Inner :name @endlang] @endlang</p>`, "<p>Outer inner [Inner inner]</p>"},
		{"rendered key", `@lang({name: 'guest'}) Hello {{ word }}, :Name! @endlang`, "Hello &lt;b&gt;, Guest!"},
		{"count and case", `{{ trans_choice(':count :Count :COUNT', 1.0e15, {count: nil}) }}|{{ trans('Hi :Name/:NAME', {name: 'ßeta'}) }}`, "1.0E+15 1.0E+15 1.0E+15|Hi Sseta/SSETA"},
		{"mixed-case CRLF", "@LaNg('hi')\r\n@LaNg\r\nworld @EnDlAnG\r\n@ChOiCe('one|many', 2)\r\n\r\n", "hiworldmany\r\n"},
		{"literal lt", `{{ __('Less than: :value', {value: '<'}) }}`, "Less than: &lt;"},
		{"scalar replacements", `@lang(':enabled/:disabled/:price', {enabled: true, disabled: false, price: 1.0e15})`, "1//1.0E+15"},
		{"no recursion", `@lang(':first', {first: ':second', second: 'no'})`, ":second"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !formatBridgeEnabled && (tc.name == "count and case" || tc.name == "scalar replacements") {
				t.Skip("requires PHP float/Unicode formatting (built with goblade_no_format)")
			}
			got, err := engine.RenderString(tc.source, map[string]any{"word": "<b>"})
			if err != nil || got != tc.want {
				t.Fatalf("got %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}

func TestTranslationLocalePrecedence(t *testing.T) {
	tr, err := translate.New("en", "en", translate.MemoryLoader{
		"en.json": map[string]any{"line": "en"},
		"nl.json": map[string]any{"line": "nl"},
		"fr.json": map[string]any{"line": "fr"},
		"de.json": map[string]any{"line": "de"},
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := goblade.New(goblade.WithTranslator(tr), goblade.WithLocale("nl"),
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{"child": `@lang('line')`})))
	for _, tc := range []struct {
		name, source, want string
		opts               []goblade.RenderOption
	}{
		{"translator", `{{ __('line') }}`, "en", nil},
		{"engine", `{{ __('line') }}`, "nl", nil},
		{"context", `@includeisolated('child')`, "fr", []goblade.RenderOption{goblade.WithContext(translate.WithLocale(t.Context(), "fr"))}},
		{"render", `@includeisolated('child')`, "de", []goblade.RenderOption{
			goblade.WithContext(translate.WithLocale(t.Context(), "fr")), goblade.WithRenderLocale("de"),
		}},
		{"explicit", `@lang('line', {}, 'en')`, "en", []goblade.RenderOption{goblade.WithRenderLocale("de")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := engine
			if tc.name == "translator" {
				e = goblade.New(goblade.WithTranslator(tr))
			}
			got, err := e.RenderString(tc.source, nil, tc.opts...)
			if err != nil || got != tc.want {
				t.Fatalf("got %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}

func TestTranslationLimits(t *testing.T) {
	big := strings.Repeat("x", 4096)
	data := map[string]any{"big": big}
	for _, tc := range []struct {
		opt goblade.Option
		src string
	}{
		{goblade.MaxOutputBytes(2000), `@lang(':big:big', {big})`},
		{goblade.MaxOutputBytes(2000), `{{ __(':Big', {big}) }}`},
		{goblade.MaxWork(512), `@lang(':big', {big})`},
		{goblade.MaxWork(512), `@choice('one|many', big)`},
	} {
		got, err := goblade.New(tc.opt).RenderString(tc.src, data)
		if got != "" || !errors.Is(err, goblade.ErrLimit) {
			t.Errorf("%s = %q, %v; want a limit error", tc.src, got, err)
		}
	}
}
