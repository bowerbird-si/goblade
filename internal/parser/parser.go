// Package parser builds a partial Blade tree and reports ordered source diagnostics.
package parser

import (
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/expr"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/span"
)

// Parse lexes and parses a Go-first template. Nonpositive limits use the defaults.
func Parse(file span.FileID, source string, table *lexer.Table, maxSourceBytes, maxDepth int) (*ast.Template, []ast.Diagnostic) {
	if maxDepth <= 0 {
		maxDepth = expr.DefaultMaxDepth
	}
	stripped, cmap, stripDs := lexer.StripComments(file, source, lexer.TemplateMode, maxSourceBytes)
	if len(stripDs) > 0 && stripDs[0].Limit {
		return &ast.Template{Span: span.Span{File: file, End: len(source)}}, stripDs
	}
	input := lexer.Lex(file, stripped, table, lexer.TemplateMode, maxSourceBytes)
	tree := &ast.Template{Span: span.Span{File: file, End: len(source)}}
	p := parser{source: stripped, table: table, maxDepth: maxDepth, ds: input.Diagnostics}
	p.stack = []frame{{body: &tree.Nodes}}
	skipNewline, skipLF := false, false
	for _, t := range input.Tokens {
		if t.Kind != lexer.Comment {
			consumedCR := false
			if t.Kind == lexer.Text {
				text := t.Span.Slice(stripped)
				if skipNewline {
					if nl := lexer.NewlineLen(text); nl > 0 {
						t.Span.Start += nl
						if p.lastClosedComponent != nil {
							p.lastClosedComponent.ClosingNewline = text[:nl]
						}
					}
					consumedCR = text == "\r"
				} else if skipLF && strings.HasPrefix(text, "\n") {
					t.Span.Start++
					if p.lastClosedComponent != nil {
						p.lastClosedComponent.ClosingNewline += "\n"
					}
				}
			}
			if !consumedCR {
				p.lastClosedComponent = nil
			}
			skipNewline, skipLF = t.StripNewline, consumedCR
		}
		p.token(t)
	}
	for len(p.stack) > 1 {
		p.missing(p.pop(), len(stripped))
	}
	if cmap != nil {
		remapNodes(tree.Nodes, cmap.Remap)
		for i := range p.ds {
			p.ds[i].Span = cmap.Remap(p.ds[i].Span)
		}
	}
	if len(stripDs) > 0 {
		// Drop any duplicate unclosed-comment diagnostic already reported on the original source.
		filtered := p.ds[:0]
		for _, d := range p.ds {
			if d.Message == "unclosed Blade comment" {
				continue
			}
			filtered = append(filtered, d)
		}
		p.ds = append(filtered, stripDs...)
	}
	sort.SliceStable(p.ds, func(i, j int) bool { return p.ds[i].Span.Start < p.ds[j].Span.Start })
	return tree, p.ds
}

func remapSpanPtr(s *span.Span, fn func(span.Span) span.Span) {
	if s != nil {
		*s = fn(*s)
	}
}

func remapNodes(nodes []*ast.Node, fn func(span.Span) span.Span) {
	for _, n := range nodes {
		if n == nil {
			continue
		}
		n.Span = fn(n.Span)
		n.Open = fn(n.Open)
		remapSpanPtr(n.Raw, fn)
		for i := range n.ArgSpans {
			n.ArgSpans[i] = fn(n.ArgSpans[i])
		}
		for _, e := range n.Args {
			remapExpr(e, fn)
		}
		for _, st := range n.Steps {
			remapStmt(st, fn)
		}
		for i := range n.Attributes {
			a := &n.Attributes[i]
			a.Span = fn(a.Span)
			remapSpanPtr(a.Raw, fn)
			remapExpr(a.Expr, fn)
			remapNodes(a.Parts, fn)
		}
		remapNodes(n.Body, fn)
		for i := range n.Branches {
			b := &n.Branches[i]
			b.Span = fn(b.Span)
			remapSpanPtr(b.Raw, fn)
			for _, e := range b.Args {
				remapExpr(e, fn)
			}
			remapNodes(b.Body, fn)
		}
	}
}

