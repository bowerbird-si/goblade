// Package ir lowers checked Blade structure to an immutable execution tree.
// Expression and statement operands retain their bounded Go-first syntax.
package ir

import (
	"slices"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/span"
)

type Kind uint8

const (
	Text Kind = iota
	Echo
	Code
	Conditional
	Switch
	Loop
	Transfer
	Directive
	Component
	Slot
	Region
)

type Program struct {
	Ops     []Op
	Footer  Footer
	regions map[string]*Op
}

func (p *Program) Region(name string) *Op { return p.regions[name] }

type Op struct {
	Footer                    Footer
	TransferDepth             int
	Kind                      Kind
	Span, Open                span.Span
	Name, Text, Close, TagKey string
	ClosingNewline            string
	SelfClosing, Synthetic    bool
	Args                      []*ast.Expr
	Labels                    []string
	ArgSpans                  []span.Span
	Steps                     []*ast.Stmt
	Bindings                  []string
	Attributes                []Attribute
	Body                      []Op
	Branches                  []Branch
}

type Attribute struct {
	Span            span.Span
	Name            string
	Bound, HasValue bool
	Expr            *ast.Expr
	Parts           []Op
}

type Branch struct {
	Name string
	Span span.Span
	Args []*ast.Expr
	Body []Op
}

type Footer struct {
	Layouts   []*Op
	Separator bool
}

type Settings struct {
	Condition func(name string) bool
	Source    string
	Custom    func(string) (registered, region bool)
}

type compiler struct {
	Settings
	diagnostics []ast.Diagnostic
	program     Program
}

// Compile takes ownership of the tree's operand nodes. Neither the operands
// nor the returned program may be modified after compilation.
func Compile(t *ast.Template, settings Settings) (*Program, []ast.Diagnostic) {
	c := compiler{Settings: settings}
	c.program.Ops = c.lower(t.Nodes, nesting{})
	c.index(c.program.Ops)
	c.program.Footer = c.footer(c.program.Ops)
	if len(c.diagnostics) != 0 {
		return nil, c.diagnostics
	}
	return &c.program, nil
}

type nesting struct {
	loop, breakable, section bool
	controlDepth             int
}

func (c *compiler) fail(at span.Span, msg string) {
	c.diagnostics = append(c.diagnostics, ast.Diagnostic{Span: at, Message: msg})
}

