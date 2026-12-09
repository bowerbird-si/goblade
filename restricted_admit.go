package goblade

import (
	"strconv"
	"strings"
	"unsafe"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/expr"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/span"
)

type rNodeKind uint8

const (
	rNodeText rNodeKind = iota + 1
	rNodeEcho
	rNodeCond
	rNodeLoop
	rNodeFlag
)

type rCondBranch struct {
	offset int
	unless bool
	test   *rExpr // nil only on final @else
	body   []rNode
}

type rNode struct {
	kind     rNodeKind
	offset   int
	text     string        // rNodeText, or directive name for rNodeFlag
	expr     *rExpr        // rNodeEcho, rNodeLoop iterable, rNodeFlag condition
	branches []rCondBranch // rNodeCond
	binding  string        // rNodeLoop item name
	body     []rNode       // rNodeLoop body
	empty    []rNode       // rNodeLoop @forelse empty branch
	isElse   bool          // rNodeLoop true for @forelse
}

type rExprKind uint8

const (
	rExprNil rExprKind = iota + 1
	rExprBool
	rExprInt
	rExprFloat
	rExprString
	rExprIdent
	rExprSelect
	rExprIndex
	rExprNot
	rExprBinary
)

type rExpr struct {
	kind     rExprKind
	offset   int
	boolVal  bool
	intVal   int64
	floatVal float64
	strVal   string // string literal, ident name, select field, or binary op
	optional bool   // true for ?. and ?.[
	x, y     *rExpr
}

type restrictedCompiled struct {
	policy        RestrictedPolicy
	hash          [32]byte
	source        string
	lineStarts    []int
	nodes         []rNode
	retainedBytes int
}

type admitter struct {
	source       string
	stripped     string
	cmap         *lexer.CommentMap
	c            restrictedCeilings
	work         *restrictedMeter
	alloc        *restrictedMeter
	syntaxTokens int
	nodes        int
	retained     int
}

func (a *admitter) remap(off int) int {
	if a.cmap == nil {
		return off
	}
	return a.cmap.OrigStart(off)
}

func (a *admitter) chargeWork(n int) *restrictedFail {
	if !a.work.chargeInt(n) {
		return failNoSite(ErrLimit, "restricted.limit-compile-work")
	}
	return nil
}

func (a *admitter) chargeAlloc(n int) *restrictedFail {
	if !a.alloc.chargeInt(n) {
		return failNoSite(ErrLimit, "restricted.limit-compile-alloc")
	}
	return nil
}

func (a *admitter) addNode(off int, extraBytes int) *restrictedFail {
	a.nodes++
	if a.nodes > a.c.maxASTNodes {
		return failAt(ErrLimit, "restricted.limit-ast-nodes", off)
	}
	if fail := a.chargeWork(1); fail != nil {
		return fail
	}
	bytes := int(unsafe.Sizeof(rNode{})) + extraBytes
	if fail := a.chargeAlloc(bytes); fail != nil {
		return fail
	}
	a.retained += bytes
	return nil
}

func (a *admitter) addExprNode(off int, extraBytes int) *restrictedFail {
	a.nodes++
	if a.nodes > a.c.maxASTNodes {
		return failAt(ErrLimit, "restricted.limit-ast-nodes", off)
	}
	if fail := a.chargeWork(1); fail != nil {
		return fail
	}
	bytes := int(unsafe.Sizeof(rExpr{})) + extraBytes
	if fail := a.chargeAlloc(bytes); fail != nil {
		return fail
	}
	a.retained += bytes
	return nil
}

func (a *admitter) consumeSyntaxTokens(n int, off int) *restrictedFail {
	a.syntaxTokens += n
	if a.syntaxTokens > a.c.maxSyntaxTokens {
		return failAt(ErrLimit, "restricted.limit-syntax-tokens", off)
	}
	if fail := a.chargeWork(n); fail != nil {
		return fail
	}
	if fail := a.chargeAlloc(n * 32); fail != nil {
		return fail
	}
	return nil
}