func remapExpr(e *ast.Expr, fn func(span.Span) span.Span) {
	if e == nil {
		return
	}
	e.Span = fn(e.Span)
	remapExpr(e.X, fn)
	remapExpr(e.Y, fn)
	remapExpr(e.Z, fn)
	for _, a := range e.Args {
		remapExpr(a, fn)
	}
	for i := range e.Entries {
		e.Entries[i].Span = fn(e.Entries[i].Span)
		remapExpr(e.Entries[i].Key, fn)
		if !e.Entries[i].Shorthand && e.Entries[i].Value != e.Entries[i].Key {
			remapExpr(e.Entries[i].Value, fn)
		}
	}
	for _, s := range e.Body {
		remapStmt(s, fn)
	}
}

func remapStmt(st *ast.Stmt, fn func(span.Span) span.Span) {
	if st == nil {
		return
	}
	st.Span = fn(st.Span)
	for _, e := range st.Left {
		remapExpr(e, fn)
	}
	for _, e := range st.Right {
		remapExpr(e, fn)
	}
	remapStmt(st.Init, fn)
	remapExpr(st.Test, fn)
	remapStmt(st.Post, fn)
	for _, s := range st.Body {
		remapStmt(s, fn)
	}
	for _, s := range st.Else {
		remapStmt(s, fn)
	}
	for i := range st.Cases {
		st.Cases[i].Span = fn(st.Cases[i].Span)
		for _, t := range st.Cases[i].Tests {
			remapExpr(t, fn)
		}
		for _, s := range st.Cases[i].Body {
			remapStmt(s, fn)
		}
	}
}

type frame struct {
	node           *ast.Node
	body           *[]*ast.Node
	spec           lexer.DirectiveSpec
	tagKey         string
	switchPrefix   bool
	terminalBranch bool
	depthReported  bool
}

type parser struct {
	source              string
	table               *lexer.Table
	maxDepth            int
	stack               []frame
	discardDepth        int
	lastClosedComponent *ast.Node
	ds                  []ast.Diagnostic
}

func (p *parser) error(s span.Span, message string) {
	p.ds = append(p.ds, ast.Diagnostic{Span: s, Message: message})
}
func (p *parser) top() *frame { return &p.stack[len(p.stack)-1] }
func (p *parser) append(n *ast.Node) {
	dst := p.top().body
	*dst = append(*dst, n)
}
func (p *parser) pop() frame {
	i := len(p.stack) - 1
	f := p.stack[i]
	p.stack = p.stack[:i]
	return f
}
func (p *parser) missing(f frame, at int) {
	want := "</" + f.tagKey + ">"
	if len(f.spec.Ends) > 0 {
		want = "@" + strings.Join(f.spec.Ends, " or @")
	}
	p.ds = append(p.ds, ast.Diagnostic{Span: span.Span{File: f.node.Span.File, Start: at, End: at}, Message: "expected " + want, Help: "close the block opened here: " + f.node.Name})
}
func (p *parser) push(f frame) {
	f.body = &f.node.Body
	p.stack = append(p.stack, f)
}
func (p *parser) slotSpace(at span.Span) {
	if p.budget() < 0 {
		return
	}
	at.End = at.Start
	p.append(&ast.Node{Span: at, Kind: ast.Text, Text: " ", Synthetic: true})
}

func (p *parser) markers(t lexer.Token) (i int, branch bool) {
	for i = len(p.stack) - 1; i > 0; i-- {
		f := p.stack[i]
		if t.Kind == lexer.Tag && t.Closing && (f.tagKey == t.TagKey ||
			t.TagKey == "x:slot" && strings.HasPrefix(f.tagKey, "x:slot:")) {
			return i, false
		}
		if t.Kind != lexer.Directive {
			continue
		}
		if slices.Contains(f.spec.Ends, t.Name) {
			return i, false
		}
		if slices.Contains(f.spec.Branches, t.Name) && (t.Name != "empty" || t.Body == nil) {
			return i, true
		}
	}
	return 0, false
}

