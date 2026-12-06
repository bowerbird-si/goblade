package lexer

import (
	"github.com/bowerbird-si/goblade/internal/testfixture"

	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assertPartition(t *testing.T, source string, result Result) {
	t.Helper()
	var rebuilt strings.Builder
	end := 0
	for _, tok := range result.Tokens {
		if tok.Span.File != 1 || tok.Span.Start != end || tok.Span.End <= end || tok.Span.End > len(source) {
			t.Fatalf("invalid token after byte %d: %+v", end, tok)
		}
		if tok.Body != nil && (tok.Body.Start < tok.Span.Start || tok.Body.End > tok.Span.End || tok.Body.Start > tok.Body.End) {
			t.Fatalf("invalid token body: %+v", tok)
		}
		rebuilt.WriteString(tok.Span.Slice(source))
		end = tok.Span.End
	}
	if got := rebuilt.String(); got != source {
		t.Fatalf("byte partition lost input at %d/%d", end, len(source))
	}
}

func TestPhaseOrderAndEscapes(t *testing.T) {
	s := "@verbatim{{-- kept --}}<x-chip/>@@if@endverbatim\r\n{{-- <x-hidden /> --}}<x-pkg::panel :id=\"ids[0]\"/>\n @{{ client }} @{!! html !!} @@IF (flag) é@if(((')' == ')')))\rK@endif @ENDIF \r"
	r := Lex(1, s, nil, TemplateMode, 0)
	assertPartition(t, s, r)
	if len(r.Diagnostics) != 0 {
		t.Fatal(r.Diagnostics)
	}
	var nontext []Token
	for _, x := range r.Tokens {
		if x.Kind != Text {
			nontext = append(nontext, x)
		}
	}
	want := []Kind{Verbatim, Comment, Tag, Escaped, Escaped, Escaped, Directive, Directive}
	if len(nontext) != len(want) {
		t.Fatalf("%+v", nontext)
	}
	for i, x := range nontext {
		if x.Kind != want[i] {
			t.Errorf("%d: %+v", i, x)
		}
	}
	if !nontext[2].StripNewline || !nontext[6].StripNewline || nontext[7].StripNewline {
		t.Fatal(nontext)
	}
}

func TestEchoDelimiters(t *testing.T) {
	s := "{{ {'x': \"}}\", 'y': {'z': `}}}`}}}}|{{{ '}}}' }}}|{!! '!!}' !!}"
	r := Lex(1, s, nil, TemplateMode, 0)
	assertPartition(t, s, r)
	if len(r.Diagnostics) != 0 {
		t.Fatal(r.Diagnostics)
	}
	k := 0
	for _, tok := range r.Tokens {
		if tok.Kind == Echo {
			k++
		}
	}
	if k != 3 {
		t.Fatalf("wanted three echoes: %+v", r.Tokens)
	}
	raw := Lex(1, s, nil, LosslessMode, 0)
	assertPartition(t, s, raw)
	if got := raw.Tokens[0].Body.Slice(s); got != " {'x': \"" {
		t.Fatalf("opaque mode chose an unexpected PHP closing delimiter: %q", got)
	}
}

func TestWholeTagRules(t *testing.T) {
	for _, name := range []string{"if", "class", "style", "extends", "extendsfirst", "include", "switch", "elseif", "parent", "props", "checked", "js"} {
		for _, nl := range []string{"\r", "\r\n", "\n"} {
			s := "@" + strings.ToUpper(name) + " (true)" + nl + nl
			r := Lex(1, s, nil, TemplateMode, 0)
			assertPartition(t, s, r)
			if len(r.Tokens) != 2 || len(r.Diagnostics) != 0 {
				t.Fatalf("%s: %+v", name, r)
			}
			want := name != "class" && name != "style" && name != "extends" && name != "extendsfirst" && name != "switch"
			if r.Tokens[0].StripNewline != want {
				t.Errorf("strip %s: %v", name, r.Tokens[0].StripNewline)
			}
		}
	}
	for _, s := range []string{"@endif \n", "@endif\t\n", "@endif\n(false)", "@endif{{-- discarded --}}\r\n"} {
		r := Lex(1, s, nil, TemplateMode, 0)
		if want := s[6] != ' ' && s[6] != '\t'; r.Tokens[0].StripNewline != want || r.Tokens[0].Body != nil {
			t.Errorf("%q: %+v", s, r)
		}
	}
}

func TestRawCodeAndNamespaces(t *testing.T) {
	var table Table
	table.RegisterTagNamespace("ui", "pkg::prefix")
	s := "@code x := `@endcode`; y := \"@endcode\"; /* @endcode */ @endcode\r<ui:item>ok</ui:item>\r<x:other/>"
	r := Lex(1, s, &table, TemplateMode, 0)
	assertPartition(t, s, r)
	if len(r.Diagnostics) != 0 || len(r.Tokens) != 7 {
		t.Fatalf("%+v", r)
	}
	if x := r.Tokens[0]; x.Kind != Code || !x.StripNewline || !strings.Contains(x.Body.Slice(s), "/* @endcode */") {
		t.Fatal(x)
	}
	if x := r.Tokens[2]; x.Name != "pkg::prefix-item" || x.TagKey != "ui:item" {
		t.Fatal(x)
	}
	if x := r.Tokens[4]; !x.Closing || !x.StripNewline {
		t.Fatal(x)
	}
}

func TestSourceLimit(t *testing.T) {
	r := Lex(1, "12345", nil, TemplateMode, 4)
	if len(r.Tokens) != 0 || len(r.Diagnostics) != 1 || !r.Diagnostics[0].Limit {
		t.Fatal(r)
	}
}

func TestOracleLosslessPartition(t *testing.T) {
	for _, group := range []string{"compiler-whitespace", "whitespace"} {
		root := testfixture.Path(t, filepath.Join("..", "..", "..", "oxblade", "conformance"), "cases", group)
		cases, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			if !c.IsDir() {
				continue
			}
			t.Run(c.Name(), func(t *testing.T) {
				data, err := os.ReadFile(filepath.Join(root, c.Name(), "template.blade.php"))
				if err != nil {
					t.Fatal(err)
				}
				text := string(data)
				r := Lex(1, text, nil, LosslessMode, 0)
				assertPartition(t, text, r)
				if len(r.Diagnostics) > 0 {
					t.Fatalf("%+v", r.Diagnostics)
				}
			})
		}
	}
}

func FuzzLosslessPartition(f *testing.F) {
	f.Add("é@if(1){{-- {{ --}}\r\n<x-a/> @{{ value }}")
	f.Add("@verbatim{{{a}}}@endverbatim")
	f.Add("<x-a v='{{ \"quoted\" }}'>")
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > DefaultMaxSourceBytes {
			return
		}
		for _, mode := range []Mode{TemplateMode, LosslessMode} {
			assertPartition(t, s, Lex(1, s, nil, mode, 0))
		}
	})
}

func TestOnlyEchoesAreActiveInsideOpaqueArguments(t *testing.T) {
	s := "@client(@if(flag), {{ x }}) @@if (@include('x'), {{ y }})"
	r := Lex(1, s, nil, TemplateMode, 0)
	assertPartition(t, s, r)
	var kinds []Kind
	for _, tok := range r.Tokens {
		if tok.Kind != Text {
			kinds = append(kinds, tok.Kind)
		}
	}
	if len(r.Diagnostics) != 0 || len(kinds) != 3 || kinds[0] != Echo || kinds[1] != Escaped || kinds[2] != Echo {
		t.Fatalf("%v %+v", kinds, r.Diagnostics)
	}
}
