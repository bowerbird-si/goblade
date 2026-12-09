package codegen

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"go/format"
	"go/types"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/value"
)

func symbol(view string) string   { return "blade_" + sum([]byte(view))[:24] }
func fileName(view string) string { return symbol(view) + "_blade_gen.go" }

func registry(pkg string, views []string) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\n\npackage %s\nimport goblade %q\n", generatedHeader, pkg, importCore)
	b.WriteString("// Templates returns the compiled catalog in logical view order.\nfunc Templates() []goblade.CompiledTemplate { return []goblade.CompiledTemplate{\n")
	for _, view := range views {
		fmt.Fprintf(&b, "%s{},\n", symbol(view))
	}
	b.WriteString("} }\n\n// Option registers this catalog on a Goblade engine.\nfunc Option() goblade.Option {return goblade.WithCompiled(Templates()...)}\n")
	return format.Source(b.Bytes())
}

type emitter struct {
	models   models
	bindings map[string]types.Type
	imports  map[string]string
}

func generate(c Config, v *view, m models, rules buildRules) ([]byte, error) {
	e := emitter{models: m, bindings: m.bindings[v.key], imports: map[string]string{importCore: "goblade"}}
	name := symbol(v.key)
	var b, bodies bytes.Buffer
	fmt.Fprintf(&b, "type %s struct{}\n", name)
	fmt.Fprintf(&b, "func (%s) View() string {return %q}\nfunc (%s) Fingerprint() string {return %q}\n", name, v.key, name, v.fingerprint)
	fmt.Fprintf(&b, "func (%s) RenderCompiled(r *goblade.CompiledRuntime) error {return %s_0(r)}\n", name, name)
	fmt.Fprintf(&b, "func (%s) CompiledSource() goblade.CompiledSource {return goblade.CompiledSource{\n", name)
	fmt.Fprintf(&b, "Schema:%d, ParseDepth:%d, File:%q, Grammar:%q, VerifyTransforms:%t,\n", goblade.CompiledSchema, c.MaxParseDepth, v.file, v.grammar, rules.VerifyTransforms)
	fmt.Fprintf(&b, "Original:%q,\n", v.original)
	if v.original == v.text {
		b.WriteString("Text:") // Runtime derives it from Original when identical, including empty input.
		b.WriteString("\"\", SameText:true,\n")
	} else {
		fmt.Fprintf(&b, "Text:%q,\n", v.text)
	}
	if len(v.anchors) > 0 {
		b.WriteString("Anchors:[]goblade.CompiledAnchor{\n")
		for _, a := range v.anchors {
			fmt.Fprintf(&b, "{Generated:%d,Original:%d,Fixed:%t},\n", a.Generated, a.Original, a.Fixed)
		}
		b.WriteString("},\n")
	}
	if d := v.diagnostic; d != nil {
		fmt.Fprintf(&b, "Diagnostic:&goblade.CompiledDiagnostic{Offset:%d,Message:%q,Help:%q,Limit:%t},\n", d.Span.Start, d.Message, d.Help, d.Limit)
	} else {
		program, err := encodeProgram(v)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "Program:%q,\n", program)
	}
	b.WriteString("Blocks:[]func(*goblade.CompiledRuntime)error{\n")
	entries := map[*ir.Op]string{}
	if v.program != nil {
		i := 0
		v.program.Blocks(func(ops []ir.Op) bool {
			entries[&ops[0]] = fmt.Sprintf("%s_%d", name, i)
			i++
			return true
		})
	}
	blockFunc := func(ops []ir.Op) string {
		if len(ops) == 0 {
			return "nil"
		}
		return entries[&ops[0]]
	}
	blocks := 0
	var cands bytes.Buffer
	candNames := map[string]string{}
	candCount := 0
	if v.program != nil {
		var emitBlock func([]ir.Op, map[string]types.Type)
		emitBlock = func(ops []ir.Op, bindings map[string]types.Type) {
			if len(ops) == 0 {
				return
			}
			prevBindings := e.bindings
			e.bindings = bindings
			if blocks > 0 {
				fmt.Fprintf(&b, "%s_%d,\n", name, blocks)
			}
			fmt.Fprintf(&bodies, "func %s_%d(r *goblade.CompiledRuntime) error {\n", name, blocks)
			for i, op := range ops {
				var call string
				switch op.Kind {
				case ir.Text:
					call = fmt.Sprintf("TextOp(%d,%q)", i, op.Text)
				case ir.Echo:
					call = fmt.Sprintf("EchoOp(%d,%s)", i, e.expression(op.Args[0], ""))
				case ir.Loop:
					if op.Name == "foreach" || op.Name == "forelse" {
						otherwise := "nil"
						if len(op.Branches) > 0 {
							otherwise = blockFunc(op.Branches[0].Body)
						}
						call = fmt.Sprintf("ForeachOp(%d,%s,%s)", i, blockFunc(op.Body), otherwise)
					}
				case ir.Component:
					if op.Name != "dynamic-component" {
						cname, ok := candNames[op.Name]
						if !ok {
							cname = fmt.Sprintf("%s_c%d", name, candCount)
							candCount++
							candNames[op.Name] = cname
							args := []string{}
							for _, cv := range ir.ComponentViews(op.Name) {
								args = append(args, strconv.Quote(cv))
							}
							fmt.Fprintf(&cands, "var %s = []string{%s}\n", cname, strings.Join(args, ","))
						}
						call = fmt.Sprintf("StaticComponent(%d,%s)", i, cname)
					}
				case ir.Directive:
					index := -1
					switch op.Name {
					case "include", "includeif", "includeisolated":
						index = 0
					case "includewhen", "includeunless":
						index = 1
					}
					if index >= 0 && len(op.Args) > index && op.Args[index].Kind == ast.Literal {
						if key, ok := eval.LiteralString(op.Args[index]); ok {
							call = fmt.Sprintf("StaticInclude(%d,%q)", i, key)
						}
					}
				case ir.Conditional:
					if (op.Name == "if" || op.Name == "unless") && (len(op.Branches) == 0 || len(op.Branches) == 1 && op.Branches[0].Name == "else") {
						if x := e.expression(op.Args[0], "bool"); x != "nil" {
							call = fmt.Sprintf("IfOp(%d,%s)", i, x)
						}
					}
				}
				if call == "" {
					call = fmt.Sprintf("RunOp(%d)", i)
				}
				fmt.Fprintf(&bodies, "if err:=r.%s;err!=nil || r.Done() {return err}\n", call)
			}
			bodies.WriteString("return nil\n}\n")
			blocks++
			e.bindings = prevBindings
			for i := range ops {
				op := &ops[i]
				bodyBindings := e.foreachBindings(op, bindings)
				emitBlock(op.Body, bodyBindings)
				for _, branch := range op.Branches {
					emitBlock(branch.Body, bindings)
				}
				for _, attr := range op.Attributes {
					emitBlock(attr.Parts, bindings)
				}
			}
		}
		emitBlock(v.program.Ops, e.bindings)
	}
	if blocks == 0 {
		fmt.Fprintf(&bodies, "func %s_0(*goblade.CompiledRuntime) error {return nil}\n", name)
	}
	b.WriteString("},\n} }\n")
	var file bytes.Buffer
	fmt.Fprintf(&file, "%s\n\npackage %s\nimport (\n", generatedHeader, c.Package)
	for _, path := range keys(e.imports) {
		fmt.Fprintf(&file, "%s %q\n", e.imports[path], path)
	}
	file.WriteString(")\n")
	file.Write(cands.Bytes())
	file.Write(b.Bytes())
	file.Write(bodies.Bytes())
	return format.Source(file.Bytes())
}

