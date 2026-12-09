package expr

import "github.com/bowerbird-si/goblade/internal/ast"

func (p *parser) statements(stops ...string) []*ast.Stmt {
	stopped := func() bool {
		if p.is("eof") {
			return true
		}
		for _, s := range stops {
			if p.is(s) {
				return true
			}
		}
		return false
	}
	var out []*ast.Stmt
	p.separators()
	for !stopped() {
		i := p.at
		if s := p.statement(); s != nil {
			out = append(out, s)
		}
		if !stopped() && !p.is(";") {
			p.error(p.peek(), "expected statement separator")
			for !stopped() && !p.is(";") {
				p.take()
			}
		}
		if p.at == i && !stopped() && !p.is(";") {
			p.take()
		}
		p.separators()
	}
	return out
}

func (p *parser) block() []*ast.Stmt {
	if !p.accept("{") {
		p.error(p.peek(), "expected { to open statement block")
		return nil
	}
	r := p.statements("}")
	p.expect("}")
	return r
}

func (p *parser) statement() *ast.Stmt {
	if !p.enter() {
		return nil
	}
	defer func() { p.depth-- }()
	t := p.peek()
	s := &ast.Stmt{Span: t.span, Op: t.kind}
	switch t.kind {
	case "if":
		p.take()
		p.condition(s, "{", false)
		s.Body = p.block()
		if p.accept("else") {
			if p.is("if") {
				s.Else = []*ast.Stmt{p.statement()}
			} else {
				s.Else = p.block()
			}
		}
	case "for":
		p.take()
		p.forHeader(s, "{")
		s.Body = p.block()
	case "switch":
		p.take()
		p.condition(s, "{", true)
		if p.accept("{") {
			s.Cases = p.cases()
			p.expect("}")
		} else {
			p.error(p.peek(), "expected switch body")
		}
	case "return":
		p.take()
		if !p.is(";") && !p.is("}") && !p.is("eof") {
			s.Right = p.list("}", false)
		}
	case "break", "continue":
		p.take()
	default:
		return p.simple(false, false)
	}
	s.Span = merge(t.span, p.previous())
	return s
}

func (p *parser) condition(s *ast.Stmt, end string, empty bool) {
	if empty && p.is(end) {
		return
	}
	q := p.simple(true, false)
	if p.accept(";") {
		s.Init = q
		if empty && p.is(end) {
			return
		}
		s.Test = p.expression(0, true)
		return
	}
	s.Test = p.test(q)
}
func (p *parser) test(s *ast.Stmt) *ast.Expr {
	if s == nil {
		return nil
	}
	if s.Op == "expr" && len(s.Right) == 1 {
		return s.Right[0]
	}
	p.error(p.peek(), "expected a single test expression")
	return nil
}

func (p *parser) forHeader(s *ast.Stmt, end string) {
	if p.is(end) {
		return
	}
	if p.accept("range") {
		s.Op = "range"
		s.Right = []*ast.Expr{p.expression(0, true)}
		return
	}
	var q *ast.Stmt
	if !p.is(";") {
		q = p.simple(true, true)
	}
	if q != nil && (q.Op == ":= range" || q.Op == "= range") {
		s.Op = "range"
		s.Init = q
		return
	}
	if p.is(";") && p.peek().text == ";" {
		p.take()
		s.Init = q
		if !p.is(";") {
			s.Test = p.expression(0, true)
		}
		p.expect(";")
		if !p.is(end) && !p.is("eof") {
			s.Post = p.simple(true, false)
		}
		return
	}
	s.Test = p.test(q)
}

func (p *parser) cases() []ast.Case {
	var cases []ast.Case
	seenDefault := false
	p.separators()
	for !p.is("}") && !p.is("eof") {
		t := p.take()
		c := ast.Case{Span: t.span}
		switch t.kind {
		case "case":
			c.Tests = p.list(":", false)
			if len(c.Tests) == 0 {
				p.error(p.peek(), "expected switch case value")
			}
		case "default":
			if seenDefault {
				p.error(t, "duplicate default case")
			}
			seenDefault = true
		default:
			p.error(t, "expected case or default")
			continue
		}
		p.expect(":")
		c.Body = p.statements("case", "default", "}")
		c.Span = merge(t.span, p.previous())
		cases = append(cases, c)
	}
	return cases
}

func (p *parser) simple(bareBlock, allowRange bool) *ast.Stmt {
	t := p.peek()
	operands := p.list("eof", bareBlock)
	if len(operands) == 0 {
		return nil
	}
	s := &ast.Stmt{Span: t.span, Op: "expr", Right: operands}
	switch p.peek().kind {
	case ":=", "=", "+=", "-=", "*=", "/=", "%=":
		op := p.take()
		s.Op, s.Left = op.kind, operands
		rangeAssign := p.is("range") && (s.Op == ":=" || s.Op == "=")
		if rangeAssign {
			keyword := p.take()
			if !allowRange {
				p.error(keyword, "range assignment is only valid in a for header")
			} else {
				s.Op += " range"
			}
			s.Right = []*ast.Expr{p.expression(0, bareBlock)}
		} else {
			s.Right = p.list("eof", bareBlock)
			if len(s.Right) == 0 {
				p.error(p.peek(), "expected assignment value")
			}
		}
		if op.kind != "=" && op.kind != ":=" && (len(s.Left) != 1 || len(s.Right) != 1) {
			p.error(op, "compound assignment requires one target and one value")
		}
		for _, x := range s.Left {
			assign := x.Kind == ast.Ident || x.Kind == ast.Index && x.Op != "?." || x.Kind == ast.Select && x.Op == "."
			if !assign || op.kind == ":=" && x.Kind != ast.Ident {
				p.error(lexeme{span: x.Span}, "invalid assignment target")
			}
		}
	case "++", "--":
		s.Op, s.Left, s.Right = p.take().kind, operands, nil
		x := operands[0]
		if len(operands) != 1 || x.Kind != ast.Ident && !(x.Kind == ast.Index && x.Op != "?.") && !(x.Kind == ast.Select && x.Op == ".") {
			p.error(t, "increment requires a single assignment target")
		}
	default:
		if len(operands) != 1 {
			p.error(t, "expected a single expression statement")
		}
	}
	s.Span = merge(t.span, p.previous())
	return s
}
