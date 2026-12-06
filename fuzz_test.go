package goblade

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/expr"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/parser"
	"github.com/bowerbird-si/goblade/internal/span"
)

// Inline seeds are replayed by ordinary go test as well as by the fuzzer.
func FuzzLexParse(f *testing.F) {
	for _, seed := range []string{
		"", "\xff\x00{{ name }}\r\n",
		"{{-- comment --}}@@if @{{ literal }}@verbatim {{ opaque }} @endverbatim",
		`<x-panel :name="'a > b'"><x-slot:title>{{ name }}</x-slot:title></x-panel>`,
		`@if(ok)@foreach(item in items){{ item }}@else</x-mismatch>`,
		`@code s := "@endcode"; x := {"a": [1, 2]} @endcode{{ x["a"] }}`,
		strings.Repeat("@if(true)", 40), strings.Repeat("x", 4097),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		const maxSource, maxDepth = 4096, 32
		const file span.FileID = 1
		for _, mode := range []lexer.Mode{lexer.TemplateMode, lexer.LosslessMode} {
			r := lexer.Lex(file, src, nil, mode, maxSource)
			if len(src) > maxSource {
				if len(r.Tokens) != 0 || len(r.Diagnostics) != 1 || !r.Diagnostics[0].Limit {
					t.Fatal("oversized source not rejected by lexer")
				}
				continue
			}
			end := 0
			for _, token := range r.Tokens {
				s := token.Span
				if s.File != file || s.Start != end || s.End <= s.Start || s.End > len(src) {
					t.Fatalf("invalid token partition at %d: %+v", end, token)
				}
				if b := token.Body; b != nil && (b.File != file || b.Start < s.Start || b.End < b.Start || b.End > s.End) {
					t.Fatalf("body outside token: %+v", token)
				}
				end = s.End
			}
			if end != len(src) {
				t.Fatalf("tokens cover %d of %d bytes", end, len(src))
			}
		}

		tree, ds := parser.Parse(file, src, nil, maxSource, maxDepth)
		if tree == nil || tree.Span.End != len(src) {
			t.Fatal("missing or truncated template tree")
		}
		if len(src) > maxSource && (len(ds) != 1 || !ds[0].Limit) {
			t.Fatal("oversized source not rejected by parser")
		}
		previous := 0
		for _, d := range ds {
			s := d.Span
			if s.File != file || s.Start < previous || s.End < s.Start || s.End > len(src) {
				t.Fatalf("invalid or unordered diagnostic: %+v", d)
			}
			previous = s.Start
		}
	})
}

func FuzzExpr(f *testing.F) {
	f.Add(`user?.Name ?? "none"`)
	f.Add(`data["x"] == data["x"]`)
	f.Add(`arr.map([1, 2], func(x) => x + 1)`)
	f.Add(`0..'2.5'`)
	f.Add(`[1, 2][0:1]`)
	f.Add(`1 << 9223372036854775807`)
	f.Add(`x := 0; for i := 0; i < 1_000_000; i++ { x += i }`)
	f.Add(`data["x"] = 1`)
	f.Add(`f := func(x) { return x + 1 }; n := f(2)`)
	f.Add(strings.Repeat("(", 64) + "0" + strings.Repeat(")", 64))
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 4096 {
			return
		}
		region := span.Span{File: 1, End: len(src)}
		newScope := func() *eval.Scope {
			return eval.NewScope(map[string]any{
				"user": (*struct{ Name string })(nil), "data": map[string]any{"x": []int{1, 2}},
			}, eval.Options{
				Budget: budget.New(budget.Limits{MaxWork: 1024, MaxIterations: 32, MaxExpansion: 64,
					MaxDepth: 8, MaxDataDepth: 8, MaxOutputBytes: 512}),
				Repanic: true,
			})
		}
		if x, ds := expr.Parse(src, region, 32); len(ds) == 0 {
			if x == nil {
				t.Fatal("successful parse returned no expression")
			}
			out, err := newScope().Echo(x, false)
			if err == nil && len(out) > 512 {
				t.Fatalf("echo exceeded output budget: %d bytes", len(out))
			}
		}
		if steps, ds := expr.ParseStatements(src, region, 32); len(ds) == 0 {
			_ = newScope().Exec(steps)
		}
	})
}