func encodeProgram(v *view) ([]byte, error) {
	if utf8.ValidString(v.text) {
		return json.Marshal(v.tree)
	}
	var b bytes.Buffer
	b.WriteByte(0)
	err := gob.NewEncoder(&b).Encode(v.tree)
	return b.Bytes(), err
}

func (e *emitter) typeString(t types.Type) (string, bool) {
	if !spellable(t, e.models.outPath) {
		return "", false
	}
	isSafe := true
	imports := map[string]string{}
	s := types.TypeString(t, func(p *types.Package) string {
		k := p.Path()
		if k == e.models.outPath {
			return ""
		}
		if e.models.unsafe[k] || p.Name() == "main" || !importable(k, e.models.outPath) {
			isSafe = false
			return "invalid"
		}
		if a, ok := e.imports[k]; ok {
			return a
		}
		a := "model_" + sum([]byte(k))[:12]
		imports[k] = a
		return a
	})
	if isSafe {
		for path, alias := range imports {
			e.imports[path] = alias
		}
	}
	return s, isSafe
}

func scopeType(obj *types.TypeName, out string) bool {
	if p := obj.Pkg(); p != nil {
		return p.Scope().Lookup(obj.Name()) == obj && (obj.Exported() || p.Path() == out)
	}
	return obj.Parent() == types.Universe
}

