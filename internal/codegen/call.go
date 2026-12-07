package codegen

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/value"
)

func (e *emitter) inferIterable(x *ast.Expr, bindings map[string]types.Type) (keyType, elemType types.Type) {
	t := exprStaticType(x, bindings)
	if t == nil {
		return nil, nil
	}
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t = ptr.Elem()
	}
	switch u := t.Underlying().(type) {
	case *types.Slice:
		return types.Typ[types.Int], u.Elem()
	case *types.Array:
		return types.Typ[types.Int], u.Elem()
	case *types.Map:
		return u.Key(), u.Elem()
	}
	return nil, nil
}

func exprStaticType(x *ast.Expr, bindings map[string]types.Type) types.Type {
	for x != nil && x.Kind == ast.Group {
		x = x.X
	}
	if x == nil {
		return nil
	}
	switch x.Kind {
	case ast.Ident:
		return bindings[x.Value]
	case ast.Select:
		base := exprStaticType(x.X, bindings)
		if base == nil {
			return nil
		}
		if f := lookupStructField(base, x.Value); f != nil {
			return f.Type()
		}
	case ast.Call:
		if x.X != nil && x.X.Kind == ast.Select {
			recv := exprStaticType(x.X.X, bindings)
			if recv == nil || isSpecialMethodType(recv) || hasAnyStructField(recv, x.X.Value) {
				return nil
			}
			sel := types.NewMethodSet(recv).Lookup(nil, x.X.Value)
			if sel == nil {
				if _, isPtr := recv.Underlying().(*types.Pointer); !isPtr {
					sel = types.NewMethodSet(types.NewPointer(recv)).Lookup(nil, x.X.Value)
				}
			}
			if sel != nil && sel.Obj().Exported() {
				if sig, ok := sel.Obj().Type().(*types.Signature); ok && sig.Results().Len() >= 1 && sig.Results().Len() <= 2 {
					return sig.Results().At(0).Type()
				}
			}
		} else if x.X != nil && x.X.Kind == ast.Ident {
			if t := bindings[x.X.Value]; t != nil {
				if sig, ok := t.Underlying().(*types.Signature); ok && sig.Results().Len() >= 1 && sig.Results().Len() <= 2 {
					return sig.Results().At(0).Type()
				}
			}
		}
	}
	return nil
}

func (e *emitter) foreachBindings(op *ir.Op, bindings map[string]types.Type) map[string]types.Type {
	if op.Kind != ir.Loop || (op.Name != "foreach" && op.Name != "forelse") || len(op.Args) == 0 || len(op.Bindings) == 0 {
		return bindings
	}
	kType, vType := e.inferIterable(op.Args[0], bindings)
	if kType == nil && vType == nil {
		return bindings
	}
	child := maps.Clone(bindings)
	if child == nil {
		child = map[string]types.Type{}
	}
	if len(op.Bindings) == 2 && kType != nil && op.Bindings[0] != "_" {
		child[op.Bindings[0]] = kType
	}
	valName := op.Bindings[len(op.Bindings)-1]
	if vType != nil && valName != "_" {
		child[valName] = vType
	}
	return child
}

func lookupStructField(t types.Type, key string) *types.Var {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	var found *types.Var
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if !f.Exported() {
			continue
		}
		tag, _, _ := strings.Cut(reflect.StructTag(st.Tag(i)).Get("blade"), ",")
		if tag == "-" || (f.Name() != key && tag != key) {
			continue
		}
		if found != nil {
			return nil
		}
		found = f
	}
	return found
}

// hasAnyStructField reports whether t (peeling one pointer) has any exported
// field or blade alias (including promoted embedded fields) matching key.
func hasAnyStructField(t types.Type, key string) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	seen := map[types.Type]bool{}
	queue := []*types.Struct{st}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		for i := 0; i < cur.NumFields(); i++ {
			f := cur.Field(i)
			tag, _, _ := strings.Cut(reflect.StructTag(cur.Tag(i)).Get("blade"), ",")
			if !f.Exported() || tag == "-" {
				continue
			}
			if f.Name() == key || tag == key {
				return true
			}
			if f.Embedded() {
				ft := f.Type()
				if p, ok := ft.(*types.Pointer); ok {
					ft = p.Elem()
				}
				if sub, ok := ft.Underlying().(*types.Struct); ok {
					queue = append(queue, sub)
				}
			}
		}
	}
	return false
}

