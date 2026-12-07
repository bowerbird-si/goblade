package goblade

import (
	"errors"
	"fmt"
	"go/token"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/render"
	"github.com/bowerbird-si/goblade/internal/value"
)

func coreDirective(name string) bool {
	switch name {
	case "extends", "extendsfirst", "include", "includeif", "includeisolated", "includefirst", "includewhen", "includeunless", "each",
		"yield", "parent", "stack", "props", "aware", "class", "style", "json", "js", "bool", "checked", "selected", "disabled", "readonly", "required",
		"lang", "choice", "break", "continue", "let", "code", "php", "verbatim", "unset", "use":
		return true
	}
	return false
}

func (v *viewRun) dispatch(op *ir.Op, f render.Frame) error {
	switch op.Kind {
	case ir.Slot:
		return v.captureSlot(op, f)
	case ir.Component:
		return v.renderComponent(op, f)
	case ir.Region:
		return v.renderRegion(op, f)
	}
	if d, ok := v.engine.cfg.directives[op.Name]; ok {
		return v.extension(op, f, d)
	}
	switch op.Name {
	case "extends", "extendsfirst":
		return nil
	case "section", "yield", "parent":
		return v.section(op, f)
	case "stack", "push", "prepend", "pushonce", "prependonce", "pushif", "once":
		return v.stackDirective(op, f)
	case "include", "includeif", "includeisolated", "includefirst", "includewhen", "includeunless":
		return v.include(op, f)
	case "each":
		return v.each(op, f)
	case "component", "componentfirst":
		return v.renderComponent(op, f)
	case "fragment":
		name, err := stringArg(f.Scope, op.Args[0])
		if err != nil {
			return err
		}
		if err = v.b.ChargeExpansion(1); err != nil {
			return err
		}
		c, err := v.capture(f.Scope.Child(), f, func(child render.Frame) error {
			if err := v.machine().Run(op.Body, child); err != nil {
				return err
			}
			return child.Output.ReserveRetained()
		})
		if err != nil {
			return err
		}
		if _, exists := v.fragments[name]; !exists {
			v.fragmentOrder = append(v.fragmentOrder, name)
		}
		if v.fragments == nil {
			v.fragments = make(map[string]render.Capture)
		}
		v.fragments[name] = c
		return f.Output.Append(c, true)
	case "props", "aware":
		return v.componentProps(op, f)
	case "unset":
		if op.Args[0].Kind != ast.Ident {
			return badType("@unset requires a binding name")
		}
		f.Scope.Unbind(op.Args[0].Value)
		return nil
	case "use":
		return v.use(op, f)
	case "class", "style":
		arg, err := f.Scope.EvalWithRecover(op.Args[0])
		if err != nil {
			return err
		}
		css, err := cssText(arg, op.Name == "style", v.b)
		if err != nil {
			return err
		}
		if err = f.Output.WriteText(op.Name + "=\""); err != nil {
			return err
		}
		escaped, err := value.Echo(value.Wrap(css), v.b, false)
		if err != nil {
			return err
		}
		if err = f.Output.WriteCharged(escaped); err != nil {
			return err
		}
		return f.Output.WriteText("\"")
	case "json", "js":
		return v.json(op, f)
	case "lang", "choice":
		return v.translation(op, f)
	case "checked", "selected", "disabled", "readonly", "required", "bool":
		ok, err := f.Scope.Test(op.Args[0])
		if err != nil {
			return err
		}
		if op.Name == "bool" {
			return f.Output.WriteText(strconv.FormatBool(ok))
		}
		if ok {
			return f.Output.WriteText(op.Name)
		}
		return nil
	default:
		return fmt.Errorf("%w: @%s requires a registered extension", ErrRender, op.Name)
	}
}