func spellable(t types.Type, out string) bool {
	argsOK := func(args *types.TypeList, params *types.TypeParamList) bool {
		// A generic declaration itself is not a usable type.
		if args.Len() != params.Len() {
			return false
		}
		for i := 0; i < args.Len(); i++ {
			if !spellable(args.At(i), out) {
				return false
			}
		}
		return true
	}
	switch x := t.(type) {
	case *types.Named:
		return scopeType(x.Obj(), out) && argsOK(x.TypeArgs(), x.TypeParams())
	case *types.Alias:
		if x.Obj() == types.Universe.Lookup("any") {
			return true
		}
		return scopeType(x.Obj(), out) && argsOK(x.TypeArgs(), x.TypeParams()) && spellable(types.Unalias(x), out)
	case *types.Pointer:
		return spellable(x.Elem(), out)
	case *types.Slice:
		return spellable(x.Elem(), out)
	case *types.Array:
		return spellable(x.Elem(), out)
	case *types.Map:
		return spellable(x.Key(), out) && spellable(x.Elem(), out)
	case *types.Chan:
		return spellable(x.Elem(), out)
	case *types.Basic:
		// unsafe.Pointer is spelled with a package qualifier, but TypeString
		// doesn't call our qualifier for basic types.
		return x.Kind() != types.UnsafePointer && x.Kind() != types.Invalid && x.Info()&types.IsUntyped == 0
	case *types.Interface:
		return x.Empty()
	case *types.Signature:
		if x.Recv() != nil || x.TypeParams().Len() != 0 {
			return false
		}
		for i := 0; i < x.Params().Len(); i++ {
			if !spellable(x.Params().At(i).Type(), out) {
				return false
			}
		}
		for i := 0; i < x.Results().Len(); i++ {
			if !spellable(x.Results().At(i).Type(), out) {
				return false
			}
		}
		return true
	default:
		// Reject free type parameters and anonymous struct and non-empty
		// interface types rather than attempting to spell them.
		return false
	}
}

func importable(pkgPath, outPath string) bool {
	if pkgPath == "github.com/bowerbird-si/goblade/internal" || strings.HasPrefix(pkgPath, "github.com/bowerbird-si/goblade/internal/") {
		return false
	}
	parts := strings.Split(pkgPath, "/")
	lastInternal := -1
	for i, part := range parts {
		if part == "internal" {
			lastInternal = i
		}
	}
	if lastInternal < 0 {
		return true
	}
	if lastInternal == 0 || outPath == "" {
		return false
	}
	parent := strings.Join(parts[:lastInternal], "/")
	return outPath == parent || strings.HasPrefix(outPath, parent+"/")
}

