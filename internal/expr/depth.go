package expr

import "github.com/bowerbird-si/goblade/internal/ast"

// The parser limits recursive calls and the number of Pratt extensions while
// building. A final bounded walk accounts for the actual parentage: a postfix
// or infix operator wraps its left operand, and a header Init/Post wraps an
// expression that may have been parsed before its statement role was known.
func (p *parser) trimExpr(e *ast.Expr, depth int) *ast.Expr {
	if e == nil {
		return nil
	}
	if depth == 0 {
		p.depthDiagnostic(e.Span)
		return nil
	}
	child := depth - 1
	e.X = p.trimExpr(e.X, child)
	e.Y = p.trimExpr(e.Y, child)
	e.Z = p.trimExpr(e.Z, child)
	p.trimExprs(e.Args, child)
	for i := range e.Entries {
		entry := &e.Entries[i]
		if entry.Shorthand {
			entry.Key = p.trimExpr(entry.Key, child)
			entry.Value = entry.Key
		} else {
			entry.Key = p.trimExpr(entry.Key, child)
			entry.Value = p.trimExpr(entry.Value, child)
		}
	}
	p.trimStmts(e.Body, child)
	return e
}

func (p *parser) trimExprs(es []*ast.Expr, depth int) {
	for i, e := range es {
		es[i] = p.trimExpr(e, depth)
	}
}

func (p *parser) trimStmt(s *ast.Stmt, depth int) *ast.Stmt {
	if s == nil {
		return nil
	}
	if depth == 0 {
		p.depthDiagnostic(s.Span)
		return nil
	}
	child := depth - 1
	s.Test = p.trimExpr(s.Test, child)
	p.trimExprs(s.Left, child)
	p.trimExprs(s.Right, child)
	s.Init = p.trimStmt(s.Init, child)
	s.Post = p.trimStmt(s.Post, child)
	p.trimStmts(s.Body, child)
	p.trimStmts(s.Else, child)
	for i := range s.Cases {
		c := &s.Cases[i]
		p.trimExprs(c.Tests, child)
		p.trimStmts(c.Body, child)
	}
	return s
}

func (p *parser) trimStmts(ss []*ast.Stmt, depth int) {
	for i, s := range ss {
		ss[i] = p.trimStmt(s, depth)
	}
}