func (a *admitter) remSyntaxTokens() int {
	rem := a.c.maxSyntaxTokens - a.syntaxTokens
	if rem < 1 {
		return 1
	}
	return rem
}

type admitFrame struct {
	kind    string  // "root", "if", "unless", "foreach", "forelse"
	opener  int     // remapped start offset of opener
	node    rNode   // block node owned by value until popped into parent
	nodes   []rNode // used only by "root"
	hasElse bool    // true after @else (for if/unless) or @empty (for forelse)
}

func (f *admitFrame) curBody() *[]rNode {
	switch f.kind {
	case "root":
		return &f.nodes
	case "if", "unless":
		return &f.node.branches[len(f.node.branches)-1].body
	case "foreach":
		return &f.node.body
	case "forelse":
		if f.hasElse {
			return &f.node.empty
		}
		return &f.node.body
	default:
		return &f.nodes
	}
}

func admitRestricted(
	source string,
	hash [32]byte,
	policy RestrictedPolicy,
	cWork, cAlloc *restrictedMeter,
	c restrictedCeilings,
) (*restrictedCompiled, *restrictedFail) {
	a := admitter{
		source:   source,
		c:        c,
		work:     cWork,
		alloc:    cAlloc,
		retained: len(source) + int(unsafe.Sizeof(restrictedCompiled{})),
	}
	if fail := a.chargeWork(len(source) + 1); fail != nil {
		return nil, fail
	}
	if fail := a.chargeAlloc(len(source)*2 + 128); fail != nil {
		return nil, fail
	}

	stripped, cmap, stripDs := lexer.StripComments(1, source, lexer.TemplateMode, c.maxSourceBytes)
	a.stripped = stripped
	a.cmap = cmap
	if len(stripDs) > 0 {
		d := stripDs[0]
		if d.Limit {
			return nil, failAt(ErrLimit, "restricted.limit-source-bytes", d.Span.Start)
		}
		return nil, failAt(ErrSyntax, "restricted.unclosed-comment", d.Span.Start)
	}

	if fail := a.chargeWork(len(stripped) + 1); fail != nil {
		return nil, fail
	}
	input := lexer.Lex(1, stripped, nil, lexer.TemplateMode, c.maxSourceBytes)

	// Count Blade tokens including stripped comments and text gaps split by comments.
	bladeTokens := len(input.Tokens)
	ranges := cmap.Ranges()
	if len(ranges) > 0 {
		bladeTokens += len(ranges)
		bladeTokens += countCommentTextSplits(input.Tokens, ranges, cmap)
	}
	if fail := a.chargeWork(bladeTokens); fail != nil {
		return nil, fail
	}
	if fail := a.chargeAlloc(bladeTokens * int(unsafe.Sizeof(lexer.Token{}))); fail != nil {
		return nil, fail
	}
	if bladeTokens > c.maxBladeTokens {
		return nil, failNoSite(ErrLimit, "restricted.limit-blade-tokens")
	}
	if len(input.Diagnostics) > 0 {
		d := input.Diagnostics[0]
		off := a.remap(d.Span.Start)
		if d.Limit {
			return nil, failAt(ErrLimit, "restricted.limit-compile", off)
		}
		return nil, failAt(ErrSyntax, "restricted.syntax", off)
	}

	stack := []admitFrame{{kind: "root"}}

	appendNode := func(n rNode) {
		dst := stack[len(stack)-1].curBody()
		*dst = append(*dst, n)
	}

	popFrame := func() {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		appendNode(f.node)
	}

	skipNewline, skipLF := false, false
	for _, t := range input.Tokens {
		if fail := a.chargeWork(1); fail != nil {
			return nil, fail
		}
		if t.Kind != lexer.Comment {
			consumedCR := false
			if t.Kind == lexer.Text {
				text := t.Span.Slice(stripped)
				if skipNewline {
					if nl := lexer.NewlineLen(text); nl > 0 {
						t.Span.Start += nl
					}
					consumedCR = text == "\r"
				} else if skipLF && strings.HasPrefix(text, "\n") {
					t.Span.Start++
				}
			}
			skipNewline, skipLF = t.StripNewline, consumedCR
		}

		blockDepth := len(stack) - 1
		off := a.remap(t.Span.Start)

		switch t.Kind {
		case lexer.Comment:
			continue

		case lexer.Text:
			if t.Span.Start >= t.Span.End {
				continue
			}
			text := t.Span.Slice(stripped)
			if fail := a.addNode(off, len(text)); fail != nil {
				return nil, fail
			}
			appendNode(rNode{kind: rNodeText, offset: off, text: text})

		case lexer.Verbatim, lexer.Escaped:
			if t.Body == nil {
				continue
			}
			text := t.Body.Slice(stripped)
			if fail := a.addNode(off, len(text)); fail != nil {
				return nil, fail
			}
			appendNode(rNode{kind: rNodeText, offset: off, text: text})

		case lexer.PHP:
			return nil, failAt(ErrSyntax, "restricted.php", off)

		case lexer.Code:
			return nil, failAt(ErrPolicy, "restricted.code", off)

		case lexer.Tag:
			return nil, failAt(ErrPolicy, "restricted.component", off)

		case lexer.Echo:
			switch t.Name {
			case "raw":
				return nil, failAt(ErrPolicy, "restricted.raw-echo", off)
			case "escaped", "triple":
				if t.Body == nil {
					return nil, failAt(ErrSyntax, "restricted.syntax", off)
				}
				ex, fail := a.parseAndAdmitExpr(*t.Body, blockDepth+1, off)
				if fail != nil {
					return nil, fail
				}
				if fail := a.addNode(off, 0); fail != nil {
					return nil, fail
				}
				appendNode(rNode{kind: rNodeEcho, offset: off, expr: ex})
			default:
				return nil, failAt(ErrPolicy, "restricted.echo", off)
			}

		case lexer.Directive:
			switch t.Name {
			case "if", "unless":
				nextDepth := blockDepth + 1
				if nextDepth > c.maxCompileDepth {
					return nil, failAt(ErrLimit, "restricted.limit-compile-depth", off)
				}
				if t.Body == nil {
					return nil, failAt(ErrSyntax, "restricted.missing-args", off)
				}
				test, fail := a.parseAndAdmitSingleArg(*t.Body, nextDepth, off)
				if fail != nil {
					return nil, fail
				}
				if fail := a.addNode(off, int(unsafe.Sizeof(rCondBranch{}))); fail != nil {
					return nil, fail
				}
				stack = append(stack, admitFrame{
					kind:   t.Name,
					opener: off,
					node: rNode{
						kind:   rNodeCond,
						offset: off,
						branches: []rCondBranch{{
							offset: off,
							unless: t.Name == "unless",
							test:   test,
						}},
					},
				})

			case "elseif":
				top := &stack[len(stack)-1]
				if top.kind != "if" {
					return nil, failAt(ErrSyntax, "restricted.unexpected-branch", off)
				}
				if top.hasElse {
					return nil, failAt(ErrSyntax, "restricted.branch-after-else", off)
				}
				if t.Body == nil {
					return nil, failAt(ErrSyntax, "restricted.missing-args", off)
				}
				test, fail := a.parseAndAdmitSingleArg(*t.Body, blockDepth, off)
				if fail != nil {
					return nil, fail
				}
				if fail := a.chargeAlloc(int(unsafe.Sizeof(rCondBranch{}))); fail != nil {
					return nil, fail
				}
				a.retained += int(unsafe.Sizeof(rCondBranch{}))
				top.node.branches = append(top.node.branches, rCondBranch{
					offset: off,
					test:   test,
				})

			case "else":
				top := &stack[len(stack)-1]
				if top.kind != "if" && top.kind != "unless" {
					return nil, failAt(ErrSyntax, "restricted.unexpected-branch", off)
				}
				if top.hasElse {
					return nil, failAt(ErrSyntax, "restricted.branch-after-else", off)
				}
				if t.Body != nil {
					return nil, failAt(ErrPolicy, "restricted.branch-args", a.remap(t.Body.Start))
				}
				if fail := a.chargeAlloc(int(unsafe.Sizeof(rCondBranch{}))); fail != nil {
					return nil, fail
				}
				a.retained += int(unsafe.Sizeof(rCondBranch{}))
				top.hasElse = true
				top.node.branches = append(top.node.branches, rCondBranch{
					offset: off,
				})

			case "endif":
				top := &stack[len(stack)-1]
				if top.kind != "if" {
					return nil, failAt(ErrSyntax, "restricted.unexpected-closer", off)
				}
				if t.Body != nil {
					return nil, failAt(ErrPolicy, "restricted.closer-args", a.remap(t.Body.Start))
				}
				popFrame()

			case "endunless":
				top := &stack[len(stack)-1]
				if top.kind != "unless" {
					return nil, failAt(ErrSyntax, "restricted.unexpected-closer", off)
				}
				if t.Body != nil {
					return nil, failAt(ErrPolicy, "restricted.closer-args", a.remap(t.Body.Start))
				}
				popFrame()

			case "foreach", "forelse":
				nextDepth := blockDepth + 1
				if nextDepth > c.maxCompileDepth {
					return nil, failAt(ErrLimit, "restricted.limit-compile-depth", off)
				}
				if t.Body == nil {
					return nil, failAt(ErrSyntax, "restricted.missing-args", off)
				}
				binding, iter, fail := a.parseAndAdmitIteration(*t.Body, nextDepth, off)
				if fail != nil {
					return nil, fail
				}
				if fail := a.addNode(off, len(binding)); fail != nil {
					return nil, fail
				}
				stack = append(stack, admitFrame{
					kind:   t.Name,
					opener: off,
					node: rNode{
						kind:    rNodeLoop,
						offset:  off,
						binding: binding,
						expr:    iter,
						isElse:  t.Name == "forelse",
					},
				})

			case "empty":
				top := &stack[len(stack)-1]
				if top.kind == "forelse" && !top.hasElse {
					if t.Body != nil {
						return nil, failAt(ErrPolicy, "restricted.branch-args", a.remap(t.Body.Start))
					}
					top.hasElse = true
				} else if t.Body != nil {
					return nil, failAt(ErrPolicy, "restricted.directive", off)
				} else {
					return nil, failAt(ErrSyntax, "restricted.unexpected-branch", off)
				}

			case "endforeach":
				top := &stack[len(stack)-1]
				if top.kind != "foreach" {
					return nil, failAt(ErrSyntax, "restricted.unexpected-closer", off)
				}
				if t.Body != nil {
					return nil, failAt(ErrPolicy, "restricted.closer-args", a.remap(t.Body.Start))
				}
				popFrame()

			case "endforelse":
				top := &stack[len(stack)-1]
				if top.kind != "forelse" {
					return nil, failAt(ErrSyntax, "restricted.unexpected-closer", off)
				}
				if t.Body != nil {
					return nil, failAt(ErrPolicy, "restricted.closer-args", a.remap(t.Body.Start))
				}
				if !top.hasElse {
					return nil, failAt(ErrSyntax, "restricted.missing-empty-branch", off)
				}
				popFrame()

			case "checked", "selected", "disabled", "readonly", "required", "bool":
				if t.Body == nil {
					return nil, failAt(ErrSyntax, "restricted.missing-args", off)
				}
				cond, fail := a.parseAndAdmitSingleArg(*t.Body, blockDepth+1, off)
				if fail != nil {
					return nil, fail
				}
				if fail := a.addNode(off, 0); fail != nil {
					return nil, fail
				}
				appendNode(rNode{kind: rNodeFlag, offset: off, text: t.Name, expr: cond})

			case "let", "code":
				return nil, failAt(ErrPolicy, "restricted.code", off)

			case "php":
				return nil, failAt(ErrSyntax, "restricted.php", off)

			case "class", "style":
				return nil, failAt(ErrPolicy, "restricted.css-directive", off)

			default:
				return nil, failAt(ErrPolicy, "restricted.directive", off)
			}

		default:
			return nil, failAt(ErrPolicy, "restricted.token", off)
		}
	}

	if len(stack) > 1 {
		top := stack[len(stack)-1]
		return nil, failAt(ErrSyntax, "restricted.unclosed-block", top.opener)
	}

	lineStarts, fail := buildLineStarts(source, a.work, a.alloc)
	if fail != nil {
		return nil, fail
	}
	a.retained += len(lineStarts) * 8

	return &restrictedCompiled{
		policy:        policy,
		hash:          hash,
		source:        source,
		lineStarts:    lineStarts,
		nodes:         stack[0].nodes,
		retainedBytes: a.retained,
	}, nil
}