func FuzzRender(f *testing.F) {
	for _, seed := range []struct {
		source, data string
	}{
		{"{{ text }}", "<script>\xff\x00'&"},
		{"@foreach(i, item in values){{ i }}:{{ item }} @endforeach", "A&B"},
		{"@include(view)", "recursive"},
		{"@include(view)", "../bad/key"},
		{"@json(cycle)", ""},
		{"@fragment('outer')@fragment('inner'){{ text }}@endfragment @endfragment", "nested"},
		{`<x-box :title="text"><x-slot:heading>{{ text }}</x-slot:heading>body</x-box>`, `<&">`},
		{"@code total := 0; for i := 0; i < 20; i++ { total += i } @endcode{{ total }}", ""},
		{"@for(i := 0; i < 1000; i++){{ text }}@endfor", "iteration budget"},
		{"{{ text }}", strings.Repeat("<", 300)},
	} {
		f.Add(seed.source, seed.data)
	}
	e := NewEnvironment(WithLoader(MemoryLoader(map[string]string{
		"recursive":      "@include(view)",
		"components.box": "<div {{ attributes }}>{{ heading }}:{{ slot }}</div>",
	})), WithCache(0), MaxSourceBytes(4096), MaxParseDepth(32), MaxOutputBytes(1024),
		MaxIterations(32), MaxExpansion(64), MaxDepth(8), MaxDataDepth(8), MaxWork(8192))
	f.Fuzz(func(t *testing.T, src, input string) {
		if len(input) > 4096 {
			return
		}
		cycle := map[string]any{}
		cycle["self"] = cycle
		// Disable recovery only in this test so a panic becomes a fuzz finding.
		out, err := e.RenderString(src, map[string]any{
			"text": input, "view": input, "values": strings.SplitN(input, ",", 8), "cycle": cycle,
		}, func(c *renderConfig) { c.repanic = true }, WithFragment("outer"))
		if err != nil {
			if out != "" {
				t.Fatal("failed render returned output")
			}
			return
		}
		if len(out) > 1024 {
			t.Fatalf("render exceeded output budget: %d bytes", len(out))
		}
	})
}

func FuzzEscape(f *testing.F) {
	for _, s := range []string{"", "\x00\xff\xe2\x82", `<>&"' &amp; &#39; &#x22; &unknown;`, "☃\u2028"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4096 {
			return
		}
		for _, double := range []bool{false, true} {
			out := encode.Escape(s, double)
			if strings.ContainsAny(out, "<>\"'") || !utf8.ValidString(out) || len(out) > 6*len(s) {
				t.Fatalf("invalid escaped output (double=%t): %q", double, out)
			}
			if !double && encode.Escape(out, false) != out {
				t.Fatalf("escaping without double encoding is not idempotent: %q", out)
			}
		}
	})
}