func (v *viewRun) translation(op *ir.Op, f render.Frame) error {
	s := f.Scope
	if op.Close == "endlang" {
		var replace value.Value
		if len(op.Args) != 0 {
			var err error
			replace, err = s.EvalWithRecover(op.Args[0])
			if err != nil {
				return err
			}
		}
		if err := s.StartTranslation(replace); err != nil {
			return err
		}
		body, err := v.capture(s.Child(), f, func(child render.Frame) error {
			return v.machine().Run(op.Body, child)
		})
		if err != nil {
			return err
		}
		text, err := s.EndTranslation(render.TrimSlot(body.Text))
		if err != nil {
			return err
		}
		return f.Output.WriteText(text)
	}
	var args [4]value.Value
	for i, arg := range op.Args {
		x, err := s.EvalWithRecover(arg)
		if err != nil {
			return err
		}
		args[i] = x
	}
	text, err := s.Translate(args[:len(op.Args)], op.Name == "choice")
	if err != nil {
		return err
	}
	return f.Output.WriteText(text)
}

func (v *viewRun) test(op *ir.Op, f render.Frame) (bool, error) {
	switch op.Name {
	case "if", "unless":
		ok, err := f.Scope.Test(op.Args[0])
		return ok != (op.Name == "unless"), err
	case "isset", "empty":
		for _, x := range op.Args {
			data, err := f.Scope.Probe(x)
			if err != nil {
				return false, err
			}
			if op.Name == "empty" {
				return value.IsEmpty(data), nil
			}
			if data.IsNil() {
				return false, nil
			}
		}
		return true, nil
	case "hassection", "sectionmissing", "hasstack":
		name, err := stringArg(f.Scope, op.Args[0])
		if err != nil {
			return false, err
		}
		if op.Name == "hasstack" {
			return v.stacks[name] != nil, nil
		}
		section, ok := v.getSection(name)
		if err = v.b.ChargeWork(len(section.Text)); err != nil {
			return false, err
		}
		has := ok && render.TrimSlot(section.Text) != "" && render.TrimSlot(section.Text) != "0"
		return has != (op.Name == "sectionmissing"), nil
	}
	predicate, negate := v.engine.condition(op.Name)
	if predicate == nil {
		return false, badType("unknown condition")
	}
	args, err := v.directiveArgs(op, f)
	if err != nil {
		return false, err
	}
	ctx := v.callback(op, f, args)
	defer ctx.gate.close()
	result, err := predicate(ctx)
	if canceled := v.b.CheckCancellation(); canceled != nil {
		return false, canceled
	}
	return result != negate, err
}

func stringValue(x value.Value) (string, error) {
	if x.Kind() != value.KindString {
		return "", badType("expected a string")
	}
	if s, ok := x.Unwrap().(string); ok {
		return s, nil
	}
	return reflect.ValueOf(x.Unwrap()).String(), nil
}

func stringArg(s *eval.Scope, x *ast.Expr) (string, error) {
	data, err := s.EvalWithRecover(x)
	if err != nil {
		return "", err
	}
	return stringValue(data)
}

func (v *viewRun) dataArg(s *eval.Scope, args []*ast.Expr, index int) (map[string]any, error) {
	if len(args) <= index {
		return nil, nil
	}
	x, err := s.EvalWithRecover(args[index])
	if err != nil {
		return nil, err
	}
	if x.IsNil() {
		return nil, nil
	}
	rows, err := value.Iter(x, v.b)
	if err != nil {
		return nil, err
	}
	if err = v.b.ChargeExpansion(len(rows)); err != nil {
		return nil, err
	}
	data := make(map[string]any, len(rows))
	for _, e := range rows {
		name, err := stringValue(e.Key)
		if err != nil {
			return nil, err
		}
		if err = v.b.ChargeWork(len(name)); err != nil {
			return nil, err
		}
		data[name] = e.Value.Unwrap()
	}
	return data, nil
}

func (v *viewRun) exists(name string) (bool, error) {
	if err := v.b.CheckCancellation(); err != nil {
		return false, err
	}
	if err := v.b.ChargeWork(len(name)); err != nil {
		return false, err
	}
	if err := ValidateViewName(name); err != nil {
		return false, err
	}
	if err := v.b.ChargeExpansion(1); err != nil {
		return false, err
	}
	return v.engine.viewExists(name), nil
}