func (p *parser) token(t lexer.Token) {
	spec, _ := p.table.Lookup(t.Name)
	opens := t.Kind == lexer.Tag && !t.Closing && !t.SelfClosing ||
		t.Kind == lexer.Directive && p.directiveOpens(t, spec)
	if p.discardDepth > 0 {
		switch {
		case t.Closing || t.Kind == lexer.Directive && spec.End && !opens:
			p.discardDepth--
		case opens && !p.isInline(t):
			p.discardDepth++
		}
		return
	}
	if t.Kind == lexer.Tag && t.Closing || t.Kind == lexer.Directive && spec.Closer {
		if i, branch := p.markers(t); i > 0 {
			for len(p.stack)-1 > i {
				p.missing(p.pop(), t.Span.Start)
			}
			if branch {
				p.branch(t)
			} else {
				p.close(t)
			}
			return
		}
		if !opens {
			p.error(t.Span, "unexpected closing or branch marker "+t.Span.Slice(p.source))
			return
		}
	}
	if p.top().switchPrefix {
		if t.Kind == lexer.Text {
			p.checkSwitchPrefix(t.Span)
		}
		return
	}
	if p.budget() < 0 {
		if t.Kind == lexer.Text && t.Span.Start == t.Span.End {
			return
		}
		if !p.top().depthReported {
			p.ds = append(p.ds, ast.Diagnostic{Span: t.Span, Message: "template nesting limit exceeded", Limit: true})
			p.top().depthReported = true
		}
		if opens && !p.isInline(t) {
			p.discardDepth = 1
		}
		return
	}
	n := &ast.Node{Span: t.Span, Open: t.Span, TagKey: t.TagKey, Name: t.Name, Raw: t.Body, SelfClosing: t.SelfClosing}
	switch t.Kind {
	case lexer.Text:
		if t.Span.Start >= t.Span.End {
			return
		}
		n.Kind, n.Text = ast.Text, t.Span.Slice(p.source)
	case lexer.Comment:
		n.Kind = ast.Comment
	case lexer.Verbatim, lexer.Escaped:
		n.Kind, n.Text = ast.Text, t.Body.Slice(p.source)
	case lexer.Echo:
		n.Kind = ast.Echo
		n.Args = []*ast.Expr{p.expression(*t.Body)}
	case lexer.PHP:
		n.Kind = ast.PHP
		p.error(t.Span, "PHP is migration-only; use @code for Go-first statements")
	case lexer.Code:
		n.Kind = ast.Code
		n.Steps = p.statements(*t.Body)
	case lexer.Tag:
		n.Kind = ast.Component
		if t.IsSlot() {
			n.Kind = ast.Slot
			n.Name = strings.TrimPrefix(t.Name, "slot:")
			if t.Name == "slot" {
				n.Name = ""
			}
			p.slotSpace(t.Span)
		}
		if n.Name != "" && !lexer.ValidViewName(n.Name) {
			p.error(t.Span, "invalid component or slot name")
		}
		n.Attributes = p.attributes(*t.Body)
	case lexer.Directive:
		n.Kind = ast.Directive
		p.directive(n)
		if inlineArgs(t.Name, n.Args) || p.budget() == 0 && p.isInline(t) {
			opens = false
		}
	}
	p.append(n)
	if opens {
		f := frame{node: n, spec: spec, switchPrefix: t.Kind == lexer.Directive && t.Name == "switch"}
		if t.Kind == lexer.Tag {
			f.tagKey = t.TagKey
			f.spec = lexer.DirectiveSpec{}
		}
		p.push(f)
		if n.Kind == ast.Slot {
			s := t.Span
			s.Start = s.End
			p.slotSpace(s)
		}
	} else if n.Kind == ast.Slot {
		s := t.Span
		s.Start = s.End
		p.slotSpace(s)
	}
}