func (c *compiler) lower(nodes []*ast.Node, n nesting) []Op {
	out := make([]Op, 0, len(nodes))
	for _, x := range nodes {
		body := n
		op := Op{Span: x.Span, Open: x.Open, Name: x.Name, Text: x.Text, Close: x.Close,
			ClosingNewline: x.ClosingNewline, SelfClosing: x.SelfClosing, Synthetic: x.Synthetic,
			Args: x.Args, ArgSpans: x.ArgSpans, Labels: x.Labels, Steps: x.Steps, Bindings: x.Bindings, TagKey: x.TagKey}
		if op.Open.File == 0 {
			op.Open = op.Span
		}
		switch x.Kind {
		case ast.Comment:
			continue
		case ast.Text:
			op.Kind = Text
		case ast.Echo:
			op.Kind = Echo
		case ast.Code:
			op.Kind = Code
		case ast.Component:
			op.Kind = Component
			body = nesting{}
		case ast.Slot:
			op.Kind = Slot
			body = nesting{}
		case ast.Directive:
			op.Kind = Directive
			custom, region := false, false
			if c.Custom != nil {
				custom, region = c.Custom(x.Name)
			}
			if c.Condition != nil && c.Condition(x.Name) {
				op.Kind = Conditional
			}
			if region {
				op.Kind, body = Region, nesting{}
			}
			if !custom {
				switch x.Name {
				case "if", "unless", "isset", "empty", "hassection", "sectionmissing", "hasstack":
					op.Kind = Conditional
				case "switch":
					op.Kind, body.breakable = Switch, true
					body.controlDepth++
				case "for", "while", "foreach", "forelse":
					op.Kind, body.loop, body.breakable = Loop, true, true
					body.controlDepth++
				case "break", "continue":
					op.Kind = Transfer
					if len(op.Args) == 1 {
						if d, ok := decimalDepth(op.Args[0]); ok {
							op.TransferDepth = d
							if d > n.controlDepth {
								c.fail(op.Open, "control transfer exceeds enclosing depth")
							}
						}
					}
					if x.Name == "break" && !n.breakable || x.Name == "continue" && !n.loop {
						c.fail(op.Open, "@"+x.Name+" has no enclosing control construct")
					}
				case "component", "componentfirst":
					body = nesting{}
				case "slot":
					op.Kind = Slot
					body = nesting{}
				case "region":
					op.Kind, body = Region, nesting{}
				case "section":
					body = nesting{section: true}
				case "parent":
					if !n.section {
						c.fail(op.Open, "@parent outside a section")
					}
				case "fragment", "push", "prepend", "pushonce", "prependonce", "pushif":
					body = nesting{}
				}
				c.arity(op)
			}
		default:
			c.fail(op.Open, "unsupported template node")
		}
		for _, a := range x.Attributes {
			op.Attributes = append(op.Attributes, Attribute{Span: a.Span, Name: a.Name, Bound: a.Bound, HasValue: a.Raw != nil, Expr: a.Expr, Parts: c.lower(a.Parts, nesting{})})
		}
		op.Body = c.lower(x.Body, body)
		for _, b := range x.Branches {
			switch b.Name {
			case "elsepushif":
				if len(b.Args) != 2 {
					c.fail(b.Span, "@elsepushif requires a condition and a stack name")
				}
			case "elsepush":
				if len(b.Args) > 1 {
					c.fail(b.Span, "@elsepush accepts one stack name")
				}
			case "elseif":
				if len(b.Args) != 1 {
					c.fail(b.Span, "@elseif requires a condition")
				}
			}
			branchScope := body
			if b.Name == "empty" {
				branchScope = n
			}
			op.Branches = append(op.Branches, Branch{b.Name, b.Span, b.Args, c.lower(b.Body, branchScope)})
		}
		out = append(out, op)
	}
	return slices.Clip(out)
}

func (c *compiler) arity(op Op) {
	min, max := 1, 1
	switch op.Name {
	case "break", "continue", "once":
		min = 0
	case "parent":
		min, max = 0, 0
	case "include", "includeif", "includeisolated", "includefirst", "extends", "extendsfirst",
		"component", "componentfirst", "section", "yield", "stack", "push", "prepend", "pushonce", "prependonce", "use":
		max = 2
	case "includewhen", "includeunless":
		min, max = 2, 3
	case "slot", "json", "js":
		max = 3
	case "lang":
		if op.Close == "endlang" {
			min, max = 0, 1
		} else {
			max = 3
		}
	case "choice":
		min, max = 2, 4
	case "each":
		min, max = 3, 4
	case "pushif":
		min, max = 2, 2
	case "isset", "region":
		max = -1
	case "for", "let":
		return
	case "if", "unless", "elseif", "empty", "switch", "while", "foreach", "forelse", "hassection", "sectionmissing", "hasstack",
		"fragment", "checked", "selected", "disabled", "readonly", "required", "class", "style", "bool", "props", "aware", "unset":
	default:
		return // Framework directives can be implemented by an extension.
	}
	if len(op.Args) < min || max >= 0 && len(op.Args) > max {
		c.fail(op.Open, "invalid argument count for @"+op.Name)
	}
}

func (c *compiler) index(ops []Op) {
	for i := range ops {
		op := &ops[i]
		if op.Kind == Region {
			op.Footer = c.footer(op.Body)
			if len(op.Args) > 0 {
				if name, ok := eval.LiteralString(op.Args[0]); ok && name != "" {
					if c.program.regions == nil {
						c.program.regions = make(map[string]*Op)
					}
					if c.program.regions[name] != nil {
						c.fail(op.Open, "duplicate region "+name)
					}
					c.program.regions[name] = op
				}
			}

		}
		c.index(op.Body)
		for _, b := range op.Branches {
			c.index(b.Body)
		}
	}
}