func smallBoxedType(t types.Type) bool {
	sizes := types.SizesFor("gc", "amd64")
	if sizes == nil {
		return false
	}
	sz := sizes.Sizeof(t)
	return sz >= 0 && sz <= value.MaxBoxedFieldReceiverBytes
}

type expression struct {
	*emitter
	probe, steps strings.Builder
	next, depth  int
	hasCall      bool
}
type operand struct {
	value, kind string
	typ         types.Type
	addr        bool
	inSteps     bool
	constant    bool
}

func (e *emitter) expression(x *ast.Expr, want string) string {
	staged := map[string]string{}
	for path, name := range e.imports {
		staged[path] = name
	}
	copy := *e
	copy.imports = staged
	p := expression{emitter: &copy}
	o, ok := p.lowerExpr(x, want, want == "")
	if !ok || !canBoxReturn(o.typ) {
		return "nil"
	}
	e.imports = staged
	return "func(r *goblade.CompiledRuntime)(any,bool,error){\n" + p.probe.String() + p.steps.String() + "return " + o.value + ",true,nil\n}"
}

func (p *expression) temp() string { p.next++; return fmt.Sprintf("v%d", p.next) }

func (p *expression) step(x *ast.Expr, n int) {
	fmt.Fprintf(&p.steps, "if err:=r.ExprStep(%d,%d);err!=nil {return nil,false,err}\n", x.Span.Start, n)
}
func (p *expression) charge(x *ast.Expr, body string) {
	fmt.Fprintf(&p.steps, "r.ExpressionsAt(%d)\nif err:=%s;err!=nil {return nil,false,err}\n", x.Span.Start, body)
}
func (p *expression) guard(format string, args ...any) {
	fmt.Fprintf(&p.probe, "if "+format+" {return nil,false,nil}\n", args...)
}
func (p *expression) typed(v, k string) string {
	n := p.temp()
	fmt.Fprintf(&p.probe, "%s,ok:=%s.(%s)\n", n, v, k)
	p.guard("!ok")
	return n
}
func (p *expression) lookup(x *ast.Expr) string {
	v := p.temp()
	fmt.Fprintf(&p.probe, "%s,ok:=r.Lookup(%q)\n", v, x.Value)
	p.guard("!ok")
	p.step(x, len(x.Value))
	return v
}

// fieldReceiver guards the runtime type without copying an addressable struct
// or large boxed aggregate. When allowBoxed is false, only borrowed pointers
// are accepted so Go never allocates or zeroes a large local value on mismatch.
func (p *expression) fieldReceiver(x *ast.Expr, named, spelling string, ptr, allowBoxed bool) string {
	if ptr {
		v := p.typed(p.lookup(x), spelling)
		p.guard("%s==nil", v)
		return v
	}
	raw, borrowed, v := p.temp(), p.temp(), p.temp()
	fmt.Fprintf(&p.probe, "%s,%s,ok:=r.LookupFieldReceiver(%q)\n", raw, borrowed, x.Value)
	if !allowBoxed {
		p.guard("!ok || !%s", borrowed)
		fmt.Fprintf(&p.probe, "%s,ok:=%s.(*%s)\n", v, raw, named)
		p.guard("!ok")
		p.step(x, len(x.Value))
		return v
	}
	p.guard("!ok")
	copy := p.temp()
	fmt.Fprintf(&p.probe, "var %s *%s\nif %s {\n%s,ok=%s.(*%s)\n", v, named, borrowed, v, raw, named)
	p.guard("!ok")
	fmt.Fprintf(&p.probe, "} else {\n%s,ok:=%s.(%s)\n", copy, raw, named)
	p.guard("!ok")
	fmt.Fprintf(&p.probe, "%s=&%s\n}\n", v, copy)
	p.step(x, len(x.Value))
	return v
}