func (p *parser) isInline(t lexer.Token) bool {
	if t.Kind != lexer.Directive || t.Body == nil {
		return false
	}
	switch t.Name {
	case "section", "push", "prepend", "slot":
		// At the depth boundary, diagnose only kept nodes. The discarded structure
		// needs the arity to distinguish an inline directive from a nested block.
		args, _ := expr.ParseList(p.source, *t.Body, p.maxDepth)
		return inlineArgs(t.Name, args)
	default:
		return false
	}
}

func inlineArgs(name string, args []*ast.Expr) bool {
	if len(args) < 2 {
		return false
	}
	switch name {
	case "section", "push", "prepend":
		return true
	case "slot":
		s := args[1]
		return len(args) == 2 || s == nil || s.Kind != ast.Literal || s.Value != "nil"
	default:
		return false
	}
}

func (p *parser) directiveOpens(t lexer.Token, spec lexer.DirectiveSpec) bool {
	if len(spec.Ends) == 0 {
		return false
	}
	switch t.Name {
	case "empty":
		return t.Body != nil
	case "php", "verbatim", "code":
		return false
	case "lang":
		// Like Blade's leading array argument, a leading Go-first map
		// or list literal supplies replacements for a captured body.
		if t.Body == nil {
			return true
		}
		raw := strings.TrimSpace(t.Body.Slice(p.source))
		return strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[")
	default:
		return true
	}
}

func (p *parser) directive(n *ast.Node) {
	if n.Name == "php" {
		n.Kind = ast.PHP
		p.error(n.Span, "PHP is migration-only; use @code for Go-first statements")
		return
	}
	if n.Raw != nil {
		switch n.Name {
		case "for":
			if p.allowOperand(*n.Raw, p.budget()) {
				s, ds := expr.ParseForHeader(p.source, *n.Raw, p.budget())
				n.Steps = []*ast.Stmt{s}
				p.ds = append(p.ds, ds...)
			}
		case "foreach", "forelse":
			if p.allowOperand(*n.Raw, p.budget()) {
				names, x, ds := expr.ParseIteration(p.source, *n.Raw, p.budget())
				n.Bindings = names
				n.Args = []*ast.Expr{x}
				p.ds = append(p.ds, ds...)
			}
		case "let", "code":
			n.Kind = ast.Code
			n.Steps = p.statements(*n.Raw)
		case "parent", "csrf", "vitereactrefresh":
			// W10 accepts and removes an unused parenthesized expression.
		default:
			spec, _ := p.table.Lookup(n.Name)
			if (spec.Labeled || n.Name == "region") && p.allowOperand(*n.Raw, p.budget()) {
				var ds []ast.Diagnostic
				n.Args, n.Labels, n.ArgSpans, ds = expr.ParseLabeledList(p.source, *n.Raw, p.budget())
				p.ds = append(p.ds, ds...)
			} else if !spec.Labeled && n.Name != "region" {
				n.Args = p.operands(n.Raw, p.budget())
			}
		}
	}
	if n.Name == "for" || n.Name == "foreach" || n.Name == "forelse" || n.Name == "let" || n.Name == "code" {
		if n.Raw == nil {
			p.error(n.Span, "expected arguments for @"+n.Name)
		}
		return
	}
	switch n.Name {
	case "if", "unless", "isset", "empty", "while", "switch", "section", "slot", "component", "componentfirst",
		"include", "includeif", "includeunless", "includewhen", "includefirst", "includeisolated",
		"extends", "extendsfirst", "hassection", "sectionmissing", "hasstack", "each", "yield", "stack",
		"push", "prepend", "pushif", "pushonce", "prependonce", "fragment",
		"class", "style", "checked", "selected", "disabled", "readonly", "required", "bool", "method", "json", "js",
		"props", "aware", "error", "env", "session", "context", "can", "cannot", "canany", "unset", "use", "inject",
		"choice", "vite":
		if len(n.Args) == 0 && (n.Raw == nil || p.budget() > 0) {
			p.error(n.Span, "expected arguments for @"+n.Name)
		}
	}
}

// The synthetic template root is free, but the node that owns these operands
// and every enclosing Blade node consume a level of the same AST budget.
func (p *parser) budget() int { return p.maxDepth - len(p.stack) }

func (p *parser) allowOperand(raw span.Span, budget int) bool {
	if budget > 0 {
		return true
	}
	if !p.top().depthReported {
		p.ds = append(p.ds, ast.Diagnostic{Span: raw, Message: "template operand nesting limit exceeded", Limit: true})
		p.top().depthReported = true
	}
	return false
}

func (p *parser) expression(raw span.Span) *ast.Expr {
	return p.expressionAt(raw, p.budget())
}

func (p *parser) expressionAt(raw span.Span, budget int) *ast.Expr {
	if !p.allowOperand(raw, budget) {
		return nil
	}
	e, ds := expr.Parse(p.source, raw, budget)
	p.ds = append(p.ds, ds...)
	return e
}

func (p *parser) operands(raw *span.Span, budget int) []*ast.Expr {
	if raw == nil || !p.allowOperand(*raw, budget) {
		return nil
	}
	xs, ds := expr.ParseList(p.source, *raw, budget)
	p.ds = append(p.ds, ds...)
	return xs
}

func (p *parser) statements(raw span.Span) []*ast.Stmt {
	if !p.allowOperand(raw, p.budget()) {
		return nil
	}
	xs, ds := expr.ParseStatements(p.source, raw, p.budget())
	p.ds = append(p.ds, ds...)
	return xs
}

func (p *parser) branch(t lexer.Token) {
	f := p.top()
	if f.terminalBranch && f.node.Name != "switch" {
		p.error(t.Span, "branch follows a terminal branch")
	}
	switch t.Name {
	case "else", "empty", "elsepush":
		f.terminalBranch = true
	case "default":
		if f.terminalBranch {
			p.error(t.Span, "duplicate @default")
		}
		f.terminalBranch = true
	}
	f.switchPrefix = false
	b := ast.Branch{Span: t.Span, Name: t.Name, Raw: t.Body}
	switch t.Name {
	case "else", "empty", "default": // W10 removes unused arguments.
	default:
		b.Args = p.operands(t.Body, p.budget()+1)
	}
	if (t.Name == "case" || t.Name == "elseif") && len(b.Args) == 0 && (t.Body == nil || p.budget()+1 > 0) {
		p.error(t.Span, "expected arguments for @"+t.Name)
	}
	f.node.Branches = append(f.node.Branches, b)
	f.body = &f.node.Branches[len(f.node.Branches)-1].Body
}
func (p *parser) close(t lexer.Token) {
	if t.Kind == lexer.Tag {
		if strings.TrimSpace(t.Body.Slice(p.source)) != "" {
			p.error(t.Span, "closing tag cannot have attributes")
		}
		if t.IsSlot() {
			p.slotSpace(t.Span)
		}
	}
	f := p.pop()
	f.node.Span.End = t.Span.End
	if t.Kind == lexer.Tag && !t.IsSlot() && f.node.Kind == ast.Component {
		p.lastClosedComponent = f.node
	}
	if t.Kind == lexer.Directive {
		f.node.Close = t.Name
	}
}

func (p *parser) checkSwitchPrefix(s span.Span) {
	for i, r := range s.Slice(p.source) {
		if r > 127 && unicode.IsSpace(r) {
			s.Start += i
			s.End = s.Start + len(string(r))
			p.error(s, "non-ASCII whitespace before the first switch arm")
			return
		}
	}
}