func FuzzJSONJS(f *testing.F) {
	f.Add(`</script><script>"'&`, uint8(0))
	f.Add("\u2028\u2029\x00", uint8(1))
	f.Add("\xff", uint8(2))
	f.Add("01", uint8(3))
	f.Add("cycle", uint8(4))
	f.Add("depth", uint8(253))
	f.Fuzz(func(t *testing.T, s string, shape uint8) {
		if len(s) > 4096 {
			return
		}
		var v encode.JSONValue = s
		switch shape % 6 {
		case 1:
			key := "text"
			if s == key {
				key = "value"
			}
			v = encode.Object{{Key: key, Value: s}, {Key: s, Value: []any{nil, true, int64(-2)}}}
		case 2:
			v = encode.Array{{Key: "0", Value: s}, {Key: "1", Value: false}}
		case 3:
			v = []any{[]any{s}, s, 1.25}
		case 4:
			cycle := []any{s, nil}
			cycle[1] = cycle
			v = cycle
		case 5:
			for i := 0; i < 1+int(shape>>3); i++ {
				v = []any{v}
			}
		}
		const outputLimit = 8192
		for _, tc := range []struct {
			fn   func(encode.JSONValue, encode.JSONFlags, int, int) (string, error)
			json bool
		}{{encode.EncodeJSON, true}, {encode.EncodeJS, false}} {
			out, err := tc.fn(v, encode.BladeDefault, 8, outputLimit)
			if err != nil {
				if !errors.Is(err, encode.ErrDepth) && !errors.Is(err, encode.ErrInvalidUTF8) &&
					!errors.Is(err, encode.ErrRecursion) && !errors.Is(err, encode.ErrOutputLimit) {
					t.Fatalf("unexpected encoding error: %v", err)
				}
				continue
			}
			if len(out) > outputLimit || !utf8.ValidString(out) || strings.ContainsAny(out, "<>&\u2028\u2029") {
				t.Fatalf("invalid script payload: %q", out)
			}
			if !tc.json {
				prefix, suffix := "JSON.parse('", "')"
				if shape%6 == 0 {
					prefix, suffix = "'", "'"
				}
				if !strings.HasPrefix(out, prefix) || !strings.HasSuffix(out, suffix) || strings.Count(out, "'") != 2 {
					t.Fatalf("invalid JavaScript string delimiters: %q", out)
				}
				continue
			}
			if !json.Valid([]byte(out)) || strings.Contains(out, "'") {
				t.Fatalf("invalid script JSON: %q", out)
			}
			if shape%6 == 0 {
				var decoded string
				if err := json.Unmarshal([]byte(out), &decoded); err != nil || decoded != s {
					t.Fatalf("JSON string did not round-trip: %q, %v", decoded, err)
				}
			}
		}
	})
}

func FuzzAttributes(f *testing.F) {
	f.Add("title", `"'><tag>&amp;`, uint8(0))
	f.Add("bad name", "bad", uint8(0))
	f.Add("class", "a\t b", uint8(1))
	f.Add("wire:key", "\xff\r\n", uint8(2))
	f.Add("x-data", "", uint8(3))
	f.Add("style", "color: red", uint8(5))
	f.Add("0", "0", uint8(0x8b))
	f.Fuzz(func(t *testing.T, name, input string, kind uint8) {
		if len(name) > 256 || len(input) > 2048 {
			return
		}
		var v any = input
		switch kind % 6 {
		case 1:
			v = StringableAttribute(input)
		case 2:
			v = TrustedHTML(input)
		case 3:
			v = true
		case 5:
			// A small DAG must not be copied as an exponentially large tree.
			for i := 0; i < 24; i++ {
				v = Attributes{{Name: "0", Value: v}, {Name: "1", Value: v}}
			}
		}
		bag, err := NewAttributeBag(Attribute{Name: name, Value: v})
		if err != nil {
			return
		}
		var def any = input
		if kind%6 == 4 {
			def = bag.Prepends(input)
		}
		bag, err = bag.Merge(Attributes{{Name: name, Value: def}, {Name: "class", Value: "default"}}, kind&1 != 0)
		if err != nil {
			return
		}
		h, err := bag.RenderHTML()
		if err != nil {
			if bag.HTML().String() != "" {
				t.Fatal("HTML must discard a serialization error")
			}
			return
		}
		out := h.String()
		if bag.HTML().String() != out || len(out) > 12*len(input)+len(name)+64 || !utf8.ValidString(out) {
			t.Fatalf("invalid attribute output: %q", out)
		}
		_, numeric := encode.IntegerKey(name)
		for rest := out; rest != ""; {
			key, value, ok := strings.Cut(rest, `="`)
			known := key == "class" || key == name || numeric && (key == "0" || key == "1")
			if !ok || !known || strings.ContainsAny(key, " \t\r\n<>\"'") {
				t.Fatalf("invalid attribute name or delimiter: %q", rest)
			}
			raw, tail, ok := strings.Cut(value, `"`)
			if !ok || strings.ContainsAny(raw, "<>\"") || (tail != "" && !strings.HasPrefix(tail, " ")) {
				t.Fatalf("invalid quoted attribute: %q", rest)
			}
			rest = strings.TrimPrefix(tail, " ")
		}
	})
}