func countCommentTextSplits(tokens []lexer.Token, ranges []lexer.CommentRange, cmap *lexer.CommentMap) int {
	if len(tokens) == 0 || len(ranges) == 0 {
		return 0
	}
	splits := 0
	ti := 0
	lastPos := -1
	for _, r := range ranges {
		pos := cmap.ToStripped(r.Start)
		if pos == lastPos {
			continue
		}
		lastPos = pos
		for ti < len(tokens) && tokens[ti].Span.End <= pos {
			ti++
		}
		if ti < len(tokens) && tokens[ti].Kind == lexer.Text && pos > tokens[ti].Span.Start && pos < tokens[ti].Span.End {
			splits++
		}
	}
	return splits
}

func buildLineStarts(source string, cWork, cAlloc *restrictedMeter) ([]int, *restrictedFail) {
	if !cWork.chargeInt(len(source) + 1) {
		return nil, failNoSite(ErrLimit, "restricted.limit-compile-work")
	}
	starts := []int{0}
	for i := 0; i < len(source); i++ {
		switch source[i] {
		case '\r':
			if i+1 < len(source) && source[i+1] == '\n' {
				i++
			}
			fallthrough
		case '\n':
			starts = append(starts, i+1)
		}
	}
	if !cAlloc.chargeInt(len(starts) * 8) {
		return nil, failNoSite(ErrLimit, "restricted.limit-compile-alloc")
	}
	return starts, nil
}

