package lexer

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
)

// DirectiveSpec describes recognition and the static structure of a directive.
type DirectiveSpec struct {
	Labeled bool
	// WholeTag enables W2 for an immediately adjacent newline.
	WholeTag bool
	// Ends lists the legal closing directives.
	Ends []string
	// Branches lists the legal alternate markers.
	Branches []string
	// Closer marks a standalone closing or alternate marker.
	Closer bool
	// End marks an explicit registered closing directive.
	End bool
	// Region marks a registered region block.
	Region bool
}

// Table extends the built-in directive inventory. Register extensions before parsing.
type Table struct {
	custom     map[string]DirectiveSpec
	namespaces map[string]string
}

// RegisterDirective recognizes a custom inline directive, optionally applying W2.
func (t *Table) RegisterDirective(name string, wholeTag bool) {
	t.set(name, DirectiveSpec{WholeTag: wholeTag, Labeled: true})
}

// RegisterCondition recognizes an if-like condition and its unless, else and end forms.
func (t *Table) RegisterCondition(name string) {
	name = strings.ToLower(name)
	end, alt := "end"+name, "else"+name
	s := DirectiveSpec{WholeTag: true, Ends: []string{end}, Branches: []string{alt, "else"}}
	t.set(name, s)
	t.set("unless"+name, s)
	t.set(end, DirectiveSpec{WholeTag: true, Closer: true, End: true})
	t.set(alt, DirectiveSpec{WholeTag: true, Closer: true})
}

// RegisterBlock recognizes a paired custom block.
func (t *Table) RegisterBlock(open, close string, wholeTag bool) {
	t.registerPair(open, close, wholeTag, false)
}

// RegisterRegion recognizes a paired custom region.
func (t *Table) RegisterRegion(open, close string, wholeTag bool) {
	t.registerPair(open, close, wholeTag, true)
}

func (t *Table) registerPair(open, close string, wholeTag, region bool) {
	t.set(open, DirectiveSpec{WholeTag: wholeTag, Ends: []string{strings.ToLower(close)}, Region: region, Labeled: true})
	t.set(close, DirectiveSpec{WholeTag: wholeTag, Closer: true, End: true})
}

func (t *Table) set(name string, spec DirectiveSpec) {
	if t.custom == nil {
		t.custom = make(map[string]DirectiveSpec)
	}
	t.custom[strings.ToLower(name)] = spec
}

// RegisterTagNamespace maps tags like <ui:card> to the component prefix, e.g. "pkg::ui" makes "pkg::ui-card".
func (t *Table) RegisterTagNamespace(namespace, prefix string) {
	if t.namespaces == nil {
		t.namespaces = make(map[string]string)
	}
	t.namespaces[namespace] = prefix
}

// Lookup resolves a directive spelling without the leading @. A nil table uses just the built-ins.
func (t *Table) Lookup(name string) (DirectiveSpec, bool) {
	name = strings.ToLower(name)
	if t != nil {
		if spec, ok := t.custom[name]; ok {
			return spec, true
		}
	}
	spec, ok := builtins[name]
	return spec, ok
}

var builtins = builtinTable()

func builtinTable() map[string]DirectiveSpec {
	m := make(map[string]DirectiveSpec)
	for _, name := range strings.Fields(`
		break continue let code php verbatim unset use inject class style checked selected disabled readonly
		required bool csrf method json js include includeif includewhen includeunless includefirst
		includeisolated each extends extendsfirst yield parent stack props aware vite
		vitereactrefresh fonts dump dd
	`) {
		m[name] = DirectiveSpec{WholeTag: true}
	}
	// All three translation forms are PHP-style tags. The parser
	// distinguishes inline @lang from a block opener.
	m["choice"] = DirectiveSpec{WholeTag: true}
	for _, family := range []struct{ open, ends, branches string }{
		{"if", "endif", "elseif else"}, {"unless", "endunless", "else"}, {"isset", "endisset", "else"},
		{"empty", "endempty", "else"}, {"switch", "endswitch", "case default"},
		{"auth", "endauth", "elseauth else"}, {"guest", "endguest", "elseguest else"},
		{"can", "endcan", "elsecan else"}, {"cannot", "endcannot", "elsecannot else"},
		{"canany", "endcanany", "elsecanany else"},
		{"env", "endenv", "else"}, {"production", "endproduction", "else"},
		{"session", "endsession", "else"}, {"context", "endcontext", "else"},
		{"hassection", "endif", "elseif else"}, {"sectionmissing", "endif", "elseif else"},
		{"hasstack", "endif", "elseif else"},
		{"foreach", "endforeach", ""}, {"forelse", "endforelse", "empty"},
		{"for", "endfor", ""}, {"while", "endwhile", ""}, {"error", "enderror", ""},
		{"section", "endsection stop show append overwrite", ""},
		{"push", "endpush", ""}, {"prepend", "endprepend", ""}, {"pushonce", "endpushonce", ""},
		{"prependonce", "endprependonce", ""}, {"pushif", "endpushif", "elsepushif elsepush"},
		{"region", "endregion", ""}, {"once", "endonce", ""}, {"fragment", "endfragment", ""},
		{"component", "endcomponent", ""}, {"componentfirst", "endcomponentfirst endcomponent", ""},
		{"slot", "endslot", ""}, {"lang", "endlang", ""},
		{"php", "endphp", ""}, {"verbatim", "endverbatim", ""}, {"code", "endcode", ""},
	} {
		s := DirectiveSpec{WholeTag: true, Ends: strings.Fields(family.ends), Branches: strings.Fields(family.branches)}
		m[family.open] = s
		for _, x := range s.Ends {
			b := m[x]
			b.Closer, b.WholeTag, b.End = true, true, true
			m[x] = b
		}
		for _, x := range s.Branches {
			b := m[x]
			b.Closer, b.WholeTag = true, true
			m[x] = b
		}
	}
	s := m["empty"]
	s.Closer = true
	m["empty"] = s
	for _, name := range strings.Fields("class style extends extendsfirst switch verbatim endverbatim endphp endcode") {
		s := m[name]
		s.WholeTag = false
		m[name] = s
	}
	return m
}

// GrammarKey fingerprints only custom rules potentially recognized in source.
// The conservative substring test can include inert spellings (e.g. comments),
// but never excludes a rule capable of changing the token stream.
func (t *Table) GrammarKey(source string) string {
	if t == nil || len(t.custom)+len(t.namespaces) == 0 {
		return ""
	}
	lower := strings.ToLower(source)
	rules := make(map[string]DirectiveSpec)
	for name, spec := range t.custom {
		if strings.Contains(lower, "@"+name) {
			rules[name] = spec
		}
	}
	namespaces := make(map[string]string)
	for name, prefix := range t.namespaces {
		if strings.Contains(lower, "<"+strings.ToLower(name)+":") || strings.Contains(lower, "</"+strings.ToLower(name)+":") {
			namespaces[name] = prefix
		}
	}
	if len(rules)+len(namespaces) == 0 {
		return ""
	}
	data, _ := json.Marshal([]any{rules, namespaces})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