func literal(x *ast.Expr) (operand, bool) {
	if x == nil || x.Kind != ast.Literal {
		return operand{}, false
	}
	v, err := eval.NewScope(nil, eval.Options{}).EvalWithRecover(x)
	if err != nil {
		return operand{}, false
	}
	switch a := v.Unwrap().(type) {
	case nil:
		return operand{value: "nil"}, true
	case string:
		return operand{value: strconv.Quote(a), kind: "string", typ: types.Typ[types.String], constant: true}, true
	case bool:
		return operand{value: strconv.FormatBool(a), kind: "bool", typ: types.Typ[types.Bool], constant: true}, true
	case int:
		// Keep generated source valid on both 32- and 64-bit targets.
		if a < math.MinInt32 || a > math.MaxInt32 {
			return operand{}, false
		}
		return operand{value: strconv.Itoa(a), kind: "int", typ: types.Typ[types.Int], constant: true}, true
	case float64:
		if math.IsInf(a, 0) || math.IsNaN(a) {
			return operand{}, false
		}
		return operand{value: fmt.Sprintf("float64(%s)", strconv.FormatFloat(a, 'g', -1, 64)), kind: "float64", typ: types.Typ[types.Float64], constant: true}, true
	}
	return operand{}, false
}

func (p *expression) lower(x *ast.Expr, want string) (operand, bool) {
	return p.lowerExpr(x, want, false)
}

func (p *expression) lowerExpr(x *ast.Expr, want string, topOpt bool) (operand, bool) {
	if x == nil || p.next > 24 || p.depth >= 32 {
		return operand{}, false
	}
	p.depth++
	defer func() { p.depth-- }()
	switch x.Kind {
	case ast.Literal:
		o, ok := literal(x)
		if !ok || want != "" && o.kind != want {
			return operand{}, false
		}
		units := len(x.Value)
		switch x.Value {
		case "true", "false", "nil":
			units = 0
		}
		p.step(x, units)
		return o, true
	case ast.Ident:
		if x.Value == "_" || x.Value == "loop" {
			return operand{}, false
		}
		v := p.lookup(x)
		if want != "" {
			v = p.typed(v, want)
		}
		return operand{value: v, kind: want, typ: basicTypeForKind(want)}, true
	case ast.Group:
		p.step(x, 0)
		return p.lowerExpr(x.X, want, topOpt)
	case ast.Select, ast.Index:
		return p.selectValue(x, want, topOpt)
	case ast.Unary:
		if x.Op != "!" || want != "" && want != "bool" {
			return operand{}, false
		}
		p.step(x, 0)
		a, ok := p.lower(x.X, "bool")
		if !ok {
			return operand{}, false
		}
		p.charge(x, "r.ChargeWork(1)")
		return operand{value: "!" + a.value, kind: "bool", typ: types.Typ[types.Bool], inSteps: a.inSteps, constant: a.constant}, true
	case ast.Binary:
		return p.binary(x, want)
	case ast.Call:
		return p.lowerCall(x, want, topOpt)
	}
	return operand{}, false
}