func (a *admitter) firstExprDiag(ds []ast.Diagnostic) *restrictedFail {
	if len(ds) == 0 {
		return nil
	}
	d := ds[0]
	off := a.remap(d.Span.Start)
	if d.Limit {
		if strings.Contains(d.Message, "token") {
			return failAt(ErrLimit, "restricted.limit-syntax-tokens", off)
		}
		return failAt(ErrLimit, "restricted.limit-compile-depth", off)
	}
	return failAt(ErrSyntax, "restricted.syntax", off)
}

func (a *admitter) parseAndAdmitExpr(region span.Span, enclosingDepth, fallbackOff int) (*rExpr, *restrictedFail) {
	remDepth := a.c.maxCompileDepth - enclosingDepth
	if remDepth <= 0 {
		return nil, failAt(ErrLimit, "restricted.limit-compile-depth", fallbackOff)
	}
	if a.syntaxTokens >= a.c.maxSyntaxTokens {
		return nil, failAt(ErrLimit, "restricted.limit-syntax-tokens", a.remap(region.Start))
	}
	x, consumed, ds := expr.ParseWithLimits(a.stripped, region, remDepth, a.remSyntaxTokens())
	if fail := a.consumeSyntaxTokens(consumed, a.remap(region.Start)); fail != nil {
		return nil, fail
	}
	if fail := a.firstExprDiag(ds); fail != nil {
		return nil, fail
	}
	if x == nil {
		return nil, failAt(ErrSyntax, "restricted.syntax", a.remap(region.Start))
	}
	rx, _, fail := a.admitExpr(x, enclosingDepth)
	return rx, fail
}

