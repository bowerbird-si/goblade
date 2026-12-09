// Package expr parses Goblade's Go-first expressions and statements without evaluating them.
package expr

import (
	"sort"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/span"
)

// DefaultMaxDepth is the default syntax nesting budget.
const DefaultMaxDepth = 256

// Parse returns a partial expression and ordered diagnostics for a source region.
func Parse(source string, region span.Span, maxDepth int) (*ast.Expr, []ast.Diagnostic) {
	x, _, ds := ParseWithLimits(source, region, maxDepth, 0)
	return x, ds
}

// ParseWithLimits parses an expression with an optional inner-token ceiling.
func ParseWithLimits(source string, region span.Span, maxDepth, maxTokens int) (*ast.Expr, int, []ast.Diagnostic) {
	p, consumed := newParserBounded(source, region, maxDepth, maxTokens)
	if p.limited {
		return nil, consumed, p.diagnostics()
	}
	x := p.expression(0, false)
	p.separators()
	if !p.is("eof") {
		p.error(p.peek(), "unexpected token after expression")
	}
	x = p.trimExpr(x, p.maxDepth)
	return x, consumed, p.diagnostics()
}

// ParseList parses comma-separated expression operands from a directive.
func ParseList(source string, region span.Span, maxDepth int) ([]*ast.Expr, []ast.Diagnostic) {
	xs, _, ds := ParseListWithLimits(source, region, maxDepth, 0)
	return xs, ds
}

// ParseListWithLimits parses comma-separated operands with an optional inner-token ceiling.
func ParseListWithLimits(source string, region span.Span, maxDepth, maxTokens int) ([]*ast.Expr, int, []ast.Diagnostic) {
	p, consumed := newParserBounded(source, region, maxDepth, maxTokens)
	if p.limited {
		return nil, consumed, p.diagnostics()
	}
	x := p.list("eof", false)
	p.separators()
	if !p.is("eof") {
		p.error(p.peek(), "expected comma between operands")
	}
	p.trimExprs(x, p.maxDepth)
	return x, consumed, p.diagnostics()
}

// ParseLabeledList parses top-level optional labels without changing evaluation order.
func ParseLabeledList(source string, region span.Span, maxDepth int) (xs []*ast.Expr, labels []string, spans []span.Span, ds []ast.Diagnostic) {
	p := newParser(source, region, maxDepth)
	p.separators()
	for !p.is("eof") {
		at := p.peek().span
		label := ""
		if p.is("ident") && p.at+1 < len(p.ts) && p.ts[p.at+1].kind == ":" {
			label = p.take().text
			p.take()
		}
		x := p.expression(0, false)
		if x != nil {
			at.End = x.Span.End
		}
		xs, labels, spans = append(xs, x), append(labels, label), append(spans, at)
		p.separators()
		if !p.accept(",") {
			break
		}
		p.separators()
	}
	if !p.is("eof") {
		p.error(p.peek(), "expected comma between operands")
	}
	p.trimExprs(xs, p.maxDepth)
	return xs, labels, spans, p.diagnostics()
}

// ParseStatements parses a Go-first statement region, retaining valid statements after failures.
func ParseStatements(source string, region span.Span, maxDepth int) ([]*ast.Stmt, []ast.Diagnostic) {
	p := newParser(source, region, maxDepth)
	x := p.statements("eof")
	p.trimStmts(x, p.maxDepth)
	return x, p.diagnostics()
}

// ParseForHeader parses a Blade @for header without braces.
func ParseForHeader(source string, region span.Span, maxDepth int) (*ast.Stmt, []ast.Diagnostic) {
	p := newParser(source, region, maxDepth)
	x := &ast.Stmt{Op: "for", Span: region}
	p.depth++ // Charge the synthetic for statement as well as its operands.
	p.forHeader(x, "eof")
	p.depth--
	p.separators()
	if !p.is("eof") {
		p.error(p.peek(), "unexpected token after @for header")
	}
	x = p.trimStmt(x, p.maxDepth)
	return x, p.diagnostics()
}

// ParseIteration parses "value in sequence" or "key, value in sequence".
func ParseIteration(source string, region span.Span, maxDepth int) ([]string, *ast.Expr, []ast.Diagnostic) {
	names, x, _, ds := ParseIterationWithLimits(source, region, maxDepth, 0)
	return names, x, ds
}

// ParseIterationWithLimits parses a loop header with an optional inner-token ceiling.
func ParseIterationWithLimits(source string, region span.Span, maxDepth, maxTokens int) ([]string, *ast.Expr, int, []ast.Diagnostic) {
	p, consumed := newParserBounded(source, region, maxDepth, maxTokens)
	if p.limited {
		return nil, nil, consumed, p.diagnostics()
	}
	var names []string
	if t := p.expect("ident"); t.kind == "ident" {
		names = append(names, t.text)
	}
	if p.accept(",") {
		if t := p.expect("ident"); t.kind == "ident" {
			names = append(names, t.text)
		}
	}
	if t := p.peek(); t.kind == "ident" && t.text == "in" {
		p.take()
	} else {
		p.error(t, "expected 'in' after loop bindings")
	}
	x := p.expression(0, false)
	p.separators()
	if !p.is("eof") {
		p.error(p.peek(), "unexpected token after iterable")
	}
	x = p.trimExpr(x, p.maxDepth)
	return names, x, consumed, p.diagnostics()
}

