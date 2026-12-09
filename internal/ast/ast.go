// Package ast defines the lossless locations and syntax shared by the compiler and checker.
package ast

import "github.com/bowerbird-si/goblade/internal/span"

// Diagnostic describes a recoverable front-end failure.
type Diagnostic struct {
	// Span locates the failure in the original source.
	Span span.Span
	// Message and Help are the failure description and optional correction.
	Message, Help string
	// Limit distinguishes a budget failure from a syntax failure.
	Limit bool
}

// Template is the possibly partial result of parsing a Blade source.
type Template struct {
	// Span covers the original source, including trivia.
	Span span.Span
	// Nodes holds top-level nodes in source order.
	Nodes []*Node
}

// NodeKind distinguishes the template constructs with different payloads.
type NodeKind string

const (
	// Text is literal output after static whitespace rules.
	Text NodeKind = "text"
	// Comment is a discarded Blade comment.
	Comment NodeKind = "comment"
	// Echo is an escaped, triple-brace, or raw interpolation.
	Echo NodeKind = "echo"
	// Directive is a named statement or structural block.
	Directive NodeKind = "directive"
	// Component is a Blade component tag.
	Component NodeKind = "component"
	// Slot is a named or explicitly attributed slot tag.
	Slot NodeKind = "slot"
	// Code is a Go-first statement region.
	Code NodeKind = "code"
	// PHP is a migration-only PHP region.
	PHP NodeKind = "php"
)

// Node is a template construct. Optional fields are zero when not applicable.
type Node struct {
	// Span covers the construct, including its closing marker if present.
	Span span.Span
	// Open locates the opener alone.
	Open span.Span
	// TagKey preserves the written namespace and local name.
	TagKey string
	// Labels and ArgSpans describe registered directive operands.
	Labels   []string
	ArgSpans []span.Span
	// Kind selects the construct's payload.
	Kind NodeKind
	// Name identifies a directive, echo style, component, or named slot.
	Name string
	// Text is the output spelling of a Text node.
	Text string
	// Raw locates opaque or parsed operands, if present.
	Raw *span.Span
	// Args holds parsed expressions in operand order.
	Args []*Expr
	// Steps holds statements for a code region or a loop header.
	Steps []*Stmt
	// Bindings holds loop bindings in key/value order, or just a value.
	Bindings []string
	// Attributes preserves tag arguments in source order.
	Attributes []Attribute
	// Body holds nested content before branch markers.
	Body []*Node
	// Branches holds conditional, empty, or switch alternatives.
	Branches []Branch
	// Close records the canonical closing directive name.
	Close string
	// SelfClosing distinguishes paired tags from self-closing tags.
	// SelfClosing marks a self-closing component or slot tag.
	SelfClosing bool
	// ClosingNewline holds the line ending stripped immediately after a paired
	// component closing tag, if any, so opt-in prefix components can preserve it.
	ClosingNewline string
	// Synthetic marks parser-inserted text nodes (such as inter-slot spaces).
	Synthetic bool
}

// Branch is one alternate body of a block.
type Branch struct {
	// Span locates the branch marker.
	Span span.Span
	// Name is the canonical marker spelling.
	Name string
	// Raw locates the marker's optional operands.
	Raw *span.Span
	// Args holds the marker's parsed operands.
	Args []*Expr
	// Body holds the branch's nested content.
	Body []*Node
}

// Attribute preserves the spelling and interpretation of a component attribute.
type Attribute struct {
	// Span covers the complete attribute.
	Span span.Span
	// Name is the canonical attribute name, or directive spelling.
	Name string
	// Raw locates the value inside any surrounding quotes.
	Raw *span.Span
	// Quoted reports whether the attribute value was enclosed in quotes.
	Quoted bool
	// Bound is true for expression bindings and shorthand bindings.
	Bound bool
	// Expr holds the parsed binding when present.
	Expr *Expr
	// Parts holds literal and echo fragments of an interpolated attribute.
	Parts []*Node
}

// ExprKind selects an expression form.
type ExprKind string

const (
	// Ident is an identifier.
	Ident ExprKind = "ident"
	// Literal is a string, number, boolean or nil.
	Literal ExprKind = "literal"
	// Group retains explicit parentheses.
	Group ExprKind = "group"
	// Unary is a prefix operator.
	Unary ExprKind = "unary"
	// Binary is an infix operator.
	Binary ExprKind = "binary"
	// Ternary is a conditional with two alternatives.
	Ternary ExprKind = "ternary"
	// Select is a field or method lookup, optionally nil-safe.
	Select ExprKind = "select"
	// Index is indexed lookup.
	Index ExprKind = "index"
	// Slice is a slice operation with optional bounds.
	Slice ExprKind = "slice"
	// Call is a function or method application.
	Call ExprKind = "call"
	// List is a slice literal.
	List ExprKind = "list"
	// Map is an ordered map literal.
	Map ExprKind = "map"
	// Closure is an expression-bodied or statement-bodied function.
	Closure ExprKind = "closure"
)

// Expr is an unevaluated expression. Literal spellings are kept for exact constant checking.
type Expr struct {
	// Span covers the expression, including any delimiters.
	Span span.Span
	// Kind selects how to interpret the remaining fields.
	Kind ExprKind
	// Op is the operator spelling for operator nodes.
	Op string
	// Value is an identifier, literal spelling, or selected name.
	Value string
	// X, Y, Z are fixed operands. A slice operation can omit either bound.
	X, Y, Z *Expr
	// Args is an argument or list-element sequence.
	Args []*Expr
	// Entries is the ordered sequence of map entries.
	Entries []Entry
	// Params lists a closure's formal names in order.
	Params []string
	// Body holds a statement-bodied closure.
	Body []*Stmt
}

// Entry is a map literal entry. A shorthand entry binds its identifier to itself by name.
type Entry struct {
	// Span covers the key and any explicit value.
	Span span.Span
	// Key and Value hold the key and value expressions.
	Key, Value *Expr
	// Computed marks a key written as [expression].
	Computed bool
	// Shorthand marks an identifier used for both the string key and lookup.
	Shorthand bool
}

// Stmt is an unevaluated @code statement.
type Stmt struct {
	// Span covers the statement without its separator.
	Span span.Span
	// Op is a keyword, assignment operator, increment, or "expr".
	Op string
	// Left and Right hold assignment operands or expression results.
	Left, Right []*Expr
	// Test is the condition or switch subject, when present.
	Test *Expr
	// Init and Post hold optional control statement header steps.
	Init, Post *Stmt
	// Body and Else hold nested statement lists.
	Body, Else []*Stmt
	// Cases holds switch cases in source order.
	Cases []Case
}

// Case is one @code switch arm.
type Case struct {
	// Span covers the case header and body.
	Span span.Span
	// Tests is nil for default.
	Tests []*Expr
	// Body holds the arm's statements.
	Body []*Stmt
}