func isNamedType(t types.Type, pkgPath, name string) bool {
	if n, ok := t.(*types.Named); ok {
		obj := n.Obj()
		return obj != nil && obj.Name() == name && obj.Pkg() != nil && obj.Pkg().Path() == pkgPath
	}
	return false
}

func isSpecialMethodType(t types.Type) bool {
	base := t
	if p, ok := base.(*types.Pointer); ok {
		base = p.Elem()
	}
	return isNamedType(base, importCore, "HTML") ||
		isNamedType(base, importCore, "Slot") ||
		isNamedType(base, importCore, "AttributeBag") ||
		isNamedType(base, "github.com/bowerbird-si/laravel-go-format/carbon", "DateTime") ||
		isNamedType(base, importCore+"/internal/collections", "Collection")
}

func isContextType(t types.Type) bool {
	return isNamedType(t, "context", "Context")
}

func isErrorType(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

func forbiddenType(t types.Type) bool {
	if t == nil {
		return true
	}
	if _, ok := t.Underlying().(*types.Chan); ok {
		return true
	}
	if b, ok := t.Underlying().(*types.Basic); ok && b.Kind() == types.UnsafePointer {
		return true
	}
	return false
}

func validCallSignature(sig *types.Signature) (hasCtx, returnsErr bool, outType types.Type, ok bool) {
	if sig == nil || sig.TypeParams().Len() != 0 {
		return false, false, nil, false
	}
	res := sig.Results()
	if res.Len() < 1 || res.Len() > 2 {
		return false, false, nil, false
	}
	if res.Len() == 2 {
		if !isErrorType(res.At(1).Type()) {
			return false, false, nil, false
		}
		returnsErr = true
	}
	outType = res.At(0).Type()
	if forbiddenType(outType) {
		return false, false, nil, false
	}
	params := sig.Params()
	for i := 0; i < params.Len(); i++ {
		pt := params.At(i).Type()
		if isContextType(pt) {
			if i != 0 {
				return false, false, nil, false
			}
			hasCtx = true
			continue
		}
		if forbiddenType(pt) {
			return false, false, nil, false
		}
	}
	return hasCtx, returnsErr, outType, true
}

type methodMatch struct {
	name       string
	sig        *types.Signature
	recvNamed  string
	recvIsPtr  bool
	needsPtr   bool
	isIface    bool
	hasCtx     bool
	returnsErr bool
	outType    types.Type
	outKind    string
}

func (p *expression) lookupMethod(recvType types.Type, name string, canAddr bool) (methodMatch, bool) {
	if recvType == nil || isSpecialMethodType(recvType) || hasAnyStructField(recvType, name) {
		return methodMatch{}, false
	}
	var baseNamed *types.Named
	recvIsPtr := false
	isIface := false
	switch rt := recvType.(type) {
	case *types.Pointer:
		n, ok := rt.Elem().(*types.Named)
		if !ok || n.TypeParams().Len() != 0 || !scopeType(n.Obj(), p.models.outPath) {
			return methodMatch{}, false
		}
		baseNamed = n
		recvIsPtr = true
	case *types.Named:
		if rt.TypeParams().Len() != 0 || !scopeType(rt.Obj(), p.models.outPath) {
			return methodMatch{}, false
		}
		baseNamed = rt
		_, isIface = rt.Underlying().(*types.Interface)
	default:
		return methodMatch{}, false
	}
	// String-keyed map entries shadow methods on defined map types at runtime.
	if mt, ok := baseNamed.Underlying().(*types.Map); ok {
		if kb, ok := mt.Key().Underlying().(*types.Basic); ok && kb.Info()&types.IsString != 0 {
			return methodMatch{}, false
		}
	}

	sel := types.NewMethodSet(recvType).Lookup(nil, name)
	needsPtr := recvIsPtr
	if sel == nil && !recvIsPtr && !isIface && canAddr {
		sel = types.NewMethodSet(types.NewPointer(recvType)).Lookup(nil, name)
		if sel != nil {
			needsPtr = true
		}
	}
	if sel == nil || !sel.Obj().Exported() {
		return methodMatch{}, false
	}
	sig, ok := sel.Obj().Type().(*types.Signature)
	if !ok {
		return methodMatch{}, false
	}
	hasCtx, returnsErr, outType, valid := validCallSignature(sig)
	if !valid {
		return methodMatch{}, false
	}
	named, safe := p.typeString(baseNamed)
	if !safe {
		return methodMatch{}, false
	}
	return methodMatch{
		name:       name,
		sig:        sig,
		recvNamed:  named,
		recvIsPtr:  recvIsPtr || needsPtr,
		needsPtr:   needsPtr,
		isIface:    isIface,
		hasCtx:     hasCtx,
		returnsErr: returnsErr,
		outType:    outType,
		outKind:    basic(outType),
	}, true
}

func (p *expression) lowerCall(x *ast.Expr, want string, topOpt bool) (operand, bool) {
	if x.X == nil {
		return operand{}, false
	}
	// Builtin len/count fast path.
	if x.X.Kind == ast.Ident && (x.X.Value == "len" || x.X.Value == "count") && len(x.Args) == 1 && (want == "" || want == "int") {
		if atomicOperand(x.Args[0]) {
			p.step(x, 0)
			fmt.Fprintf(&p.probe, "if r.HasBinding(%q) {return nil,false,nil}\n", x.X.Value)
			p.step(x.X, len(x.X.Value))
			p.charge(x, "r.ChargeWork(1)") // s.slots(1, 128)
			a, ok := p.lower(x.Args[0], "string")
			if ok {
				p.charge(x, fmt.Sprintf("r.LenCall(%d)", x.Span.Start))
				return operand{value: "len(" + a.value + ")", kind: "int", typ: types.Typ[types.Int], inSteps: a.inSteps}, true
			}
		}
		return operand{}, false
	}

	// Direct Go method call: recv.Method(args...) or recv?.Method(args...).
	if x.X.Kind == ast.Select {
		return p.lowerMethodCall(x, want, topOpt)
	}

	// Direct Go function call from binding: fn(args...).
	if x.X.Kind == ast.Ident && x.X.Value != "_" && x.X.Value != "loop" {
		return p.lowerFuncCall(x, want)
	}
	return operand{}, false
}

func (p *expression) lowerMethodCall(x *ast.Expr, want string, topOpt bool) (operand, bool) {
	sel := x.X
	optional := sel.Op == "?."
	if optional && !topOpt {
		return operand{}, false
	}

	// Lower receiver expression.
	recvNode := sel.X
	for recvNode != nil && recvNode.Kind == ast.Group {
		recvNode = recvNode.X
	}
	if recvNode == nil {
		return operand{}, false
	}

	var recvOp operand
	var m methodMatch
	var ok bool

	if recvNode.Kind == ast.Ident && recvNode.Value != "_" && recvNode.Value != "loop" {
		rt := p.bindings[recvNode.Value]
		m, ok = p.lookupMethod(rt, sel.Value, true)
		if !ok {
			return operand{}, false
		}
		if !p.arityMatches(m.sig, m.hasCtx, len(x.Args)) {
			return operand{}, false
		}
		switch {
		case m.isIface:
			raw := p.lookup(recvNode)
			v := p.typed(raw, m.recvNamed)
			if optional {
				fmt.Fprintf(&p.steps, "if goblade.IsNilReceiver(%s) {return nil,true,nil}\n", v)
			} else {
				p.guard("goblade.IsNilReceiver(%s)", v)
			}
			recvOp = operand{value: v, typ: rt}
		case m.recvIsPtr && !m.needsPtr:
			// Receiver binding is *T, value-receiver method.
			raw := p.lookup(recvNode)
			v := p.typed(raw, "*"+m.recvNamed)
			if optional {
				fmt.Fprintf(&p.steps, "if %s==nil {return nil,true,nil}\n", v)
			} else {
				p.guard("%s==nil", v)
			}
			recvOp = operand{value: v, typ: rt}
		case isPointerType(rt):
			// Receiver binding is *T, pointer-receiver method.
			raw := p.lookup(recvNode)
			v := p.typed(raw, "*"+m.recvNamed)
			if optional {
				fmt.Fprintf(&p.steps, "if %s==nil {return nil,true,nil}\n", v)
			} else {
				p.guard("%s==nil", v)
			}
			recvOp = operand{value: v, typ: rt}
		default:
			// Receiver binding is value T (struct or defined type).
			// If the method requires *T, copy from the borrowed read-only pointer
			// into a render-local temporary so pointer-receiver methods never
			// mutate shared read-only host data across concurrent renders.
			if m.needsPtr && !smallBoxedType(rt) {
				return operand{}, false
			}
			allowBoxed := !m.needsPtr && smallBoxedType(rt)
			v := p.fieldReceiver(recvNode, m.recvNamed, m.recvNamed, false, allowBoxed)
			if m.needsPtr {
				cp := p.temp()
				fmt.Fprintf(&p.steps, "%s:=*%s\n", cp, v)
				recvOp = operand{value: cp, typ: rt, inSteps: true}
			} else {
				recvOp = operand{value: v, typ: rt}
			}
		}
	} else {
		// Chained receiver: e.g. user.Profile.FullName() or user.Profile().FullName().
		recvOp, ok = p.lowerExpr(recvNode, "", topOpt)
		if !ok || recvOp.typ == nil {
			return operand{}, false
		}
		canAddr := recvOp.addr
		m, ok = p.lookupMethod(recvOp.typ, sel.Value, canAddr)
		if !ok {
			return operand{}, false
		}
		if !p.arityMatches(m.sig, m.hasCtx, len(x.Args)) {
			return operand{}, false
		}
		if isPointerType(recvOp.typ) {
			if optional {
				fmt.Fprintf(&p.steps, "if %s==nil {return nil,true,nil}\n", recvOp.value)
			} else if recvOp.inSteps || p.hasCall {
				fmt.Fprintf(&p.steps, "if %s==nil {return nil,false,goblade.ErrNilSelect()}\n", recvOp.value)
			} else {
				p.guard("%s==nil", recvOp.value)
			}
		} else if m.isIface {
			if optional {
				fmt.Fprintf(&p.steps, "if goblade.IsNilReceiver(%s) {return nil,true,nil}\n", recvOp.value)
			} else if recvOp.inSteps || p.hasCall {
				fmt.Fprintf(&p.steps, "if goblade.IsNilReceiver(%s) {return nil,false,goblade.ErrNilSelect()}\n", recvOp.value)
			} else {
				p.guard("goblade.IsNilReceiver(%s)", recvOp.value)
			}
		} else if m.needsPtr {
			if !smallBoxedType(recvOp.typ) {
				return operand{}, false
			}
			cp := p.temp()
			fmt.Fprintf(&p.steps, "%s:=%s\n", cp, recvOp.value)
			recvOp.value = cp
			recvOp.inSteps = true
		}
	}

	if want != "" && m.outKind != want {
		return operand{}, false
	}

	p.step(x, 0)
	p.step(sel, 0)
	p.charge(sel, fmt.Sprintf("goblade.ChargeMethod[%s](r,%q,%t)", m.recvNamed, m.name, m.recvIsPtr))
	if len(x.Args) > 0 {
		p.charge(x, fmt.Sprintf("r.ChargeWork(%d)", len(x.Args)))
	}

	argExprs, ok := p.lowerCallArgs(x.Args, m.sig, m.hasCtx)
	if !ok {
		return operand{}, false
	}

	p.hasCall = true
	p.charge(x, fmt.Sprintf("r.EnterCall(%d,%d)", x.Span.Start, len(x.Args)))
	res := p.temp()
	callCode := fmt.Sprintf("%s.%s(%s)", recvOp.value, m.name, strings.Join(argExprs, ","))
	if m.returnsErr {
		errVar := p.temp()
		fmt.Fprintf(&p.steps, "%s,%s:=%s\nr.LeaveCall()\nif %s!=nil {return nil,false,%s}\n", res, errVar, callCode, errVar, errVar)
	} else {
		fmt.Fprintf(&p.steps, "%s:=%s\nr.LeaveCall()\n", res, callCode)
	}
	return operand{value: res, kind: m.outKind, typ: m.outType, inSteps: true}, true
}

func (p *expression) lowerFuncCall(x *ast.Expr, want string) (operand, bool) {
	t := p.bindings[x.X.Value]
	if t == nil {
		return operand{}, false
	}
	sig, ok := t.Underlying().(*types.Signature)
	if !ok {
		return operand{}, false
	}
	hasCtx, returnsErr, outType, valid := validCallSignature(sig)
	if !valid || !p.arityMatches(sig, hasCtx, len(x.Args)) {
		return operand{}, false
	}
	outKind := basic(outType)
	if want != "" && outKind != want {
		return operand{}, false
	}
	fnSpelling, safe := p.typeString(t)
	if !safe {
		return operand{}, false
	}
	raw := p.lookup(x.X)
	fnVar := p.typed(raw, fnSpelling)
	p.guard("%s==nil", fnVar)

	p.step(x, 0)
	if len(x.Args) > 0 {
		p.charge(x, fmt.Sprintf("r.ChargeWork(%d)", len(x.Args)))
	}
	argExprs, ok := p.lowerCallArgs(x.Args, sig, hasCtx)
	if !ok {
		return operand{}, false
	}

	p.hasCall = true
	p.charge(x, fmt.Sprintf("r.EnterCall(%d,%d)", x.Span.Start, len(x.Args)))
	res := p.temp()
	callCode := fmt.Sprintf("%s(%s)", fnVar, strings.Join(argExprs, ","))
	if returnsErr {
		errVar := p.temp()
		fmt.Fprintf(&p.steps, "%s,%s:=%s\nr.LeaveCall()\nif %s!=nil {return nil,false,%s}\n", res, errVar, callCode, errVar, errVar)
	} else {
		fmt.Fprintf(&p.steps, "%s:=%s\nr.LeaveCall()\n", res, callCode)
	}
	return operand{value: res, kind: outKind, typ: outType, inSteps: true}, true
}

func (p *expression) arityMatches(sig *types.Signature, hasCtx bool, argc int) bool {
	offset := 0
	if hasCtx {
		offset = 1
	}
	n := sig.Params().Len() - offset
	if sig.Variadic() {
		return argc >= n-1
	}
	return argc == n
}

func (p *expression) lowerCallArgs(args []*ast.Expr, sig *types.Signature, hasCtx bool) ([]string, bool) {
	offset := 0
	var out []string
	if hasCtx {
		offset = 1
		out = append(out, "r.Context()")
	}
	paramCount := sig.Params().Len() - offset
	for i, arg := range args {
		var pt types.Type
		if sig.Variadic() && i >= paramCount-1 {
			pt = sig.Params().At(sig.Params().Len() - 1).Type().Underlying().(*types.Slice).Elem()
		} else {
			pt = sig.Params().At(i + offset).Type()
		}
		expr, ok := p.lowerArg(arg, pt)
		if !ok {
			return nil, false
		}
		out = append(out, expr)
	}
	return out, true
}

func (p *expression) lowerArg(arg *ast.Expr, pt types.Type) (string, bool) {
	for arg != nil && arg.Kind == ast.Group {
		p.step(arg, 0)
		arg = arg.X
	}
	if arg == nil {
		return "", false
	}
	// Empty interface (any): accept any lowered expression.
	if iface, ok := pt.Underlying().(*types.Interface); ok && iface.Empty() {
		o, ok := p.lowerExpr(arg, "", false)
		if !ok {
			return "", false
		}
		return o.value, true
	}
	// Literal fitted to target Go parameter type.
	if arg.Kind == ast.Literal {
		return p.lowerLiteralForType(arg, pt)
	}
	// General expression: lower with known type if possible.
	bname := basic(pt)
	o, ok := p.lowerExpr(arg, bname, false)
	if !ok {
		return "", false
	}
	if bname != "" && o.kind == bname {
		return o.value, true
	}
	if o.typ != nil && types.AssignableTo(o.typ, pt) {
		return o.value, true
	}
	if o.typ == nil && o.kind == "" && !o.inSteps {
		s, safe := p.typeString(pt)
		if !safe {
			return "", false
		}
		return p.typed(o.value, s), true
	}
	return "", false
}

func (p *expression) lowerLiteralForType(arg *ast.Expr, pt types.Type) (string, bool) {
	o, ok := literal(arg)
	if !ok {
		return "", false
	}
	units := len(arg.Value)
	switch arg.Value {
	case "true", "false", "nil":
		units = 0
	}
	if o.value == "nil" {
		switch pt.Underlying().(type) {
		case *types.Pointer, *types.Slice, *types.Map, *types.Interface, *types.Signature:
			s, safe := p.typeString(pt)
			if !safe {
				return "", false
			}
			p.step(arg, units)
			return fmt.Sprintf("(%s)(nil)", s), true
		}
		return "", false
	}
	b, isBasic := pt.Underlying().(*types.Basic)
	if !isBasic {
		return "", false
	}
	spelling, safe := p.typeString(pt)
	if !safe {
		return "", false
	}
	switch {
	case b.Info()&types.IsString != 0 && o.kind == "string":
		p.step(arg, units)
		if spelling == "string" {
			return o.value, true
		}
		return fmt.Sprintf("%s(%s)", spelling, o.value), true
	case b.Info()&types.IsBoolean != 0 && o.kind == "bool":
		p.step(arg, units)
		if spelling == "bool" {
			return o.value, true
		}
		return fmt.Sprintf("%s(%s)", spelling, o.value), true
	case b.Info()&types.IsInteger != 0 && o.kind == "int":
		n, err := strconv.ParseInt(o.value, 10, 64)
		if err != nil || !intFitsBasic(n, b.Kind()) {
			return "", false
		}
		p.step(arg, units)
		if spelling == "int" {
			return o.value, true
		}
		return fmt.Sprintf("%s(%s)", spelling, o.value), true
	case b.Info()&types.IsFloat != 0 && (o.kind == "int" || o.kind == "float64"):
		var f float64
		if o.kind == "int" {
			n, err := strconv.ParseInt(o.value, 10, 64)
			if err != nil {
				return "", false
			}
			f = float64(n)
		} else {
			c := constant.MakeFromLiteral(arg.Value, token.FLOAT, 0)
			if c.Kind() == constant.Unknown {
				raw := strings.TrimSuffix(strings.TrimPrefix(o.value, "float64("), ")")
				v, err := strconv.ParseFloat(raw, 64)
				if err != nil {
					return "", false
				}
				f = v
			} else {
				f, _ = constant.Float64Val(c)
			}
		}
		if math.IsInf(f, 0) || math.IsNaN(f) || (b.Kind() == types.Float32 && math.IsInf(float64(float32(f)), 0)) {
			return "", false
		}
		p.step(arg, units)
		return fmt.Sprintf("%s(%s)", spelling, strconv.FormatFloat(f, 'g', -1, 64)), true
	}
	return "", false
}

func intFitsBasic(n int64, k types.BasicKind) bool {
	switch k {
	case types.Int:
		return n >= math.MinInt32 && n <= math.MaxInt32
	case types.Int8:
		return n >= math.MinInt8 && n <= math.MaxInt8
	case types.Int16:
		return n >= math.MinInt16 && n <= math.MaxInt16
	case types.Int32:
		return n >= math.MinInt32 && n <= math.MaxInt32
	case types.Int64:
		return true
	case types.Uint, types.Uint32, types.Uintptr:
		return n >= 0 && n <= math.MaxInt32
	case types.Uint8:
		return n >= 0 && n <= math.MaxUint8
	case types.Uint16:
		return n >= 0 && n <= math.MaxUint16
	case types.Uint64:
		return n >= 0
	}
	return false
}

func isPointerType(t types.Type) bool {
	_, ok := t.(*types.Pointer)
	return ok
}

func canBoxReturn(t types.Type) bool {
	if t == nil {
		return true
	}
	switch t.Underlying().(type) {
	case *types.Struct, *types.Array:
		return smallBoxedType(t)
	}
	return true
}

var _ = value.MaxBoxedFieldReceiverBytes
