package goblade

import (
	"slices"

	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/render"
	"github.com/bowerbird-si/goblade/internal/value"
)

func (v *viewRun) section(op *ir.Op, f render.Frame) error {
	if op.Name == "parent" {
		return f.Output.Parent()
	}
	name, err := stringArg(f.Scope, op.Args[0])
	if err != nil {
		return err
	}
	if err = v.b.ChargeWork(len(name)); err != nil {
		return err
	}
	if op.Name == "yield" {
		var fallback value.Value
		if len(op.Args) > 1 {
			fallback, err = f.Scope.EvalWithRecover(op.Args[1])
			if err != nil {
				return err
			}
		}
		if c, ok := v.getSection(name); ok {
			normalized, err := render.NormalizeEscapedParent(v.b, c)
			if err != nil {
				return err
			}
			return f.Output.WriteText(normalized)
		}
		out, err := value.Echo(fallback, v.b, false)
		if err != nil {
			return err
		}
		out, err = render.NormalizeEscapedParentText(v.b, out)
		if err != nil {
			return err
		}
		return f.Output.WriteCharged(out)
	}
	if err = v.b.ChargeExpansion(1); err != nil {
		return err
	}
	var body render.Capture
	if len(op.Args) == 2 {
		body.Text, err = f.Scope.Echo(op.Args[1], false)
	} else {
		body, err = v.body(op, f)
	}
	if err != nil {
		return err
	}
	body, err = v.updateSection(name, func(prior render.Capture, exists bool, shared bool) (render.Capture, error) {
		if !exists {
			return body, nil
		}
		switch op.Close {
		case "append":
			if err := v.b.ChargeWork(len(prior.Text)); err != nil {
				return render.Capture{}, err
			}
			if err := v.b.ChargeRetainedOutput(len(prior.Text)); err != nil {
				return render.Capture{}, err
			}
			out := render.NewOutput(v.b)
			defer out.Close()
			if err := out.Append(prior, !shared); err != nil {
				return render.Capture{}, err
			}
			if err := out.Append(body, true); err != nil {
				return render.Capture{}, err
			}
			return out.Capture()
		case "overwrite":
			return body, nil
		default:
			if len(prior.Parents) > 0 && len(prior.Text) > 0 {
				if err := v.b.ChargeWork(len(prior.Text)); err != nil {
					return render.Capture{}, err
				}
				if err := v.b.ChargeRetainedOutput(len(prior.Text)); err != nil {
					return render.Capture{}, err
				}
				if shared {
					if err := v.b.ChargeOutput(len(prior.Text)); err != nil {
						return render.Capture{}, err
					}
				}
			}
			return render.Substitute(v.b, prior, body)
		}
	})
	if err != nil {
		return err
	}
	if op.Close == "show" {
		normalized, err := render.NormalizeEscapedParent(v.b, body)
		if err != nil {
			return err
		}
		return f.Output.WriteText(normalized)
	}
	return nil
}

type onceKey struct {
	explicit   string
	view, file string
	hash       [32]byte
	at         int
}

type stackGroup struct {
	depth  int
	chunks []render.Capture
}

type stack struct {
	push, prepend []stackGroup
}

func (v *viewRun) stackDirective(op *ir.Op, f render.Frame) error {
	args := op.Args
	if op.Name == "once" {
		found, err := v.claim(op, f, 0)
		if err != nil || !found {
			return err
		}
		f.Scope = f.Scope.Child()
		return v.machine().Run(op.Body, f)
	}
	body := op.Body
	if op.Name == "pushif" {
		ok, err := f.Scope.Test(args[0])
		if err != nil {
			return err
		}
		args = args[1:]
		if !ok {
			for _, branch := range op.Branches {
				args = branch.Args
				if branch.Name == "elsepushif" {
					ok, err = f.Scope.Test(args[0])
					if err != nil {
						return err
					}
					args = args[1:]
					if !ok {
						continue
					}
				}
				if len(args) == 0 {
					args = op.Args[1:]
				}
				body, ok = branch.Body, true
				break
			}
			if !ok {
				return nil
			}
		}
	}
	name, err := stringArg(f.Scope, args[0])
	if err != nil {
		return err
	}
	if err = v.b.ChargeWork(len(name)); err != nil {
		return err
	}
	s := v.stacks[name]
	if op.Name == "stack" {
		var fallback value.Value
		if len(args) > 1 {
			fallback, err = f.Scope.EvalWithRecover(args[1])
			if err != nil {
				return err
			}
		}
		if s == nil {
			out, err := value.EchoWithEncoding(fallback, v.b, false, !v.engine.cfg.withoutDoubleEncoding)
			if err != nil {
				return err
			}
			return f.Output.WriteCharged(out)
		}
		for _, g := range slices.Backward(s.prepend) {
			for _, c := range slices.Backward(g.chunks) {
				if err = f.Output.Append(c, false); err != nil {
					return err
				}
			}
		}
		for _, g := range s.push {
			for _, c := range g.chunks {
				if err = f.Output.Append(c, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if op.Name == "pushonce" || op.Name == "prependonce" {
		ok, err := v.claim(op, f, 1)
		if err != nil || !ok {
			return err
		}
	}
	if err = v.b.ChargeExpansion(1); err != nil {
		return err
	}
	var c render.Capture
	if (op.Name == "push" || op.Name == "prepend") && len(args) == 2 {
		c.Text, err = f.Scope.Echo(args[1], false)
	} else {
		c, err = v.capture(f.Scope.Child(), f, func(child render.Frame) error { return v.machine().Run(body, child) })
	}
	if err != nil {
		return err
	}
	// The body might have created the stack before the outer capture finished.
	s = v.stacks[name]
	if s == nil {
		s = &stack{}
		if v.stacks == nil {
			v.stacks = make(map[string]*stack)
		}
		v.stacks[name] = s
	}
	groups := &s.push
	if op.Name == "prepend" || op.Name == "prependonce" {
		groups = &s.prepend
	}
	for i := range *groups {
		if err = v.b.ChargeWork(1); err != nil {
			return err
		}
		g := &(*groups)[i]
		if g.depth == v.depth {
			g.chunks = append(g.chunks, c)
			return nil
		}
	}
	*groups = append(*groups, stackGroup{v.depth, []render.Capture{c}})
	return nil
}

func (v *viewRun) claim(op *ir.Op, f render.Frame, index int) (bool, error) {
	key := onceKey{view: v.p.key.view, file: v.p.key.file, hash: v.p.key.hash, at: op.Open.Start}
	if len(op.Args) > index {
		x, err := f.Scope.EvalWithRecover(op.Args[index])
		if err != nil {
			return false, err
		}
		if x.Kind() != value.KindString && x.Kind() != value.KindInt && x.Kind() != value.KindUint {
			return false, badType("once key must be a string or integer")
		}
		idText, err := value.Display(x, v.b)
		if err != nil {
			return false, err
		}
		id := idText.String
		if err = v.b.ChargeWork(len(id)); err != nil {
			return false, err
		}
		key = onceKey{explicit: id}
	}
	if v.once[key] {
		return false, nil
	}
	if err := v.b.ChargeExpansion(1); err != nil {
		return false, err
	}
	if v.once == nil {
		v.once = make(map[onceKey]bool)
	}
	v.once[key] = true
	return true, nil
}