func (p *expression) binary(x *ast.Expr, want string) (operand, bool) {
	p.step(x, 0)
	if x.Op == "??" {
		if l, ok := literal(x.X); ok {
			a, ok := p.lower(x.X, "")
			if !ok {
				return operand{}, false
			}
			if l.value == "nil" {
				return p.lower(x.Y, want)
			}
			return a, want == "" || a.kind == want
		}
		// On known non-nil scalar operands the right arm is never evaluated.
		k := p.kind(x.Y)
		if k == "" || want != "" && want != k {
			return operand{}, false
		}
		return p.lower(x.X, k)
	}
	if x.Op == "&&" || x.Op == "||" {
		if want != "" && want != "bool" {
			return operand{}, false
		}
		if x.X == nil || (x.X.Kind != ast.Ident && x.X.Kind != ast.Literal) || x.Y == nil || (x.Y.Kind != ast.Ident && x.Y.Kind != ast.Literal) {
			return operand{}, false
		}
		a, ok := p.lower(x.X, "bool")
		if !ok {
			return operand{}, false
		}
		// Probe only plain bindings, with no side effects. Budgeted evaluation
		// of the right operand is guarded by the Go short-circuit condition.
		test := a.value
		if x.Op == "||" {
			test = "!(" + test + ")"
		}
		fmt.Fprintf(&p.steps, "if %s {\n", test)
		b, ok := p.lower(x.Y, "bool")
		if !ok {
			return operand{}, false
		}
		p.steps.WriteString("}\n")
		return operand{value: "(" + a.value + " " + x.Op + " " + b.value + ")", kind: "bool", typ: types.Typ[types.Bool], inSteps: a.inSteps || b.inSteps, constant: a.constant && b.constant}, true
	}
	k := p.kind(x.X)
	if k == "" {
		k = p.kind(x.Y)
	}
	if k == "" {
		return operand{}, false
	}
	switch k {
	case "int", "string", "bool":
	default:
		return operand{}, false
	}
	comparison := strings.Contains(" == != < <= > >= ", " "+x.Op+" ")
	if k == "bool" && x.Op != "==" && x.Op != "!=" {
		return operand{}, false
	}
	if k == "string" && !comparison && x.Op != "+" {
		return operand{}, false
	}
	if k == "int" && !comparison && !strings.Contains(" + - * / % ", " "+x.Op+" ") {
		return operand{}, false
	}
	result := k
	if comparison {
		result = "bool"
	}
	if want != "" && want != result {
		return operand{}, false
	}
	a, ok := p.lower(x.X, k)
	if !ok {
		return operand{}, false
	}
	b, ok := p.lower(x.Y, k)
	if !ok {
		return operand{}, false
	}
	if k == "int" && a.constant && b.constant {
		// Keep Go constant overflow from turning valid dynamic code into a
		// compile error. The evaluator preserves arbitrary precision here.
		return operand{}, false
	}
	if !comparison && k == "int" {
		if a.inSteps || b.inSteps || p.hasCall || !atomicOperand(x.X) || !atomicOperand(x.Y) {
			return operand{}, false
		}
		// A Go runtime guard cannot make a constant zero divisor compile.
		// lower has already normalized grouped integer literals. Other
		// constant forms (such as unary or floating point zero) decline.
		if (x.Op == "/" || x.Op == "%") && b.constant && b.value == "0" {
			return operand{}, false
		}
		p.guard("!goblade.ValidIntOp(%s,%s,%q)", a.value, b.value, []rune(x.Op)[0])
	}
	if !comparison && k == "string" {
		p.charge(x, fmt.Sprintf("r.ChargeConcat(%d,%s,%s)", x.Span.Start, a.value, b.value))
	} else {
		p.charge(x, "r.ChargeWork(1)")
		if k == "string" {
			p.charge(x, fmt.Sprintf("r.ChargeWork(min(len(%s),len(%s)))", a.value, b.value))
		}
	}
	return operand{value: "(" + a.value + " " + x.Op + " " + b.value + ")", kind: result, typ: basicTypeForKind(result), inSteps: a.inSteps || b.inSteps, constant: a.constant && b.constant}, true
}

func basicTypeForKind(kind string) types.Type {
	switch kind {
	case "bool":
		return types.Typ[types.Bool]
	case "int":
		return types.Typ[types.Int]
	case "float64":
		return types.Typ[types.Float64]
	case "string":
		return types.Typ[types.String]
	default:
		return nil
	}
}

// Atomic operands never allocate or invoke a helper during speculative type
// and range guards. Computed expressions must apply their budget first.
func atomicOperand(x *ast.Expr) bool {
	for x != nil && x.Kind == ast.Group {
		x = x.X
	}
	if x == nil {
		return false
	}
	switch x.Kind {
	case ast.Ident, ast.Literal, ast.Select, ast.Index:
		return true
	}
	return false
}