type parser struct {
	ts                  []lexeme
	at, depth, maxDepth int
	ds                  []ast.Diagnostic
	limited             bool
}

func newParser(source string, region span.Span, maxDepth int) *parser {
	p, _ := newParserBounded(source, region, maxDepth, 0)
	return p
}

func newParserBounded(source string, region span.Span, maxDepth, maxTokens int) (*parser, int) {
	ts, consumed, ds := tokenizeBounded(source, region, maxTokens)
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}
	limited := false
	for _, d := range ds {
		if d.Limit {
			limited = true
			break
		}
	}
	return &parser{ts: ts, ds: ds, maxDepth: maxDepth, limited: limited}, consumed
}
func (p *parser) peek() lexeme        { return p.ts[p.at] }
func (p *parser) is(kind string) bool { return p.peek().kind == kind }
func (p *parser) take() lexeme {
	t := p.peek()
	if t.kind != "eof" {
		p.at++
	}
	return t
}
func (p *parser) accept(kind string) bool {
	if !p.is(kind) {
		return false
	}
	p.take()
	return true
}
func (p *parser) expect(kind string) lexeme {
	if p.is(kind) {
		return p.take()
	}
	t := p.peek()
	p.error(t, "expected "+kind)
	return lexeme{span: span.Span{File: t.span.File, Start: t.span.Start, End: t.span.Start}}
}
func (p *parser) error(t lexeme, msg string) {
	if !p.limited {
		d := ast.Diagnostic{Span: t.span, Message: msg}
		switch t.kind {
		case "php-var":
			d.Message, d.Help = "PHP variable syntax is not supported", "use "+t.text[1:]+" without the $ prefix"
		case "->":
			d.Message, d.Help = "PHP member access is not supported", "use .Field or .Method() for member access"
		case "::":
			d.Message, d.Help = "PHP scope resolution is not supported", "use a registered Go helper or .Member on a value"
		case "=>":
			d.Message, d.Help = "unexpected => outside an arrow closure", "use key: value in a map or func(x) => expr for a closure"
		}
		p.ds = append(p.ds, d)
	}
}
func (p *parser) enter() bool {
	if p.depth >= p.maxDepth {
		p.limit()
		return false
	}
	p.depth++
	return true
}
func (p *parser) limit() {
	p.depthDiagnostic(p.peek().span)
	// Consume the rest of the operand region without recursing.
	p.at = len(p.ts) - 1
}

func (p *parser) depthDiagnostic(s span.Span) {
	if !p.limited {
		p.ds = append(p.ds, ast.Diagnostic{Span: s, Message: "expression or statement nesting limit exceeded", Limit: true})
		p.limited = true
	}
}
func (p *parser) diagnostics() []ast.Diagnostic {
	sort.SliceStable(p.ds, func(i, j int) bool { return p.ds[i].Span.Start < p.ds[j].Span.Start })
	return p.ds
}
func (p *parser) separators() {
	for p.accept(";") {
	}
}
func (p *parser) previous() span.Span {
	if p.at == 0 {
		return p.peek().span
	}
	return p.ts[p.at-1].span
}
func merge(first, last span.Span) span.Span { first.End = max(first.End, last.End); return first }

func precedence(op string) int {
	switch op {
	case "?":
		return 1
	case "??":
		return 2
	case "||":
		return 3
	case "&&":
		return 4
	case "==", "!=", "<", "<=", ">", ">=":
		return 5
	case "..":
		return 6
	case "+", "-":
		return 7
	case "*", "/", "%":
		return 8
	default:
		return -1
	}
}

func (p *parser) expression(minimum int, bareBlock bool) *ast.Expr {
	if !p.enter() {
		return nil
	}
	defer func() { p.depth-- }()
	x := p.prefix(bareBlock)
	if x == nil {
		return nil
	}
	for steps := 0; ; steps++ {
		t := p.peek()
		postfix := t.kind == "." || t.kind == "?." || t.kind == "(" || t.kind == "["
		if !postfix && precedence(t.kind) < minimum {
			break
		}
		if steps >= p.maxDepth-p.depth {
			p.limit()
			break
		}
		if postfix {
			x = p.postfix(x)
			continue
		}
		p.take()
		if t.kind == "?" {
			var yes *ast.Expr
			if !p.is(":") {
				yes = p.expression(0, bareBlock)
			}
			p.expect(":")
			no := p.expression(1, bareBlock)
			x = &ast.Expr{Span: merge(x.Span, p.previous()), Kind: ast.Ternary, Op: "?:", X: x, Y: yes, Z: no}
			continue
		}
		level := precedence(t.kind)
		if (level == 5 || t.kind == "..") && x.Kind == ast.Binary && precedence(x.Op) == level {
			p.error(t, "operator cannot be chained without parentheses")
		}
		rhs := level + 1
		if t.kind == "??" {
			rhs = level
		}
		y := p.expression(rhs, bareBlock)
		x = &ast.Expr{Span: merge(x.Span, p.previous()), Kind: ast.Binary, Op: t.kind, X: x, Y: y}
	}
	return x
}