func (v *viewRun) viewName(s *eval.Scope, arg *ast.Expr, first bool) (string, error) {
	if !first {
		return stringArg(s, arg)
	}
	x, err := s.EvalWithRecover(arg)
	if err != nil {
		return "", err
	}
	rows, err := value.Iter(x, v.b)
	if err != nil {
		return "", err
	}
	for _, e := range rows {
		key, err := stringValue(e.Value)
		if err != nil {
			return "", err
		}
		ok, err := v.exists(key)
		if err != nil {
			return "", err
		}
		if ok {
			return key, nil
		}
	}
	return "", &Error{Kind: ErrMissingView, Message: "none of the candidate views exists"}
}

func (v *viewRun) include(op *ir.Op, f render.Frame) error {
	return v.includeNamed(op, f, nil)
}

func (v *viewRun) includeNamed(op *ir.Op, f render.Frame, literal func(*ast.Expr) (string, error)) error {
	args := op.Args
	switch op.Name {
	case "includeunless", "includewhen":
		ok, err := f.Scope.Test(args[0])
		if err != nil {
			return err
		}
		if ok == (op.Name == "includeunless") {
			return nil
		}
		args = args[1:]
	}
	var key string
	var err error
	if literal == nil {
		key, err = v.viewName(f.Scope, args[0], op.Name == "includefirst")
	} else {
		key, err = literal(args[0])
	}
	if err != nil {
		return err
	}
	if op.Name == "includeif" {
		ok, err := v.exists(key)
		if err != nil || !ok {
			return err
		}
	}
	data, err := v.dataArg(f.Scope, args, 1)
	if err != nil {
		return err
	}
	scope := f.Scope
	if op.Name == "includeisolated" {
		scope = v.globals
	}
	c, err := v.view(key, scope, data, v.component)
	if err != nil {
		return v.callError(op.Open, err)
	}
	return f.Output.Append(c, true)
}

func (v *viewRun) each(op *ir.Op, f render.Frame) error {
	key, err := stringArg(f.Scope, op.Args[0])
	if err != nil {
		return err
	}
	x, err := f.Scope.EvalWithRecover(op.Args[1])
	if err != nil {
		return err
	}
	name, err := stringArg(f.Scope, op.Args[2])
	if err != nil {
		return err
	}
	rows, err := value.Iter(x, v.b)
	if err != nil {
		return err
	}
	if len(rows) == 0 && len(op.Args) == 4 {
		if literal, ok := eval.LiteralString(op.Args[3]); ok {
			if raw, found := strings.CutPrefix(literal, "raw|"); found {
				return f.Output.WriteText(raw)
			}
		}
		empty, err := stringArg(f.Scope, op.Args[3])
		if err != nil {
			return err
		}
		c, err := v.view(empty, v.globals, nil, v.component)
		if err != nil {
			return v.callError(op.Open, err)
		}
		return f.Output.Append(c, true)
	}
	for _, e := range rows {
		if err = v.b.ChargeWork(len(name)); err != nil {
			return err
		}
		c, err := v.view(key, v.globals, map[string]any{"key": e.Key.Unwrap(), name: e.Value.Unwrap()}, v.component)
		if err != nil {
			return v.callError(op.Open, err)
		}
		if err = f.Output.Append(c, true); err != nil {
			return err
		}
	}
	return nil
}