func (a *admitter) parseAndAdmitSingleArg(region span.Span, enclosingDepth, openerOff int) (*rExpr, *restrictedFail) {
	remDepth := a.c.maxCompileDepth - enclosingDepth
	if remDepth <= 0 {
		return nil, failAt(ErrLimit, "restricted.limit-compile-depth", openerOff)
	}
	if a.syntaxTokens >= a.c.maxSyntaxTokens {
		return nil, failAt(ErrLimit, "restricted.limit-syntax-tokens", a.remap(region.Start))
	}
	xs, consumed, ds := expr.ParseListWithLimits(a.stripped, region, remDepth, a.remSyntaxTokens())
	if fail := a.consumeSyntaxTokens(consumed, a.remap(region.Start)); fail != nil {
		return nil, fail
	}
	if fail := a.firstExprDiag(ds); fail != nil {
		return nil, fail
	}
	if len(xs) == 0 {
		return nil, failAt(ErrSyntax, "restricted.missing-args", openerOff)
	}
	if len(xs) != 1 {
		return nil, failAt(ErrPolicy, "restricted.directive-arity", openerOff)
	}
	if xs[0] == nil {
		return nil, failAt(ErrSyntax, "restricted.syntax", a.remap(region.Start))
	}
	rx, _, fail := a.admitExpr(xs[0], enclosingDepth)
	return rx, fail
}

