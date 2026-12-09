// Package migrate lowers PHP Blade into Go-first Goblade without running PHP.
package migrate

import (
	"encoding/json"
	"fmt"
	"go/format"
	"maps"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/migrate/php"
	"github.com/bowerbird-si/goblade/internal/parser"
)

// MaxSourceBytes bounds each input file, including templates and catalogues.
const MaxSourceBytes = lexer.DefaultMaxSourceBytes

// Marker identifies an inert replacement for a construct requiring manual work.
type Marker struct {
	Kind    string `json:"kind"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Snippet string `json:"snippet"`
	Detail  string `json:"detail"`
}

// FileReport describes the conversion of one source.
type FileReport struct {
	Source    string         `json:"source"`
	Target    string         `json:"target"`
	Converted int            `json:"converted"`
	Pending   int            `json:"pending"`
	ByKind    map[string]int `json:"by_kind"`
	Markers   []Marker       `json:"markers"`
	Model     string         `json:"model,omitempty"`
}

// Result holds migrated text and Go model skeleton.
type Result struct {
	Template, Model string
	Report          FileReport
}

type migration struct {
	cfg      Config
	lines    []int
	columns  []int
	table    *lexer.Table
	model    map[string]bool
	bindings map[string]string
	handles  map[string]bool
	locals   map[string]int
	report   FileReport
	aborted  bool
}

// Template converts a single PHP Blade source and records constructs it cannot lower.
func Template(name, source string, cfg Config) (Result, error) {
	return template(name, source, cfg, modelType(name))
}

func template(name, source string, cfg Config, typeName string) (Result, error) {
	if len(source) > MaxSourceBytes {
		return Result{}, fmt.Errorf("%s: template exceeds %d bytes", name, MaxSourceBytes)
	}
	if !utf8.ValidString(source) {
		return Result{}, fmt.Errorf("%s: template is not UTF-8", name)
	}
	m := migration{cfg: cfg, table: &lexer.Table{}, model: map[string]bool{}, bindings: map[string]string{}, handles: map[string]bool{}, locals: map[string]int{},
		report: FileReport{Source: name, Target: targetName(name), ByKind: map[string]int{}, Markers: []Marker{}}}
	m.lines = []int{0}
	// Most views are ASCII. For mixed UTF-8, cache byte-to-column offsets
	// once so even many markers on a single line remain cheap.
	if len(source) != utf8.RuneCountInString(source) {
		m.columns = make([]int, len(source)+1)
		col := 1
		for i, r := range source {
			m.columns[i] = col
			if r == '\n' || r == '\r' && (i+1 == len(source) || source[i+1] != '\n') {
				col = 1
			} else {
				col++
			}
		}
		m.columns[len(source)] = col
	}
	for i := range len(source) {
		if source[i] == '\n' || source[i] == '\r' && (i+1 == len(source) || source[i+1] != '\n') {
			m.lines = append(m.lines, i+1)
		}
	}
	for old, end := range cfg.Extensions {
		if end == "" {
			m.table.RegisterDirective(old, true)
		} else {
			m.table.RegisterBlock(old, end, true)
		}
	}
	for old := range cfg.Renames.Directives {
		if _, ok := m.table.Lookup(old); !ok {
			m.table.RegisterDirective(old, true)
		}
	}
	for search := source; search != ""; {
		hit := directiveLike.FindStringSubmatchIndex(search)
		if hit == nil {
			break
		}
		name := search[hit[2]:hit[3]]
		if _, ok := m.table.Lookup(name); !ok {
			m.table.RegisterDirective(name, false)
		}
		search = search[hit[1]:]
	}
	for old := range cfg.Renames.Tags {
		m.table.RegisterTagNamespace(old, "migration")
	}
	tokens := lexer.Lex(0, source, m.table, lexer.LosslessMode, MaxSourceBytes)
	migrated := m.fragment(source, 0, tokens)
	if len(migrated) > MaxSourceBytes {
		migrated = m.marker("limit", 0, source, "converted template exceeds the Goblade source limit")
	} else {
		// Never ship fragments of a newly unbalanced construct. A PHP block
		// may span raw tags or contain unexpected closers. The report retains
		// the original view when there is no reliable structural recovery.
		emitted := &lexer.Table{}
		for open, end := range cfg.Extensions {
			openName := renamedName(cfg.Renames.Directives, open)
			if end == "" {
				emitted.RegisterDirective(openName, true)
			} else {
				emitted.RegisterBlock(openName, renamedName(cfg.Renames.Directives, end), true)
			}
		}
		for _, ns := range cfg.Renames.Tags {
			emitted.RegisterTagNamespace(ns, "migration")
		}
		_, diagnostics := parser.Parse(0, migrated, emitted, MaxSourceBytes, 0)
		if len(diagnostics) != 0 {
			migrated = m.marker("template-structure", 0, source, "manual rewrite required: "+diagnostics[0].Message)
		}
	}
	model := m.skeleton(typeName)
	if model != "" {
		m.report.Model = strings.TrimSuffix(m.report.Target, ".blade.html") + "_blade_model.go"
	}
	return Result{Template: migrated, Model: model, Report: m.report}, nil
}

var directiveLike = regexp.MustCompile(`@([A-Za-z_][A-Za-z0-9_]*)[ \t]*\(`)

func targetName(name string) string { return strings.TrimSuffix(name, ".blade.php") + ".blade.html" }
func (m *migration) marker(kind string, offset int, raw, detail string) string {
	at := sort.SearchInts(m.lines, offset+1) - 1
	col := offset - m.lines[at] + 1
	if m.columns != nil && m.columns[offset] != 0 {
		col = m.columns[offset]
	}
	m.report.ByKind[kind]++
	m.report.Pending++
	m.report.Markers = append(m.report.Markers, Marker{Kind: kind, File: m.report.Source, Line: at + 1, Column: col, Snippet: raw, Detail: detail})
	// Keep both the Ruby-like call spelling and the PHP source out of the
	// executable template. Neutralize comment terminators even inside strings.
	text := "todo(" + strconv.Quote(kind) + ", " + strconv.Quote(detail) + ")"
	return "{{-- " + strings.NewReplacer("--}}", `--\x7d\x7d`, "@", `\x40`).Replace(text) + " --}}"
}

func (m *migration) fragment(src string, base int, lexed lexer.Result) string {
	var out strings.Builder
	out.Grow(len(src))
	// Match block boundaries before doing any rewrite. An untranslatable opener
	// is dropped with its body and closer, not emitted with a dangling @end.
	ends, canonicalEnds := blockEnds(lexed.Tokens, m.table)
	type scope struct {
		end int
		pop func()
	}
	var scopes []scope
	defer func() {
		for i := len(scopes) - 1; i >= 0; i-- {
			scopes[i].pop()
		}
	}()
	diagnostic := 0
	for i := 0; i < len(lexed.Tokens); i++ {
		for len(scopes) > 0 && scopes[len(scopes)-1].end == i {
			last := scopes[len(scopes)-1]
			last.pop()
			scopes = scopes[:len(scopes)-1]
		}
		t := lexed.Tokens[i]
		raw := t.Span.Slice(src)
		start := base + t.Span.Start
		for diagnostic < len(lexed.Diagnostics) && lexed.Diagnostics[diagnostic].Span.Start < t.Span.Start {
			diagnostic++
		}
		if diagnostic < len(lexed.Diagnostics) {
			d := lexed.Diagnostics[diagnostic]
			if d.Span.Start >= t.Span.Start && d.Span.Start < t.Span.End && !(d.Message == "unclosed Blade comment") {
				// Without a reliable closing delimiter there is no safe resumption point.
				out.WriteString(src[t.Span.Start:d.Span.Start])
				out.WriteString(m.marker("blade-syntax", base+d.Span.Start, src[d.Span.Start:], d.Message))
				break
			}
		}
		var body string
		if t.Body != nil {
			body = t.Body.Slice(src)
		}
		var converted, kind string
		var err error
		var locals []*php.Node
		switch t.Kind {
		case lexer.Text, lexer.Comment, lexer.Verbatim, lexer.Escaped:
			out.WriteString(raw)
			continue
		case lexer.Echo:
			kind = "expression"
			var a expression
			a, err = m.echoBody(body, t.Name == "raw")
			if err == nil {
				converted = replaceBody(t, raw, a.code)
			}
		case lexer.Directive:
			kind = "directive"
			if end, ok := ends[i]; ok && words("foreach forelse for while")[t.Name] {
				for v := range assignedVarsInTokens(src, lexed.Tokens[i+1:end]) {
					if _, exists := m.bindings[v]; exists {
						m.bindings[v] = ""
					}
				}
			}
			converted, locals, err = m.directive(t, raw, body)
			if err == nil && len(locals) > 0 && words("foreach forelse for")[t.Name] {
				if end, ok := ends[i]; ok {
					loopVars := make(map[string]bool, len(locals))
					for _, local := range locals {
						loopVars[local.Text] = true
					}
					if t.Name == "for" {
						assigned := assignedVarsInTokens(src, lexed.Tokens[i+1:end])
						for v := range loopVars {
							if assigned[v] {
								err = fmt.Errorf("PHP @for mutates loop variable $%s inside body", v)
								break
							}
						}
					}
					if err == nil && readsVarsAfterLoop(src, lexed.Tokens, ends, end+1, len(lexed.Tokens), loopVars) {
						err = fmt.Errorf("PHP @%s loop variable escapes the loop", t.Name)
					}
				}
			}
			if canonical := canonicalEnds[i]; canonical != "" && canonical != t.Name && err == nil {
				converted = "@" + canonical + converted[1+len(t.Name):]
			}
		case lexer.PHP:
			kind = "php-block"
			converted, err = m.phpBlock(raw, body, t.StripNewline)
		case lexer.Tag:
			converted = m.tag(t, raw, start)
		default:
			out.WriteString(raw)
			continue
		}
		if m.aborted {
			out.WriteString(converted)
			if t.Span.End < len(src) {
				out.WriteString(m.marker("expression", base+t.Span.End, src[t.Span.End:], "PHP control flow or syntax makes subsequent markup uncertain; rewrite the guarded region in Go-first Blade"))
			}
			break
		}
		if err != nil {
			if ((t.Kind == lexer.PHP || t.Kind == lexer.Directive && t.Name == "php") && php.ControlContinues(body, strings.HasPrefix(raw, "<?="))) ||
				(t.Kind == lexer.Echo && php.ExpressionMayExit(body)) {
				out.WriteString(m.marker(kind, start, src[t.Span.Start:], "PHP control flow or syntax makes subsequent markup uncertain; rewrite the guarded region in Go-first Blade"))
				break
			}
			if end, ok := ends[i]; ok {
				raw = src[t.Span.Start:lexed.Tokens[end].Span.End]
				i = end
			}
			if t.Name == "elseif" {
				converted = m.marker(kind, start, raw, err.Error()) + "@elseif(false)"
			} else {
				converted = m.marker(kind, start, raw, err.Error())
			}
		} else if converted != raw {
			m.report.Converted++
		}
		if len(locals) > 0 {
			if end, ok := ends[i]; ok {
				scopes = append(scopes, scope{end, m.localScope(locals)})
			}
		}
		out.WriteString(converted)
		if out.Len() > MaxSourceBytes {
			return m.marker("limit", base, src, "converted template exceeds the Goblade source limit")
		}
	}
	return out.String()
}

func blockEnds(tokens []lexer.Token, table *lexer.Table) (map[int]int, map[int]string) {
	ends := map[int]int{}
	canonical := map[int]string{}
	type opener struct {
		i           int
		closes      []string
		conditional string
	}
	var stack []opener
	for i, t := range tokens {
		if t.Kind != lexer.Directive {
			continue
		}
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			for _, end := range top.closes {
				if end == t.Name || top.conditional != "" && words("endif endunless endisset endempty")[t.Name] {
					ends[top.i] = i
					canonical[i] = end
					stack = stack[:len(stack)-1]
					break
				}
			}
		}
		spec, _ := table.Lookup(t.Name)
		if len(spec.Ends) == 0 || t.Body == nil && t.Name == "empty" || t.Body != nil && t.Name == "php" {
			continue
		}
		if t.Body != nil && words("section slot lang")[t.Name] {
			if t.Name == "lang" {
				if body := t.Body.End - t.Body.Start; body > 0 {
					continue
				}
			}
			if t.Name == "section" || t.Name == "slot" {
				continue
			}
		}
		condition := ""
		if words("if unless isset empty")[t.Name] {
			condition = t.Name
		}
		stack = append(stack, opener{i, spec.Ends, condition})
	}
	return ends, canonical
}

func replaceBody(t lexer.Token, raw, replacement string) string {
	a, b := t.Body.Start-t.Span.Start, t.Body.End-t.Span.Start
	body := raw[a:b]
	left := len(body) - len(strings.TrimLeftFunc(body, isSpace))
	right := len(strings.TrimRightFunc(body, isSpace))
	right = max(left, right)
	return raw[:a+left] + replacement + raw[a+right:]
}
func isSpace(r rune) bool { return r == ' ' || r >= '\t' && r <= '\r' }

func (m *migration) echoBody(body string, raw bool) (expression, error) {
	nodes, err := php.Expressions(body)
	if err != nil {
		return expression{}, err
	}
	if len(nodes) != 1 {
		return expression{}, fmt.Errorf("expected one PHP echo expression")
	}
	a, err := m.echoNode(nodes[0])
	if err == nil && raw {
		if a.kind != "html" && a.kind != "attributes" {
			return expression{}, fmt.Errorf("raw PHP echo requires an explicitly trusted Go HTML value")
		}
		a.code = checkedRaw(a.code)
	}
	return a, err
}

func (m *migration) echoNode(n *php.Node) (expression, error) {
	a, e := m.expr(n)
	if e != nil {
		return a, e
	}
	if n.Kind == "var" && a.kind == "" && m.locals[n.Text] == 0 &&
		m.cfg.Types[n.Text] == "" && m.cfg.Shared[n.Text] == "" &&
		(n.Text == "attributes" || n.Text == "slot") {
		if _, shadowed := m.bindings[n.Text]; shadowed {
			a.code = echo(a)
			return a, nil
		}
		if n.Text == "attributes" {
			a.kind = "attributes"
		} else {
			a.kind = "html"
		}
		return a, nil
	}
	if n.Kind == "ternary" {
		cond, e := m.expr(n.Args[0])
		if e != nil {
			return cond, e
		}
		yes, e := m.echoNode(n.Args[1])
		if e != nil {
			return yes, e
		}
		no, e := m.echoNode(n.Args[2])
		if e != nil {
			return no, e
		}
		return code("("+truth(cond)+" ? php.blade_echo("+yes.code+") : php.blade_echo("+no.code+"))", "native"), nil
	}
	if n.Kind == "group" {
		return m.echoNode(n.Args[0])
	}
	a.code = echo(a)
	return a, nil
}

// An unregistered directive is literal text, not an extension we can lower.
// Allow only argument lists with no executable PHP.
func literalDirectiveArgs(body string) bool {
	nodes, err := php.Expressions(body)
	if err != nil {
		return false
	}
	for _, n := range nodes {
		if !literalDirectiveArg(n) {
			return false
		}
	}
	return true
}

func literalDirectiveArg(n *php.Node) bool {
	switch n.Kind {
	case "literal", "number", "string":
		_, err := static(n, false)
		return err == nil
	case "unary":
		return (n.Text == "+" || n.Text == "-") && n.Args[0].Kind == "number" && literalDirectiveArg(n.Args[0])
	case "array":
		if n.Text != "[" {
			return false
		}
		fallthrough
	case "group", "pair":
		for _, child := range n.Args {
			if !literalDirectiveArg(child) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

var conditional = words("if elseif unless while checked selected disabled readonly required bool break continue pushif elsepushif includewhen includeunless")

func (m *migration) directive(t lexer.Token, raw, body string) (string, []*php.Node, error) {
	name := t.Name
	renamed := renameDirective(m.cfg.Renames.Directives, raw)
	if t.Body == nil || words("csrf parent vitereactrefresh")[name] {
		return renamed, nil, nil
	}
	if _, builtin := (*lexer.Table)(nil).Lookup(name); !builtin {
		if _, ok := m.cfg.Extensions[name]; !ok && renamed == raw {
			if !literalDirectiveArgs(body) {
				return "", nil, fmt.Errorf("configure the custom PHP directive @%s", name)
			}
			return raw, nil, nil
		}
	}
	if name == "php" {
		s, e := m.phpBlock(raw, body, t.StripNewline)
		return s, nil, e
	}
	if name == "use" {
		return "", nil, fmt.Errorf("replace PHP imports with configured class mappings")
	}
	if name == "unset" {
		return "", nil, fmt.Errorf("PHP unset requires manual review")
	}
	original := raw
	var s string
	var locals []*php.Node
	var err error
	switch name {
	case "foreach", "forelse":
		var n []*php.Node
		n, err = php.Loop(body)
		if err == nil {
			if len(n) == 3 && n[1].Text == n[2].Text {
				return "", nil, fmt.Errorf("PHP foreach key and value alias the same variable $%s", n[1].Text)
			}
			var seq expression
			seq, err = m.expr(n[0])
			ns := []string{variable(n[1].Text)}
			if len(n) == 3 {
				ns = append(ns, variable(n[2].Text))
			}
			s = strings.Join(ns, ", ") + " in " + seq.code
			locals = n[1:]
		}
	case "for":
		var n []*php.Node
		n, err = php.For(body)
		if err == nil {
			if n[0].Text != "=" || n[0].Args[0].Kind != "var" {
				return "", nil, fmt.Errorf("unsupported PHP for initializer")
			}
			var initial, test, step string
			initial, err = m.assignment(n[0], true)
			if err == nil {
				var a expression
				a, err = m.expr(n[1])
				test = truth(a)
			}
			if err == nil {
				step, err = m.assignment(n[2], false)
			}
			if err == nil {
				s = initial + "; " + test + "; " + step
				locals = []*php.Node{n[0].Args[0]}
			}
		}
	default:
		var n []*php.Node
		n, err = php.Expressions(body)
		if err == nil {
			a := make([]string, len(n))
			for i, x := range n {
				v, e := m.expr(x)
				if e != nil {
					err = e
					break
				}
				a[i] = v.code
				if i == 0 && conditional[name] && !((name == "break" || name == "continue") && v.kind == "int") {
					a[i] = truth(v)
				}
				if (name == "isset" || name == "empty") && x.Kind == "index" {
					field, e := m.probe(x, "coalesce")
					if e != nil {
						err = e
						break
					}
					v = field
					a[i] = v.code
				}
				if i == 0 && name == "empty" {
					a[i] = truth(v)
				}
				if (name == "break" || name == "continue") && v.kind == "int" && strings.HasPrefix(v.code, "(-") {
					a[i] = "true"
				}
			}
			// @empty(expr) has PHP truth semantics, including the string "0".
			// Leave the built-in spelling for normal migration and preserve its
			// branch pairing. String truth is handled by the explicit condition.
			if name == "empty" && len(a) == 1 {
				return replaceBody(t, original, a[0]), nil, err
			}
			if len(n) >= 2 && (name == "includewhen" || name == "includeunless") && neverInclude(n[0], name) {
				return "@if(false)@endif", nil, nil
			}
			s = strings.Join(a, ", ")
		}
	}
	if err != nil {
		return "", nil, err
	}
	return renameDirective(m.cfg.Renames.Directives, replaceBody(t, original, s)), locals, nil
}

func renamedName(names map[string]string, name string) string {
	if n := names[name]; n != "" {
		return n
	}
	return name
}

func renameDirective(names map[string]string, s string) string {
	end := 1
	for end < len(s) && (asciiWord(s[end])) {
		end++
	}
	if mapped := names[s[1:end]]; mapped != "" {
		return "@" + mapped + s[end:]
	}
	return s
}
func asciiWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func (m *migration) assignment(n *php.Node, declare bool) (string, error) {
	lhsNode := n.Args[0]
	if lhsNode.Kind == "index" || lhsNode.Kind == "append" {
		if n.Text != "=" {
			return "", fmt.Errorf("unsupported PHP indexed assignment %s", n.Text)
		}
		rhs, err := m.expr(n.Args[1])
		if err != nil {
			return "", err
		}
		if lhsNode.Kind == "append" {
			target := lhsNode.Args[0]
			if target.Kind == "var" {
				if !m.handles[target.Text] {
					return "", fmt.Errorf("PHP array append requires a collection handle")
				}
				return variable(target.Text) + ".push(" + rhs.code + ")", nil
			}
			var keys []string
			cur := target
			for cur.Kind == "index" {
				k, err := m.expr(cur.Args[1])
				if err != nil {
					return "", err
				}
				keys = append(keys, k.code)
				cur = cur.Args[0]
			}
			if cur.Kind != "var" || !m.handles[cur.Text] {
				return "", fmt.Errorf("unsupported PHP append target")
			}
			for i, j := 0, len(keys)-1; i < j; i, j = i+1, j-1 {
				keys[i], keys[j] = keys[j], keys[i]
			}
			parts := append([]string{variable(cur.Text)}, keys...)
			parts = append(parts, rhs.code)
			return "php.array_append(" + strings.Join(parts, ", ") + ")", nil
		}
		var keys []string
		cur := lhsNode
		for cur.Kind == "index" {
			k, err := m.expr(cur.Args[1])
			if err != nil {
				return "", err
			}
			keys = append(keys, k.code)
			cur = cur.Args[0]
		}
		if cur.Kind != "var" || !m.handles[cur.Text] {
			return "", fmt.Errorf("unsupported PHP indexed assignment target")
		}
		for i, j := 0, len(keys)-1; i < j; i, j = i+1, j-1 {
			keys[i], keys[j] = keys[j], keys[i]
		}
		var b strings.Builder
		b.WriteString(variable(cur.Text))
		for _, k := range keys {
			b.WriteByte('[')
			b.WriteString(k)
			b.WriteByte(']')
		}
		b.WriteString(" = ")
		b.WriteString(rhs.code)
		return b.String(), nil
	}
	lhs := lhsNode.Text
	name := variable(lhs)
	op := n.Text
	if op == "++" {
		return name + " += 1", nil
	}
	if op == "--" {
		return name + " -= 1", nil
	}
	a, e := m.expr(n.Args[1])
	if e != nil {
		return "", e
	}
	if op == "=" {
		if declare {
			op = ":="
		}
		if a.kind == "nil" {
			m.bindings[lhs] = ""
		} else {
			m.bindings[lhs] = a.kind
		}
		if a.kind == "collection" || m.mayHoldHandle(n.Args[1]) {
			m.handles[lhs] = true
		} else {
			delete(m.handles, lhs)
		}
	} else if op == ".=" {
		return name + " = " + strval(m.typed(name, m.bindings[lhs], lhs)) + " + " + strval(a), nil
	}
	return name + " " + op + " " + a.code, nil
}

func (m *migration) mayHoldHandle(n *php.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind {
	case "var":
		return m.handles[n.Text]
	case "array":
		for _, entry := range n.Args {
			if m.mayHoldHandle(entry) {
				return true
			}
		}
		return false
	case "entry":
		if len(n.Args) > 1 {
			return m.mayHoldHandle(n.Args[1])
		}
		if len(n.Args) == 1 {
			return m.mayHoldHandle(n.Args[0])
		}
		return false
	case "call":
		if len(n.Args) == 0 {
			return false
		}
		fn := n.Args[0]
		if fn.Kind == "name" {
			name := strings.ToLower(strings.TrimPrefix(fn.Text, "\\"))
			switch name {
			case "collect":
				return true
			case "array_values", "array_slice", "array_filter":
				return len(n.Args) > 1 && m.mayHoldHandle(n.Args[1])
			}
		}
		if fn.Kind == "member" && len(fn.Args) == 2 {
			if fn.Text == "::" && fn.Args[0].Kind == "name" {
				cls := strings.TrimPrefix(fn.Args[0].Text, "\\")
				if cls == "Collection" || cls == "Illuminate\\Support\\Collection" {
					return true
				}
			}
			if fn.Text == "->" && strings.EqualFold(fn.Args[1].Text, "all") {
				return m.mayHoldHandle(fn.Args[0])
			}
		}
	}
	return false
}

func (m *migration) phpBlock(raw, body string, strip bool) (_ string, err error) {
	savedBindings := maps.Clone(m.bindings)
	savedHandles := maps.Clone(m.handles)
	defer func() {
		if err != nil {
			m.bindings = savedBindings
			m.handles = savedHandles
		}
	}()
	if strings.HasPrefix(raw, "<?=") {
		ns, e := php.Expressions(strings.TrimSuffix(strings.TrimSpace(body), ";"))
		if e != nil {
			return "", e
		}
		if len(ns) != 1 {
			return "", fmt.Errorf("expected one PHP short-echo expression")
		}
		s, e := m.rawPHPExpression(ns[0])
		if e != nil {
			return "", e
		}
		if strip {
			s += "@code()"
		}
		return s, nil
	}
	nodes, e := php.Statements(body)
	if e != nil {
		return "", e
	}
	var out strings.Builder
	var codeParts []string
	flush := func() {
		if len(codeParts) == 0 {
			return
		}
		out.WriteString("@code(" + strings.Join(codeParts, "; ") + ")")
		codeParts = nil
	}
	for _, n := range nodes {
		switch n.Kind {
		case "assignment":
			declare := false
			if n.Args[0].Kind == "var" {
				_, exists := m.bindings[n.Args[0].Text]
				declare = !exists
			}
			s, e := m.assignment(n, declare)
			if e != nil {
				return "", e
			}
			codeParts = append(codeParts, s)
		case "echo":
			if len(n.Args) == 0 {
				return "", fmt.Errorf("empty PHP echo")
			}
			flush()
			for _, arg := range n.Args {
				emission, e := m.rawPHPExpression(arg)
				if e != nil {
					return "", e
				}
				out.WriteString(emission)
			}
		default:
			return "", fmt.Errorf("unsupported PHP statement %s", n.Kind)
		}
	}
	if len(codeParts) == 1 && out.Len() == 0 && strip && strings.Contains(codeParts[0], " := ") {
		return "@let(" + codeParts[0] + ")", nil
	}
	// @endcode consumes the same adjacent line break as a PHP closing tag.
	flush()
	if strip && !strings.HasSuffix(out.String(), ")") {
		out.WriteString("@code()")
	}
	return out.String(), nil
}

// rawPHPExpression never turns a dynamic PHP value into trusted Go markup.
func (m *migration) rawPHPExpression(n *php.Node) (string, error) {
	v, e := m.echoNode(n)
	if e != nil {
		return "", e
	}
	if v.kind == "html" || v.kind == "attributes" {
		return "{!! " + checkedRaw(v.code) + " !!}", nil
	}
	literal, e := static(n, false)
	if e == nil {
		switch x := literal.(type) {
		case string:
			if strings.ContainsAny(x, "&<>\"'") {
				break
			}
			return "{{ " + v.code + " }}", nil
		case bool, nil, json.Number:
			return "{{ " + v.code + " }}", nil
		}
	}
	return "", fmt.Errorf("raw PHP echo requires an explicitly trusted Go HTML value")
}

func checkedRaw(expr string) string { return "php.blade_raw(" + expr + ")" }

var reserved = words("_ nil true false in func return for range if else break continue switch case default")

func variable(name string) string {
	if reserved[name] {
		return "_blade_" + name
	}
	return name
}

func (m *migration) localScope(params []*php.Node) func() {
	for _, p := range params {
		m.locals[p.Text]++
	}
	return func() {
		for _, p := range params {
			m.locals[p.Text]--
		}
	}
}
func (m *migration) use(path string) {
	key, _, _ := strings.Cut(path, ".")
	if _, ok := m.bindings[key]; ok {
		return
	}
	if m.locals[key] != 0 || m.cfg.Shared[key] != "" || words("slot attributes loop errors message component instance")[key] {
		return
	}
	m.model[path] = true
}

var fieldParts = regexp.MustCompile(`[[:alnum:]]+`)

func exported(s string) string {
	var b strings.Builder
	for _, p := range fieldParts.FindAllString(s, -1) {
		b.WriteRune(unicode.ToUpper(rune(p[0])))
		b.WriteString(p[1:])
	}
	r := b.String()
	if r == "" || r[0] >= '0' && r[0] <= '9' {
		r = "Blade" + r
	}
	return r
}
func modelType(name string) string {
	name = strings.TrimSuffix(filepath.Base(name), ".blade.php")
	return exported(name) + "BladeModel"
}

type fieldTree map[string]fieldTree

func (m *migration) skeleton(typeName string) string {
	if len(m.model) == 0 {
		return ""
	}
	fields := fieldTree{}
	for path := range m.model {
		node := fields
		for part := range strings.SplitSeq(path, ".") {
			if node[part] == nil {
				node[part] = fieldTree{}
			}
			node = node[part]
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "// Starter view model. Review inferred fields before using it.\n\npackage views\n\ntype %s struct {\n", typeName)
	m.fields(&out, fields, "", 1)
	out.WriteString("}\n")
	src, err := format.Source([]byte(out.String()))
	if err == nil {
		return string(src)
	}
	return out.String()
}

func (m *migration) fields(out *strings.Builder, children fieldTree, prefix string, depth int) {
	var names []string
	for k := range children {
		names = append(names, k)
	}
	sort.Strings(names)
	used := map[string]bool{}
	for _, n := range names {
		field := exported(n)
		for i := 2; used[field]; i++ {
			field = exported(n) + strconv.Itoa(i)
		}
		used[field] = true
		indent := strings.Repeat("\t", depth)
		alias := variable(n)
		typ := map[string]string{"int": "int64", "float": "float64", "bool": "bool", "string": "string", "list": "[]any", "map": "map[string]any"}[m.cfg.Types[prefix+n]]
		if typ != "" {
			fmt.Fprintf(out, "%s%s %s `blade:%q`\n", indent, field, typ, alias)
			continue
		}
		if len(children[n]) != 0 {
			fmt.Fprintf(out, "%s%s struct {\n", indent, field)
			m.fields(out, children[n], prefix+n+".", depth+1)
			fmt.Fprintf(out, "%s} `blade:%q`\n", indent, alias)
		} else {
			fmt.Fprintf(out, "%s%s any `blade:%q`\n", indent, field, alias)
		}
	}
}

func neverInclude(n *php.Node, name string) bool {
	lit, e := static(n, false)
	if e == nil {
		if b, ok := lit.(bool); ok {
			return b == (name == "includeunless")
		}
	}
	n = ungroup(n)
	if n.Kind != "binary" || n.Text != "==" && n.Text != "===" && n.Text != "!=" && n.Text != "!==" {
		return false
	}
	a, ok := simpleInt(n.Args[0])
	b, ok2 := simpleInt(n.Args[1])
	if !ok || !ok2 {
		return false
	}
	pass := a == b
	if strings.HasPrefix(n.Text, "!") {
		pass = !pass
	}
	return pass == (name == "includeunless")
}
func ungroup(n *php.Node) *php.Node {
	for n.Kind == "group" {
		n = n.Args[0]
	}
	return n
}
func simpleInt(n *php.Node) (int64, bool) {
	n = ungroup(n)
	if n.Kind == "number" {
		x, k, e := number(n.Text)
		if k == "int" && e == nil {
			v, e := strconv.ParseInt(x, 10, 32)
			return v, e == nil
		}
	}
	if n.Kind == "binary" && n.Text == "+" {
		a, ok := simpleInt(n.Args[0])
		b, ok2 := simpleInt(n.Args[1])
		return a + b, ok && ok2
	}
	return 0, false
}

func assignedVarsInTokens(src string, tokens []lexer.Token) map[string]bool {
	out := make(map[string]bool)
	for _, t := range tokens {
		if t.Body == nil {
			continue
		}
		body := t.Body.Slice(src)
		switch {
		case t.Kind == lexer.PHP && !strings.HasPrefix(t.Span.Slice(src), "<?="):
			if stmts, err := php.Statements(body); err == nil {
				for _, s := range stmts {
					if s.Kind == "assignment" && len(s.Args) > 0 && s.Args[0].Kind == "var" {
						out[s.Args[0].Text] = true
					}
				}
			}
		case t.Kind == lexer.Directive && t.Name == "php":
			if stmts, err := php.Statements(body); err == nil {
				for _, s := range stmts {
					if s.Kind == "assignment" && len(s.Args) > 0 && s.Args[0].Kind == "var" {
						out[s.Args[0].Text] = true
					}
				}
			}
		case t.Kind == lexer.Directive && (t.Name == "foreach" || t.Name == "forelse"):
			if n, err := php.Loop(body); err == nil {
				for _, local := range n[1:] {
					out[local.Text] = true
				}
			}
		case t.Kind == lexer.Directive && t.Name == "for":
			if n, err := php.For(body); err == nil && len(n) > 0 && len(n[0].Args) > 0 && n[0].Args[0].Kind == "var" {
				out[n[0].Args[0].Text] = true
			}
		}
	}
	return out
}

func nodeReadsVars(n *php.Node, vars map[string]bool) bool {
	if n == nil || len(vars) == 0 {
		return false
	}
	switch n.Kind {
	case "var":
		return vars[n.Text]
	case "closure":
		if len(n.Args) == 0 {
			return false
		}
		inner := maps.Clone(vars)
		for _, param := range n.Args[:len(n.Args)-1] {
			if param.Kind == "var" {
				delete(inner, param.Text)
			}
		}
		return nodeReadsVars(n.Args[len(n.Args)-1], inner)
	case "string", "here":
		if parts, err := php.DecodeString(n.Text, n.Kind == "here", true); err == nil {
			for i := 1; i < len(parts); i += 2 {
				if vars[parts[i]] {
					return true
				}
			}
		}
		return false
	}
	for _, arg := range n.Args {
		if nodeReadsVars(arg, vars) {
			return true
		}
	}
	return false
}

func readsVarsAfterLoop(src string, tokens []lexer.Token, ends map[int]int, start, stop int, vars map[string]bool) bool {
	remaining := maps.Clone(vars)
	nestedDepth := 0
	nestedEnds := map[int]bool{}
	for j := start; j < stop && len(remaining) > 0; j++ {
		if nestedEnds[j] {
			nestedDepth--
		}
		t := tokens[j]
		switch t.Kind {
		case lexer.Text, lexer.Comment, lexer.Verbatim, lexer.Escaped, lexer.Tag:
			continue
		case lexer.Echo:
			if t.Body == nil {
				continue
			}
			body := t.Body.Slice(src)
			if ns, err := php.Expressions(body); err == nil {
				for _, n := range ns {
					if nodeReadsVars(n, remaining) {
						return true
					}
				}
			}
		case lexer.PHP:
			if t.Body == nil {
				continue
			}
			body := t.Body.Slice(src)
			if strings.HasPrefix(t.Span.Slice(src), "<?=") {
				if ns, err := php.Expressions(strings.TrimSuffix(strings.TrimSpace(body), ";")); err == nil {
					for _, n := range ns {
						if nodeReadsVars(n, remaining) {
							return true
						}
					}
				}
				continue
			}
			stmts, err := php.Statements(body)
			if err != nil {
				continue
			}
			for _, s := range stmts {
				if s.Kind == "assignment" && s.Text == "=" && len(s.Args) == 2 && s.Args[0].Kind == "var" {
					if nodeReadsVars(s.Args[1], remaining) {
						return true
					}
					if nestedDepth == 0 {
						delete(remaining, s.Args[0].Text)
					}
					continue
				}
				if nodeReadsVars(s, remaining) {
					return true
				}
			}
		case lexer.Directive:
			if nestedDepth == 0 && (t.Name == "else" || t.Name == "elseif" || t.Name == "case" || t.Name == "default" || (t.Name == "empty" && t.Body == nil)) {
				// Mutually exclusive sibling branch of an enclosing block; skip to its closer.
				for j+1 < stop {
					j++
					next := tokens[j]
					if next.Kind != lexer.Directive {
						continue
					}
					if nestedEnd, ok := ends[j]; ok {
						j = nestedEnd
						continue
					}
					if words("endif endunless endisset endempty endforelse endswitch endauth endguest endenv endproduction endcan endcannot endcanany endsession endcontext enderror")[next.Name] {
						break
					}
				}
				continue
			}
			if t.Body == nil {
				if end, ok := ends[j]; ok && end < stop {
					nestedDepth++
					nestedEnds[end] = true
				}
				continue
			}
			body := t.Body.Slice(src)
			switch t.Name {
			case "php":
				stmts, err := php.Statements(body)
				if err != nil {
					continue
				}
				for _, s := range stmts {
					if s.Kind == "assignment" && s.Text == "=" && len(s.Args) == 2 && s.Args[0].Kind == "var" {
						if nodeReadsVars(s.Args[1], remaining) {
							return true
						}
						if nestedDepth == 0 {
							delete(remaining, s.Args[0].Text)
						}
						continue
					}
					if nodeReadsVars(s, remaining) {
						return true
					}
				}
			case "for":
				if n, err := php.For(body); err == nil && len(n) == 3 {
					var bound string
					if n[0].Kind == "assignment" && n[0].Text == "=" && len(n[0].Args) == 2 && n[0].Args[0].Kind == "var" {
						if nodeReadsVars(n[0].Args[1], remaining) {
							return true
						}
						bound = n[0].Args[0].Text
					} else if nodeReadsVars(n[0], remaining) {
						return true
					}
					inner := maps.Clone(remaining)
					if bound != "" {
						delete(inner, bound)
					}
					if nodeReadsVars(n[1], inner) || nodeReadsVars(n[2], inner) {
						return true
					}
					if end, ok := ends[j]; ok && end < stop {
						if readsVarsAfterLoop(src, tokens, ends, j+1, end, inner) {
							return true
						}
						j = end
					}
					if bound != "" && nestedDepth == 0 {
						delete(remaining, bound)
					}
				} else if end, ok := ends[j]; ok && end < stop {
					nestedDepth++
					nestedEnds[end] = true
				}
			case "foreach", "forelse":
				if n, err := php.Loop(body); err == nil && len(n) >= 2 {
					if nodeReadsVars(n[0], remaining) {
						return true
					}
					if end, ok := ends[j]; ok && end < stop {
						inner := maps.Clone(remaining)
						for _, local := range n[1:] {
							delete(inner, local.Text)
						}
						if readsVarsAfterLoop(src, tokens, ends, j+1, end, inner) {
							return true
						}
						j = end
					}
				} else if end, ok := ends[j]; ok && end < stop {
					nestedDepth++
					nestedEnds[end] = true
				}
			default:
				if ns, err := php.Expressions(body); err == nil {
					for _, n := range ns {
						if nodeReadsVars(n, remaining) {
							return true
						}
					}
				}
				if end, ok := ends[j]; ok && end < stop {
					nestedDepth++
					nestedEnds[end] = true
				}
			}
		}
	}
	return false
}