func (v *viewRun) json(op *ir.Op, f render.Frame) error {
	x, err := f.Scope.EvalWithRecover(op.Args[0])
	if err != nil {
		return err
	}
	js := op.Name == "js"
	flags := uint64(encode.BladeDefault)
	depth := uint64(encode.DefaultDepth)
	for i, a := range op.Args[1:] {
		x, err := f.Scope.EvalWithRecover(a)
		if err != nil {
			return err
		}
		r := reflect.ValueOf(x.Unwrap())
		var n uint64
		switch {
		case r.CanInt() && r.Int() >= 0:
			n = uint64(r.Int())
		case r.CanUint():
			n = r.Uint()
		default:
			return badType("JSON flags and depth must be nonnegative integers")
		}
		if i == 0 {
			flags = n
		} else {
			depth = n
		}
	}
	text, err := value.EncodeDepth(x, v.b, encode.JSONFlags(flags), js, true, int(min(depth, 1024)))
	if err != nil {
		// Blade's @json echoes json_encode's false result for serialization
		// errors unless JSON_THROW_ON_ERROR is set. Do not mask render limits.
		if !js && encode.JSONFlags(flags)&encode.ThrowOnError == 0 &&
			(errors.Is(err, encode.ErrDepth) || errors.Is(err, encode.ErrInvalidUTF8) ||
				errors.Is(err, encode.ErrNonFiniteFloat) || errors.Is(err, encode.ErrRecursion)) {
			return nil
		}
		return err
	}
	return f.Output.WriteCharged(text)
}

func cssText(x value.Value, style bool, b *budget.Budget) (string, error) {
	if x.Kind() == value.KindString {
		s, err := stringValue(x)
		if err != nil {
			return "", err
		}
		if err = b.ChargeWork(len(s)); err != nil {
			return "", err
		}
		if err = b.CheckOutput(len(s)); err != nil {
			return "", err
		}
		if style {
			return encode.FinishStyle(s), nil
		}
		return s, nil
	}
	var rows []value.Entry
	var err error
	switch x.Kind() {
	case value.KindNil, value.KindBool, value.KindInt, value.KindUint, value.KindFloat:
		if !x.IsNil() {
			rows = []value.Entry{{Key: value.Wrap(0), Value: x}}
		}
	default:
		rows, err = value.Iter(x, b)
		if err != nil {
			return "", err
		}
	}
	if err = b.ChargeWork(len(rows)); err != nil {
		return "", err
	}
	out := make([]encode.CSSEntry, 0, len(rows))
	size := 0
	for _, e := range rows {
		key := "0"
		if e.Key.Kind() == value.KindString {
			key, err = stringValue(e.Key)
			if err != nil {
				return "", err
			}
		}
		if err = b.ChargeWork(len(key)); err != nil {
			return "", err
		}
		entry := encode.CSSEntry{Key: key}
		text := key
		if encode.IsNumeric(key) {
			t, err := value.Display(e.Value, b)
			if err != nil {
				return "", err
			}
			text = t.String
			if e.Value.Kind() == value.KindBool {
				text = ""
				if value.IsTruthy(e.Value) {
					text = "1"
				}
			}
			entry.Text = text
		} else {
			entry.Enabled = value.IsTruthy(e.Value)
			if e.Value.Kind() == value.KindString && e.Value.Unwrap() == "0" {
				entry.Enabled = false
			}
			if !entry.Enabled {
				continue
			}
		}
		cost := len(text)
		if style {
			cost = len(strings.TrimRight(text, ";")) + 1
		}
		if len(out) > 0 {
			cost++
		}
		if err = b.CheckOutput(size + cost); err != nil {
			return "", err
		}
		if err = b.ChargeWork(cost); err != nil {
			return "", err
		}
		size += cost
		out = append(out, entry)
	}
	if style {
		return encode.StyleList(out...), nil
	}
	return encode.ClassList(out...), nil
}

func (v *viewRun) use(op *ir.Op, f render.Frame) error {
	// Go-first @use only aliases an existing evaluator namespace. It never imports native code.
	spelling := func(x *ast.Expr) (string, error) {
		if x.Kind == ast.Ident {
			return x.Value, nil
		}
		return stringArg(f.Scope, x)
	}
	name, err := spelling(op.Args[0])
	if err != nil {
		return err
	}
	alias := name
	if len(op.Args) > 1 {
		alias, err = spelling(op.Args[1])
		if err != nil {
			return err
		}
	}
	if !token.IsIdentifier(alias) || alias == "_" {
		return badType("invalid helper namespace alias")
	}
	if err = v.b.ChargeWork(len(name) + len(alias)); err != nil {
		return err
	}
	return f.Scope.AliasNamespace(name, alias)
}