func (a *admitter) parseAndAdmitIteration(region span.Span, enclosingDepth, openerOff int) (string, *rExpr, *restrictedFail) {
	remDepth := a.c.maxCompileDepth - enclosingDepth
	if remDepth <= 0 {
		return "", nil, failAt(ErrLimit, "restricted.limit-compile-depth", openerOff)
	}
	if a.syntaxTokens >= a.c.maxSyntaxTokens {
		return "", nil, failAt(ErrLimit, "restricted.limit-syntax-tokens", a.remap(region.Start))
	}
	names, iter, consumed, ds := expr.ParseIterationWithLimits(a.stripped, region, remDepth, a.remSyntaxTokens())
	if fail := a.consumeSyntaxTokens(consumed, a.remap(region.Start)); fail != nil {
		return "", nil, fail
	}
	if fail := a.firstExprDiag(ds); fail != nil {
		return "", nil, fail
	}
	if len(names) != 1 || names[0] == "" || names[0] == "_" {
		return "", nil, failAt(ErrPolicy, "restricted.loop-pattern", a.remap(region.Start))
	}
	if iter == nil {
		return "", nil, failAt(ErrSyntax, "restricted.syntax", a.remap(region.Start))
	}
	rx, _, fail := a.admitExpr(iter, enclosingDepth)
	if fail != nil {
		return "", nil, fail
	}
	return names[0], rx, nil
}