func (p *parser) prefix(bareBlock bool) *ast.Expr {
	t := p.peek()
	e := &ast.Expr{Span: t.span}
	switch t.kind {
	case "ident", "literal", "range":
		p.take()
		e.Kind = ast.Ident
		if t.kind == "literal" {
			e.Kind = ast.Literal
		}
		e.Value = t.text
	case "+", "-", "!":
		p.take()
		e.Kind, e.Op, e.X = ast.Unary, t.kind, p.expression(9, bareBlock)
	case "(":
		p.take()
		e.Kind, e.X = ast.Group, p.expression(0, false)
		p.expect(")")
	case "[":
		p.take()
		e.Kind, e.Args = ast.List, p.list("]", false)
		p.expect("]")
	case "{":
		if bareBlock {
			p.error(t, "expected expression before block")
			return nil
		}
		p.take()
		e.Kind, e.Entries = ast.Map, p.entries()
		p.expect("}")
	case "func":
		p.take()
		e.Kind = ast.Closure
		p.expect("(")
		for !p.is(")") && !p.is("eof") {
			name := p.expect("ident")
			if name.kind != "ident" {
				break
			}
			e.Params = append(e.Params, name.text)
			if !p.accept(",") {
				break
			}
		}
		p.expect(")")
		if p.accept("=>") {
			e.X = p.expression(0, bareBlock)
		} else {
			e.Body = p.block()
		}
	default:
		p.error(t, "expected expression")
		return nil
	}
	e.Span = merge(t.span, p.previous())
	return e
}

func (p *parser) postfix(x *ast.Expr) *ast.Expr {
	t := p.take()
	e := &ast.Expr{X: x, Op: t.kind}
	switch t.kind {
	case ".", "?.":
		if t.kind == "?." && p.accept("[") {
			e.Kind = ast.Index
			if !p.is(":") {
				e.Y = p.expression(0, false)
			}
			if p.accept(":") {
				e.Kind = ast.Slice
				if !p.is("]") {
					e.Z = p.expression(0, false)
				}
			}
			p.expect("]")
			break
		}
		e.Kind = ast.Select
		if p.is("range") {
			e.Value = p.take().text
		} else {
			e.Value = p.expect("ident").text
		}
	case "(":
		e.Kind, e.Args = ast.Call, p.list(")", false)
		p.expect(")")
	case "[":
		e.Kind = ast.Index
		if !p.is(":") {
			e.Y = p.expression(0, false)
		}
		if p.accept(":") {
			e.Kind = ast.Slice
			if !p.is("]") {
				e.Z = p.expression(0, false)
			}
		}
		p.expect("]")
	}
	e.Span = merge(x.Span, p.previous())
	return e
}

func (p *parser) list(end string, bareBlock bool) []*ast.Expr {
	var items []*ast.Expr
	for !p.is(end) && !p.is("eof") && !p.is(";") {
		x := p.expression(0, bareBlock)
		if x == nil {
			break
		}
		items = append(items, x)
		if !p.accept(",") {
			break
		}
	}
	return items
}

func (p *parser) entries() []ast.Entry {
	var entries []ast.Entry
	for !p.is("}") && !p.is("eof") {
		head := p.peek()
		e := ast.Entry{}
		switch {
		case p.accept("["):
			e.Computed, e.Key = true, p.expression(0, false)
			p.expect("]")
			p.expect(":")
			e.Value = p.expression(0, false)
		case p.accept("literal"):
			if head.text[0] != '\'' && head.text[0] != '"' && head.text[0] != '`' {
				p.error(head, "map key must be a string or computed key")
			}
			e.Key = &ast.Expr{Span: head.span, Kind: ast.Literal, Value: head.text}
			p.expect(":")
			e.Value = p.expression(0, false)
		case p.accept("ident"):
			e.Key = &ast.Expr{Span: head.span, Kind: ast.Ident, Value: head.text}
			if p.accept(":") {
				e.Value = p.expression(0, false)
			} else {
				e.Shorthand, e.Value = true, e.Key
			}
		default:
			p.error(head, "expected map entry")
			return entries
		}
		e.Span = merge(head.span, p.previous())
		entries = append(entries, e)
		if !p.accept(",") {
			break
		}
	}
	return entries
}
