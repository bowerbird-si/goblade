package parser

import (
	"strings"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/span"
)

func asciiSpace(b byte) bool { return b == ' ' || b >= '\t' && b <= '\r' }

func (p *parser) attributes(raw span.Span) []ast.Attribute {
	var out []ast.Attribute
	text := raw.Slice(p.source)
	s := []byte(text)
	delims := lexer.NewEchoReader(s, lexer.TemplateMode)
	at := 0
	loc := func(i, j int) span.Span { return span.Span{File: raw.File, Start: raw.Start + i, End: raw.Start + j} }
	ws := func() {
		for at < len(s) && asciiSpace(s[at]) {
			at++
		}
	}
	for ws(); at < len(s); ws() {
		start := at
		if end := delims.BladeCommentEnd(at); end >= 0 {
			at = end
			continue
		}
		if t, ok := delims.Read(raw.File, at); ok && t.Kind == lexer.Echo {
			x := loc(t.Body.Start, t.Body.End)
			at = t.Span.End
			out = append(out, ast.Attribute{Span: loc(start, at), Raw: &x, Bound: true, Expr: p.expression(x)})
			continue
		}
		for at < len(s) && !asciiSpace(s[at]) && !strings.ContainsRune("='\"><(", rune(s[at])) {
			at++
		}
		if at == start {
			_, n := utf8.DecodeRune(s[at:])
			at += n
			p.error(loc(start, at), "expected component attribute name")
			continue
		}
		nameEnd := at
		name := text[start:at]
		a := ast.Attribute{Name: name}
		ws()
		switch strings.ToLower(name) {
		case "@class", "@style":
			if at < len(s) && s[at] == '(' {
				if end := delims.ArgumentEnd(at); end >= 0 {
					x := loc(at+1, end)
					a.Raw, a.Expr = &x, p.expression(x)
					at = end + 1
					a.Span = loc(start, at)
					out = append(out, a)
					continue
				}
			}
			p.error(loc(start, nameEnd), "expected component attribute directive arguments")
			continue
		}
		if at < len(s) && s[at] == '=' {
			at++
			ws()
			if at == len(s) {
				p.error(loc(start, at), "expected component attribute value")
				break
			}
			value := at
			if s[at] == '\'' || s[at] == '"' {
				end := delims.AttributeQuoteEnd(at)
				if end < 0 {
					p.error(loc(start, len(s)), "unclosed component attribute value")
					break
				}
				x := loc(at+1, end)
				a.Raw = &x
				a.Quoted = true
				at = end + 1
			} else {
				for at < len(s) && !asciiSpace(s[at]) {
					if t, ok := delims.Read(raw.File, at); ok {
						at = t.Span.End
					} else {
						at++
					}
				}
				x := loc(value, at)
				a.Raw = &x
			}
		} else {
			at = nameEnd
		}
		a.Span = loc(start, at)
		switch {
		case strings.HasPrefix(name, "::"):
			a.Name = name[1:]
		case strings.HasPrefix(name, ":$"):
			a.Name, a.Bound = name[2:], true
			a.Expr = p.expression(loc(start+2, nameEnd))
			if a.Raw != nil || a.Expr == nil || a.Expr.Kind != ast.Ident {
				p.error(a.Span, "invalid shorthand attribute")
			}
		case strings.HasPrefix(name, ":"):
			a.Name, a.Bound = name[1:], true
			if a.Raw == nil {
				p.error(a.Span, "bound attribute requires a value")
			} else {
				a.Expr = p.expression(*a.Raw)
			}
		}
		if !a.Bound && a.Raw != nil {
			a.Parts = p.attributeParts(*a.Raw)
		}
		out = append(out, a)
	}
	return out
}

func (p *parser) attributeParts(raw span.Span) []*ast.Node {
	if raw.Start == raw.End || !p.allowOperand(raw, p.budget()) {
		return nil
	}
	text := raw.Slice(p.source)
	s := []byte(text)
	delims := lexer.NewEchoReader(s, lexer.TemplateMode)
	var nodes []*ast.Node
	loc := func(i, j int) span.Span { return span.Span{File: raw.File, Start: raw.Start + i, End: raw.Start + j} }
	literal := func(i, j int) {
		if i != j {
			nodes = append(nodes, &ast.Node{Span: loc(i, j), Kind: ast.Text, Text: text[i:j]})
		}
	}
	start := 0
	for i := 0; i < len(text); {
		if text[i] != '@' && text[i] != '{' {
			i++
			continue
		}
		if end := delims.BladeCommentEnd(i); end >= 0 {
			literal(start, i)
			i = end
			start = i
			continue
		}
		t, ok := delims.Read(raw.File, i)
		if !ok {
			i++
			continue
		}
		literal(start, i)
		if t.Kind == lexer.Escaped {
			nodes = append(nodes, &ast.Node{Span: loc(i, t.Span.End), Kind: ast.Text, Text: t.Body.Slice(text)})
		} else {
			x := loc(t.Body.Start, t.Body.End)
			nodes = append(nodes, &ast.Node{Span: loc(i, t.Span.End), Kind: ast.Echo, Name: t.Name, Raw: &x, Args: []*ast.Expr{p.expressionAt(x, p.budget()-1)}})
		}
		i = t.Span.End
		start = i
	}
	literal(start, len(text))
	return nodes
}
