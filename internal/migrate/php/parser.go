package php

import "strings"

// Node holds the kind, spelling, position and operands of a PHP expression.
type Node struct {
	Kind, Text string
	At         int
	Args       []*Node
	height     int
}

type parser struct {
	tokens   []token
	i, depth int
	err      error
}

func (p *parser) peek() token { return p.tokens[min(p.i, len(p.tokens)-1)] }
func (p *parser) next() token {
	t := p.peek()
	if p.i < len(p.tokens)-1 {
		p.i++
	}
	return t
}
func (p *parser) is(s string) bool {
	t := p.peek()
	return (t.kind == "op" || t.kind == "name") && strings.EqualFold(t.text, s)
}
func (p *parser) eat(s string) bool {
	if !p.is(s) {
		return false
	}
	p.next()
	return true
}
func (p *parser) need(s string) {
	if !p.eat(s) {
		p.fail(p.peek(), "expected "+s)
	}
}
func (p *parser) fail(t token, s string) {
	if p.err == nil {
		p.err = problem(t.at, "%s", s)
	}
}
func (p *parser) node(t token, kind string, args ...*Node) *Node {
	n := &Node{Kind: kind, Text: t.text, At: t.at, Args: args, height: 1}
	for _, a := range args {
		if a != nil {
			n.height = max(n.height, 1+a.height)
		}
	}
	if n.height > MaxDepth {
		p.fail(t, "PHP expression nesting limit exceeded")
	}
	return n
}
func parse(source string, run func(*parser) []*Node) ([]*Node, error) {
	tokens, err := scan(source)
	if err != nil {
		return nil, err
	}
	p := parser{tokens: tokens}
	nodes := run(&p)
	if p.err == nil && p.peek().kind != "eof" {
		p.fail(p.peek(), "unsupported PHP syntax near "+p.peek().text)
	}
	return nodes, p.err
}

// Expressions parses a comma-separated directive argument list.
func Expressions(source string) ([]*Node, error) {
	return parse(source, func(p *parser) []*Node { return p.list("") })
}

// Loop parses a PHP foreach header.
func Loop(source string) ([]*Node, error) {
	return parse(source, func(p *parser) []*Node {
		seq := p.expr(0)
		p.need("as")
		a := p.variable()
		if p.eat("=>") {
			return []*Node{seq, a, p.variable()}
		}
		return []*Node{seq, a}
	})
}

// For parses the three clauses of a restricted PHP for header.
func For(source string) ([]*Node, error) {
	return parse(source, func(p *parser) []*Node {
		init := p.assignment()
		p.need(";")
		cond := p.expr(0)
		p.need(";")
		step := p.assignment()
		return []*Node{init, cond, step}
	})
}

// Statements parses local assignments, echo and return. Other PHP statements
// are rejected as a unit rather than executed or partially lowered.
func Statements(source string) ([]*Node, error) {
	return parse(source, func(p *parser) []*Node {
		var nodes []*Node
		for p.peek().kind != "eof" && p.err == nil {
			if p.eat(";") {
				continue
			}
			t := p.peek()
			switch {
			case p.eat("echo"):
				nodes = append(nodes, p.node(t, "echo", p.list(";")...))
			case p.eat("return"):
				nodes = append(nodes, p.node(t, "return", p.expr(0)))
			default:
				nodes = append(nodes, p.assignment())
			}
			if p.peek().kind != "eof" {
				p.need(";")
			}
		}
		return nodes
	})
}

// Catalogue parses a translation file's single static return expression.
func Catalogue(source string) (*Node, error) {
	nodes, err := parse(source, func(p *parser) []*Node {
		if p.eat("declare") {
			p.need("(")
			p.need("strict_types")
			p.need("=")
			t := p.next()
			if t.kind != "number" || t.text != "1" {
				p.fail(t, "expected strict_types=1")
			}
			p.need(")")
			p.need(";")
		}
		p.need("return")
		n := p.expr(0)
		p.need(";")
		return []*Node{n}
	})
	if err != nil {
		return nil, err
	}
	return nodes[0], nil
}

func (p *parser) variable() *Node {
	t := p.next()
	if t.kind != "var" {
		p.fail(t, "expected a simple PHP variable")
	}
	return p.node(t, "var")
}

func (p *parser) assignment() *Node {
	before := p.peek()
	if p.eat("++") || p.eat("--") {
		return p.node(before, "assignment", p.variable())
	}
	lhs := p.variable()
	for p.is("[") {
		open := p.next()
		if p.eat("]") {
			lhs = p.node(open, "append", lhs)
			break
		}
		key := p.expr(0)
		p.need("]")
		lhs = p.node(open, "index", lhs, key)
	}
	op := p.next()
	switch op.text {
	case "++", "--":
		if lhs.Kind != "var" {
			p.fail(op, "unsupported PHP indexed increment")
			return lhs
		}
		return p.node(op, "assignment", lhs)
	case "=", "+=", "-=", "*=", "/=", ".=", "%=":
		if lhs.Kind != "var" && op.text != "=" {
			p.fail(op, "unsupported PHP compound indexed assignment")
			return lhs
		}
		return p.node(op, "assignment", lhs, p.expr(0))
	default:
		p.fail(op, "unsupported PHP statement")
		return lhs
	}
}

func (p *parser) list(end string) []*Node {
	var list []*Node
	if end != "" && p.is(end) || p.peek().kind == "eof" {
		return list
	}
	for p.err == nil {
		list = append(list, p.expr(0))
		if !p.eat(",") || end != "" && p.is(end) {
			break
		}
	}
	return list
}