func (a *admitter) admitExpr(x *ast.Expr, enclosingDepth int) (*rExpr, int, *restrictedFail) {
	if x == nil {
		return nil, 0, failNoSite(ErrSyntax, "restricted.syntax")
	}
	off := a.remap(x.Span.Start)
	if enclosingDepth+1 > a.c.maxCompileDepth {
		return nil, 0, failAt(ErrLimit, "restricted.limit-compile-depth", off)
	}

	switch x.Kind {
	case ast.Literal:
		rx, fail := a.admitLiteral(x.Value, off)
		if fail != nil {
			return nil, 0, fail
		}
		return rx, 1, nil

	case ast.Ident:
		if x.Value == "" || x.Value == "_" {
			return nil, 0, failAt(ErrPolicy, "restricted.ident", off)
		}
		if fail := a.addExprNode(off, len(x.Value)); fail != nil {
			return nil, 0, fail
		}
		return &rExpr{kind: rExprIdent, offset: off, strVal: x.Value}, 1, nil

	case ast.Group:
		if x.X == nil {
			return nil, 0, failAt(ErrSyntax, "restricted.syntax", off)
		}
		// Grouping consumes depth even when unwrapped in the admitted IR.
		child, h, fail := a.admitExpr(x.X, enclosingDepth+1)
		if fail != nil {
			return nil, 0, fail
		}
		totalH := h + 1
		if enclosingDepth+totalH > a.c.maxCompileDepth {
			return nil, 0, failAt(ErrLimit, "restricted.limit-compile-depth", off)
		}
		return child, totalH, nil

	case ast.Select:
		if x.Op != "." && x.Op != "?." {
			return nil, 0, failAt(ErrPolicy, "restricted.select", off)
		}
		if x.X == nil || x.Value == "" {
			return nil, 0, failAt(ErrSyntax, "restricted.syntax", off)
		}
		recv, h, fail := a.admitExpr(x.X, enclosingDepth+1)
		if fail != nil {
			return nil, 0, fail
		}
		totalH := h + 1
		if enclosingDepth+totalH > a.c.maxCompileDepth {
			return nil, 0, failAt(ErrLimit, "restricted.limit-compile-depth", off)
		}
		if fail := a.addExprNode(off, len(x.Value)); fail != nil {
			return nil, 0, fail
		}
		return &rExpr{
			kind:     rExprSelect,
			offset:   off,
			x:        recv,
			strVal:   x.Value,
			optional: x.Op == "?.",
		}, totalH, nil

	case ast.Index:
		if x.Op != "[" && x.Op != "?." {
			return nil, 0, failAt(ErrPolicy, "restricted.index", off)
		}
		if x.X == nil || x.Y == nil {
			return nil, 0, failAt(ErrSyntax, "restricted.syntax", off)
		}
		recv, hx, fail := a.admitExpr(x.X, enclosingDepth+1)
		if fail != nil {
			return nil, 0, fail
		}
		key, hy, fail := a.admitExpr(x.Y, enclosingDepth+1)
		if fail != nil {
			return nil, 0, fail
		}
		totalH := max(hx, hy) + 1
		if enclosingDepth+totalH > a.c.maxCompileDepth {
			return nil, 0, failAt(ErrLimit, "restricted.limit-compile-depth", off)
		}
		if fail := a.addExprNode(off, 0); fail != nil {
			return nil, 0, fail
		}
		return &rExpr{
			kind:     rExprIndex,
			offset:   off,
			x:        recv,
			y:        key,
			optional: x.Op == "?.",
		}, totalH, nil

	case ast.Unary:
		if x.Op != "!" {
			return nil, 0, failAt(ErrPolicy, "restricted.unary-op", off)
		}
		if x.X == nil {
			return nil, 0, failAt(ErrSyntax, "restricted.syntax", off)
		}
		arg, h, fail := a.admitExpr(x.X, enclosingDepth+1)
		if fail != nil {
			return nil, 0, fail
		}
		totalH := h + 1
		if enclosingDepth+totalH > a.c.maxCompileDepth {
			return nil, 0, failAt(ErrLimit, "restricted.limit-compile-depth", off)
		}
		if fail := a.addExprNode(off, 0); fail != nil {
			return nil, 0, fail
		}
		return &rExpr{kind: rExprNot, offset: off, x: arg}, totalH, nil

	case ast.Binary:
		switch x.Op {
		case "??", "&&", "||", "==", "!=":
		default:
			return nil, 0, failAt(ErrPolicy, "restricted.binary-op", off)
		}
		if x.X == nil || x.Y == nil {
			return nil, 0, failAt(ErrSyntax, "restricted.syntax", off)
		}
		// Always admit both operands even for short-circuiting operators.
		lhs, hx, fail := a.admitExpr(x.X, enclosingDepth+1)
		if fail != nil {
			return nil, 0, fail
		}
		rhs, hy, fail := a.admitExpr(x.Y, enclosingDepth+1)
		if fail != nil {
			return nil, 0, fail
		}
		totalH := max(hx, hy) + 1
		if enclosingDepth+totalH > a.c.maxCompileDepth {
			return nil, 0, failAt(ErrLimit, "restricted.limit-compile-depth", off)
		}
		if fail := a.addExprNode(off, 0); fail != nil {
			return nil, 0, fail
		}
		return &rExpr{kind: rExprBinary, offset: off, strVal: x.Op, x: lhs, y: rhs}, totalH, nil

	case ast.Call:
		return nil, 0, failAt(ErrPolicy, "restricted.call", off)
	case ast.List:
		return nil, 0, failAt(ErrPolicy, "restricted.list-literal", off)
	case ast.Map:
		return nil, 0, failAt(ErrPolicy, "restricted.map-literal", off)
	case ast.Slice:
		return nil, 0, failAt(ErrPolicy, "restricted.slice", off)
	case ast.Ternary:
		return nil, 0, failAt(ErrPolicy, "restricted.ternary", off)
	case ast.Closure:
		return nil, 0, failAt(ErrPolicy, "restricted.closure", off)
	default:
		return nil, 0, failAt(ErrPolicy, "restricted.expr", off)
	}
}