func (p *expression) kind(x *ast.Expr) string {
	if x == nil {
		return ""
	}
	if o, ok := literal(x); ok {
		return o.kind
	}
	switch x.Kind {
	case ast.Ident:
		t := p.bindings[x.Value]
		if b, ok := t.(*types.Basic); ok {
			return b.Name()
		}
	case ast.Group:
		return p.kind(x.X)
	case ast.Unary:
		if x.Op == "!" {
			return "bool"
		}
	}
	return ""
}

func (p *expression) selectValue(x *ast.Expr, want string, topOpt bool) (operand, bool) {
	if x.X == nil {
		return operand{}, false
	}
	if x.Kind == ast.Select && x.Op == "?." && !topOpt {
		return operand{}, false
	}
	// Chained field selection on a non-Ident receiver (e.g. user.Profile.Name or user.Profile().Name).
	if x.Kind == ast.Select && x.X.Kind != ast.Ident {
		recv, ok := p.lowerExpr(x.X, "", topOpt)
		if !ok || recv.typ == nil {
			return operand{}, false
		}
		field, named, _, ptr, _, ok := p.field(recv.typ, x.Value)
		if !ok {
			return operand{}, false
		}
		p.step(x, 0)
		inSteps := recv.inSteps
		if ptr {
			if x.Op == "?." {
				fmt.Fprintf(&p.steps, "if %s==nil {return nil,true,nil}\n", recv.value)
				inSteps = true
			} else if inSteps || p.hasCall {
				fmt.Fprintf(&p.steps, "if %s==nil {return nil,false,goblade.ErrNilSelect()}\n", recv.value)
			} else {
				p.guard("%s==nil", recv.value)
			}
		}
		p.charge(x, fmt.Sprintf("goblade.ChargeField[%s](r,%q,%t)", named, x.Value, ptr))
		access := recv.value + "." + field.Name()
		actual := basic(field.Type())
		if want != "" && actual != want {
			return operand{}, false
		}
		return operand{value: access, kind: actual, typ: field.Type(), addr: ptr || recv.addr, inSteps: inSteps}, true
	}
	if x.X.Kind != ast.Ident || x.X.Value == "_" || x.X.Value == "loop" {
		return operand{}, false
	}
	p.step(x, 0)
	t := p.bindings[x.X.Value]
	var access, actual string
	var outType types.Type
	var outAddr, inSteps bool
	switch x.Kind {
	case ast.Select:
		if field, named, spelling, ptr, allowBoxed, ok := p.field(t, x.Value); ok {
			var v string
			if ptr && x.Op == "?." {
				v = p.typed(p.lookup(x.X), spelling)
				fmt.Fprintf(&p.steps, "if %s==nil {return nil,true,nil}\n", v)
				inSteps = true
			} else {
				v = p.fieldReceiver(x.X, named, spelling, ptr, allowBoxed)
			}
			access = v + "." + field.Name()
			outType = field.Type()
			actual = basic(outType)
			outAddr = ptr || !allowBoxed
			p.charge(x, fmt.Sprintf("goblade.ChargeField[%s](r,%q,%t)", named, x.Value, ptr))
			break
		}
		if x.Op == "?." {
			return operand{}, false
		}
		root := p.lookup(x.X)
		container := "map[string]any"
		if t != nil {
			if mt, ok := t.Underlying().(*types.Map); ok && basic(mt.Key()) == "string" {
				if s, safe := p.typeString(t); safe {
					container = s
					outType = mt.Elem()
					actual = basic(outType)
				} else {
					return operand{}, false
				}
			}
		}
		v := p.typed(root, container)
		n := p.temp()
		fmt.Fprintf(&p.probe, "%s,ok:=%s[%q]\n", n, v, x.Value)
		p.guard("!ok")
		p.charge(x, "r.ChargeWork(1)")
		p.charge(x, fmt.Sprintf("r.ChargeWork(%d)", len(x.Value)))
		access = n
	case ast.Index:
		if x.Op == "?." {
			return operand{}, false
		}
		root := p.lookup(x.X)
		key, ok := literal(x.Y)
		if !ok {
			return operand{}, false
		}
		if _, ok := p.lower(x.Y, key.kind); !ok {
			return operand{}, false
		}
		p.charge(x, "r.ChargeWork(1)")
		switch key.kind {
		case "string":
			container := "map[string]any"
			if t != nil {
				if mt, ok := t.Underlying().(*types.Map); ok && basic(mt.Key()) == "string" {
					if s, safe := p.typeString(t); safe {
						container = s
						outType = mt.Elem()
						actual = basic(outType)
					} else {
						return operand{}, false
					}
				}
			}
			n := p.temp()
			v := p.typed(root, container)
			fmt.Fprintf(&p.probe, "%s,ok:=%s[%s]\n", n, v, key.value)
			p.guard("!ok")
			p.charge(x, "r.ChargeWork(len("+key.value+"))")
			access = n
		case "int":
			container := "[]any"
			if t != nil {
				if st, ok := t.Underlying().(*types.Slice); ok {
					if s, safe := p.typeString(t); safe {
						container = s
						outType = st.Elem()
						actual = basic(outType)
						outAddr = true
					} else {
						return operand{}, false
					}
				}
			}
			v := p.typed(root, container)
			// Use a variable so invalid constant indices never escape into Go.
			n := p.temp()
			fmt.Fprintf(&p.probe, "%s:=%s\n", n, key.value)
			p.guard("%s<0 || %s>=len(%s)", n, n, v)
			access = v + "[" + n + "]"
		default:
			return operand{}, false
		}
	}
	if want != "" && actual != want {
		if actual != "" || inSteps {
			return operand{}, false
		}
		access = p.typed("any("+access+")", want)
		outType = basicTypeForKind(want)
	}
	return operand{value: access, kind: want, typ: outType, addr: outAddr, inSteps: inSteps}, true
}