var precedence = map[string]int{
	"or": 1, "xor": 2, "and": 3, "?": 4, "??": 5, "||": 6, "&&": 7, "|": 8, "^": 9, "&": 10,
	"==": 11, "!=": 11, "<>": 11, "===": 11, "!==": 11, "<=>": 11,
	"<": 12, ">": 12, "<=": 12, ">=": 12, ".": 13, "<<": 14, ">>": 14,
	"+": 15, "-": 15, "*": 16, "/": 16, "%": 16, "**": 18,
}

func (p *parser) expr(floor int) *Node {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > MaxDepth {
		p.fail(p.peek(), "PHP nesting limit exceeded")
		return p.node(p.peek(), "bad")
	}
	t := p.next()
	var n *Node
	switch t.kind {
	case "var", "number", "string", "here":
		n = p.node(t, t.kind)
	case "name":
		switch strings.ToLower(t.text) {
		case "true", "false", "null":
			n = p.node(t, "literal")
		case "array":
			p.need("(")
			n = p.array(t, ")")
		case "function", "fn":
			n = p.closure(t)
		case "new", "match", "yield", "include", "include_once", "require", "require_once", "clone", "throw", "print", "eval":
			p.fail(t, "unsupported PHP keyword "+t.text)
			n = p.node(t, "bad")
		default:
			n = p.node(t, "name")
		}
	case "op":
		switch t.text {
		case "[":
			n = p.array(t, "]")
		case "(":
			cast := strings.ToLower(p.peek().text)
			next := p.tokens[min(p.i+1, len(p.tokens)-1)]
			if p.peek().kind == "name" && next.text == ")" && strings.Contains("|int|integer|float|double|real|bool|boolean|string|array|object|unset|", "|"+cast+"|") {
				castToken := p.next()
				p.next()
				n = p.node(castToken, "cast", p.expr(17))
			} else {
				n = p.node(t, "group", p.expr(0))
				p.need(")")
			}
		case "!", "-", "+", "~":
			n = p.node(t, "unary", p.expr(17))
		default:
			p.fail(t, "unsupported PHP expression near "+t.text)
			n = p.node(t, "bad")
		}
	default:
		p.fail(t, "expected PHP expression")
		n = p.node(t, "bad")
	}
	for p.err == nil {
		op := p.peek()
		switch op.text {
		case "(":
			p.next()
			args := p.list(")")
			p.need(")")
			n = p.node(op, "call", append([]*Node{n}, args...)...)
			continue
		case "[":
			p.next()
			key := p.expr(0)
			p.need("]")
			n = p.node(op, "index", n, key)
			continue
		case "->", "?->", "::":
			p.next()
			key := p.next()
			if key.kind != "name" || !Identifier(key.text) {
				p.fail(key, "dynamic PHP member")
			}
			n = p.node(op, "member", n, p.node(key, "name"))
			continue
		}
		prec := precedence[strings.ToLower(op.text)]
		if prec == 0 || prec < floor || op.kind != "op" && op.kind != "name" {
			break
		}
		p.next()
		switch op.text {
		case "?":
			if p.eat(":") {
				n = p.node(op, "elvis", n, p.expr(prec+1))
				continue
			}
			yes := p.expr(0)
			p.need(":")
			n = p.node(op, "ternary", n, yes, p.expr(prec+1))
		case "??", "**":
			n = p.node(op, "binary", n, p.expr(prec))
		default:
			n = p.node(op, "binary", n, p.expr(prec+1))
		}
	}
	return n
}

func (p *parser) array(t token, end string) *Node {
	var entries []*Node
	for !p.is(end) && p.err == nil {
		key := p.expr(0)
		if p.eat("=>") {
			key = p.node(token{kind: "op", text: "=>", at: key.At}, "pair", key, p.expr(0))
		}
		entries = append(entries, key)
		if !p.eat(",") {
			break
		}
	}
	p.need(end)
	return p.node(t, "array", entries...)
}

func (p *parser) closure(t token) *Node {
	p.need("(")
	var params []*Node
	for !p.is(")") && p.err == nil {
		params = append(params, p.variable())
		if !p.eat(",") {
			break
		}
	}
	p.need(")")
	if strings.EqualFold(t.text, "fn") {
		p.need("=>")
		return p.node(t, "closure", append(params, p.expr(0))...)
	}
	// By-reference captures are deliberately not accepted.
	if p.eat("use") {
		p.need("(")
		for !p.is(")") && p.err == nil {
			p.variable()
			if !p.eat(",") {
				break
			}
		}
		p.need(")")
	}
	p.need("{")
	p.need("return")
	body := p.expr(0)
	p.need(";")
	p.need("}")
	return p.node(t, "closure", append(params, body)...)
}

// ExpressionMayExit reports whether an unconverted PHP expression inside an
// echo may abort rendering of subsequent markup (exit, die, throw, return, or a
// scan error that could hide one).
func ExpressionMayExit(body string) bool {
	ts, err := scanTokens(body, true)
	if err != nil {
		return true
	}
	for _, t := range ts {
		if t.kind == "name" {
			switch strings.ToLower(strings.TrimPrefix(t.text, `\`)) {
			case "return", "exit", "die", "throw", "__halt_compiler":
				return true
			}
		}
	}
	return false
}

// ControlContinues reports whether an unconverted PHP region may suppress
// subsequent view output. Only the restricted statement grammar provides a
// safe resumption point. A parse failure may hide a branch or an early exit.
func ControlContinues(body string, shortEcho bool) bool {
	if ExpressionMayExit(body) {
		return true
	}
	var err error
	if shortEcho {
		_, err = Expressions(strings.TrimSuffix(strings.TrimSpace(body), ";"))
		return err != nil
	}
	stmts, err := Statements(body)
	if err != nil {
		return true
	}
	for _, s := range stmts {
		if s.Kind == "assignment" && len(s.Args) > 0 && s.Args[0].Kind != "var" {
			return true
		}
	}
	return false
}