func (a *admitter) admitLiteral(spelling string, off int) (*rExpr, *restrictedFail) {
	switch spelling {
	case "nil":
		if fail := a.addExprNode(off, 0); fail != nil {
			return nil, fail
		}
		return &rExpr{kind: rExprNil, offset: off}, nil
	case "true", "false":
		if fail := a.addExprNode(off, 0); fail != nil {
			return nil, fail
		}
		return &rExpr{kind: rExprBool, offset: off, boolVal: spelling == "true"}, nil
	case "":
		return nil, failAt(ErrSyntax, "restricted.syntax", off)
	}

	if fail := a.chargeWork(len(spelling)); fail != nil {
		return nil, fail
	}
	switch spelling[0] {
	case '\'', '"', '`':
		s, err := unquoteRestrictedString(spelling)
		if err != nil {
			return nil, failAt(ErrSyntax, "restricted.string-literal", off)
		}
		if fail := a.addExprNode(off, len(s)); fail != nil {
			return nil, fail
		}
		return &rExpr{kind: rExprString, offset: off, strVal: s}, nil
	}

	if len(spelling) > a.c.maxJSONNumberBytes {
		return nil, failAt(ErrLimit, "restricted.limit-number-bytes", off)
	}
	num, fail := parseStrictJSONNumber(spelling)
	if fail != nil {
		return nil, failAt(ErrSyntax, fail.reason, off)
	}
	if fail := a.addExprNode(off, 0); fail != nil {
		return nil, fail
	}
	if num.kind == rNumInt {
		return &rExpr{kind: rExprInt, offset: off, intVal: num.i}, nil
	}
	return &rExpr{kind: rExprFloat, offset: off, floatVal: num.f}, nil
}

func unquoteRestrictedString(s string) (string, error) {
	if s[0] != '\'' {
		return strconv.Unquote(s)
	}
	if len(s) < 2 || s[len(s)-1] != '\'' {
		return "", strconv.ErrSyntax
	}
	body := s[1 : len(s)-1]
	if !strings.ContainsRune(body, '\\') {
		return body, nil
	}
	var out strings.Builder
	out.Grow(len(body))
	for body != "" {
		r, wide, tail, err := strconv.UnquoteChar(body, '\'')
		if err != nil {
			return "", err
		}
		if wide {
			out.WriteRune(r)
		} else {
			out.WriteByte(byte(r))
		}
		body = tail
	}
	return out.String(), nil
}