func basic(t types.Type) string {
	if b, ok := t.(*types.Basic); ok {
		return b.Name()
	}
	return ""
}

func (p *expression) field(t types.Type, key string) (*types.Var, string, string, bool, bool, bool) {
	ptr := false
	if x, ok := t.(*types.Pointer); ok {
		t = x.Elem()
		ptr = true
	}
	n, ok := t.(*types.Named)
	if !ok || n.TypeParams().Len() != 0 || !scopeType(n.Obj(), p.models.outPath) {
		return nil, "", "", false, false, false
	}
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		return nil, "", "", false, false, false
	}
	var field *types.Var
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if !f.Exported() {
			continue
		}
		tag, _, _ := strings.Cut(reflect.StructTag(st.Tag(i)).Get("blade"), ",")
		if tag == "-" || (f.Name() != key && tag != key) {
			continue
		}
		if field != nil {
			return nil, "", "", false, false, false
		}
		if _, ok := f.Type().Underlying().(*types.Chan); ok {
			return nil, "", "", false, false, false
		}
		if b, ok := f.Type().Underlying().(*types.Basic); ok && b.Kind() == types.UnsafePointer {
			return nil, "", "", false, false, false
		}
		switch f.Type().Underlying().(type) {
		case *types.Struct, *types.Array:
			if !smallBoxedType(f.Type()) {
				return nil, "", "", false, false, false
			}
		}
		field = f
	}
	if field == nil {
		return nil, "", "", false, false, false
	}
	named, safe := p.typeString(n)
	full := named
	if ptr {
		full = "*" + named
	}
	return field, named, full, ptr, smallBoxedType(n), safe
}