func decimalDepth(x *ast.Expr) (int, bool) {
	sign := ""
	if x.Kind == ast.Unary && x.Op == "-" {
		sign = "-"
		x = x.X
	}
	if x.Kind != ast.Literal || x.Value == "" {
		return 0, false
	}
	for _, c := range x.Value {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(sign + x.Value)
	if err != nil {
		return int(^uint(0) >> 1), true
	}
	return max(1, n), true
}

func (c *compiler) footer(ops []Op) Footer {
	var f Footer
	var walk func([]Op)
	walk = func(ops []Op) {
		for i := range ops {
			op := &ops[i]
			if op.Kind == Region {
				continue
			}
			if op.Kind == Directive && (op.Name == "extends" || op.Name == "extendsfirst") {
				f.Layouts = append(f.Layouts, op)
			}
			walk(op.Body)
			for _, b := range op.Branches {
				walk(b.Body)
			}
		}
	}
	walk(ops)
	if len(f.Layouts) == 0 {
		return f
	}
	for _, op := range slices.Backward(ops) {
		switch {
		case op.Kind == Directive && (op.Name == "extends" || op.Name == "extendsfirst"):
			continue
		case op.Kind == Text && op.Text == "":
			continue
		case op.Kind == Text || op.Kind == Directive && (op.Name == "class" || op.Name == "style"):
			f.Separator = true
		default:
			// A terminal PHP-style tag eats the separator unless its first
			// newline was present in the input and already removed by W2/W5.
			suffix := ""
			if op.Span.End >= 0 && op.Span.End <= len(c.Settings.Source) {
				suffix = c.Settings.Source[op.Span.End:]
			}
			for strings.HasPrefix(suffix, "{{--") {
				_, rest, ok := strings.Cut(suffix, "--}}")
				if !ok {
					break
				}
				suffix = rest
			}
			n := lexer.NewlineLen(suffix)
			if n == 1 && suffix[0] == '\r' {
				rest := suffix[1:]
				for strings.HasPrefix(rest, "{{--") {
					_, after, ok := strings.Cut(rest, "--}}")
					if !ok {
						break
					}
					rest = after
				}
				f.Separator = rest != ""
			} else {
				f.Separator = n > 0
			}
		}
		break
	}
	return f
}

// Blocks visits the execution lists in the order used by the AOT registry.
// Empty blocks have no executable entry.
func (p *Program) Blocks(yield func([]Op) bool) {
	var walk func([]Op) bool
	walk = func(ops []Op) bool {
		if len(ops) == 0 {
			return true
		}
		if !yield(ops) {
			return false
		}
		for i := range ops {
			op := &ops[i]
			if !walk(op.Body) {
				return false
			}
			for _, branch := range op.Branches {
				if !walk(branch.Body) {
					return false
				}
			}
			for _, attr := range op.Attributes {
				if !walk(attr.Parts) {
					return false
				}
			}
		}
		return true
	}
	walk(p.Ops)
}

// ComponentViews returns anonymous component candidates in resolution order.
func ComponentViews(name string) []string {
	ns, local, ok := strings.Cut(name, "::")
	if !ok {
		local, ns = ns, ""
	} else {
		ns += "::"
	}
	key := ns + "components." + local
	_, tail, ok := strings.Cut(local, ".")
	if !ok {
		tail = local
	}
	leaf := tail[strings.LastIndex(tail, ".")+1:]
	if ns == "" {
		return []string{key, key + ".index", key + "." + leaf}
	}
	return []string{key, ns + local, key + ".index", ns + local + ".index", key + "." + leaf, ns + local + "." + leaf}
}
