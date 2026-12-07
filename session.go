package goblade

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/render"
	"github.com/bowerbird-si/goblade/internal/span"
)

type session struct {
	repanic                     bool
	stats                       *CompiledStats
	engine                      *Engine
	ctx                         context.Context
	b                           *budget.Budget
	root, globals               *eval.Scope
	state                       *RenderState
	sections, fragments         map[string]render.Capture
	sectionOrder, fragmentOrder []string
	stacks                      map[string]*stack
	once                        map[onceKey]bool
	region                      *activeRegion
	depth                       int
}

type viewRun struct {
	*session
	p         *compiledView
	component *componentFrame
	slots     *slotCapture
}

func newSession(e *Engine, ctx context.Context, p preparedRender, state *RenderState, repanic bool) *session {
	if state == nil {
		state = &RenderState{}
	}
	return &session{engine: e, repanic: repanic, ctx: ctx, b: p.budget, root: p.scope, globals: p.globals, state: state}
}

func (s *session) getSection(name string) (render.Capture, bool) {
	if s.state != nil && s.state.sharedSections {
		return s.state.getSection(name)
	}
	c, ok := s.sections[name]
	return c, ok
}

func (s *session) updateSection(name string, fn func(prior render.Capture, exists bool, shared bool) (render.Capture, error)) (render.Capture, error) {
	if s.state != nil && s.state.sharedSections {
		return s.state.updateSection(name, s.engine.cfg.limits.maxOutputBytes, func(prior render.Capture, exists bool) (render.Capture, error) {
			return fn(prior, exists, true)
		})
	}
	prior, exists := s.sections[name]
	next, err := fn(prior, exists, false)
	if err != nil {
		return render.Capture{}, err
	}
	if !exists {
		s.sectionOrder = append(s.sectionOrder, name)
	}
	if s.sections == nil {
		s.sections = make(map[string]render.Capture)
	}
	s.sections[name] = next
	return next, nil
}

func (s *session) enter() error {
	if err := s.b.CheckCancellation(); err != nil {
		return err
	}
	if err := s.b.ChargeExpansion(1); err != nil {
		return err
	}
	if err := s.b.ChargeWork(1); err != nil {
		return err
	}
	return s.b.PushDepth()
}

func (s *session) view(key string, scope *eval.Scope, data map[string]any, c *componentFrame) (render.Capture, error) {
	return s.load(key, scope, data, c, nil)
}

func (s *session) load(key string, scope *eval.Scope, data map[string]any, c *componentFrame, selection *RegionSelection) (render.Capture, error) {
	if err := s.enter(); err != nil {
		return render.Capture{}, err
	}
	defer s.b.PopDepth()
	if err := s.b.ChargeWork(len(key)); err != nil {
		return render.Capture{}, err
	}
	p, err := s.engine.resolveView(key, s.b)
	if err != nil {
		return render.Capture{}, err
	}
	var selected *ir.Op
	if selection != nil {
		selected = p.program.Region(selection.name)
		if selected == nil || selection.pinned && p.key != selection.revision {
			return render.Capture{}, &Error{Kind: ErrMissingView, View: key, Message: "missing or stale region selection"}
		}
	}
	return s.runView(p, scope, data, c, selected)
}

func (s *session) inline(source string, scope *eval.Scope, c *componentFrame) (render.Capture, error) {
	if err := s.enter(); err != nil {
		return render.Capture{}, err
	}
	defer s.b.PopDepth()
	p, err := s.engine.compile("<inline>", Source{Name: "<inline>", Text: source}, s.b)
	if err != nil {
		return render.Capture{}, err
	}
	return s.runView(p, scope, nil, c, nil)
}

func (s *session) runView(p *compiledView, scope *eval.Scope, data map[string]any, c *componentFrame, selected *ir.Op) (out render.Capture, err error) {
	s.depth++
	defer func() { s.depth-- }()
	if s.stats != nil {
		if p.entry != nil {
			s.stats.CompiledViews++
		} else {
			s.stats.InterpreterFallbacks++
		}
	}
	v := viewRun{session: s, p: p, component: c}
	scope, err = v.hooks(scope, data)
	if err != nil {
		return out, v.locate(span.Span{File: 1}, err)
	}
	var buf render.Output
	buf.Init(s.b)
	defer buf.Close()
	f := render.Frame{Scope: scope, Output: &buf}
	if selected != nil {
		err = v.locate(selected.Open, v.renderRegion(selected, f, true))
	} else if p.entry != nil {
		err = v.runGenerated(compiledBlock{p.program.Ops, p.entry}, f)
		if err == nil {
			err = v.runLayouts(f, p.program.Footer)
		}
	} else {
		err = v.machine().Run(p.program.Ops, f)
		if err == nil {
			err = v.runLayouts(f, p.program.Footer)
		}
	}
	if err != nil {
		return render.Capture{}, err
	}
	out, err = buf.Capture()
	if err != nil {
		return render.Capture{}, err
	}
	return out.TrimView(s.b)
}

func (v *viewRun) runLayouts(f render.Frame, footer ir.Footer) error {
	if footer.Separator {
		if err := f.Output.WriteText("\n"); err != nil {
			return err
		}
	}
	for _, op := range slices.Backward(footer.Layouts) {
		name, err := v.viewName(f.Scope, op.Args[0], op.Name == "extendsfirst")
		if err != nil {
			return v.locate(op.Open, err)
		}
		data, err := v.dataArg(f.Scope, op.Args, 1)
		if err != nil {
			return v.locate(op.Open, err)
		}
		child, err := v.view(name, f.Scope, data, v.component)
		if err != nil {
			return v.callError(op.Open, err)
		}
		if err = f.Output.Append(child, true); err != nil {
			return v.locate(op.Open, err)
		}
	}
	return nil
}

func (v *viewRun) machine() render.Machine {
	m := render.Machine{Budget: v.b, Repanic: v.repanic, Dispatch: v.dispatch, Test: v.test, Locate: v.locate, Complete: func(out *render.Output) bool {
		return v.region != nil && v.region.output == out && v.region.complete
	}}
	if v.p.entry != nil {
		m.Generated = v.generated
	}
	return m
}

func (v *viewRun) locate(at span.Span, err error) error {
	if err == nil || render.IsTransfer(err) {
		return err
	}
	var x *Error
	if errors.As(err, &x) && x.File != "" && (x.View != v.p.key.view || x.File != v.p.key.file) {
		return err
	}
	return failure(v.p.key.view, v.p, at, err)
}

func (v *viewRun) callError(at span.Span, err error) error {
	var x *Error
	if !errors.As(err, &x) {
		return failure(v.p.key.view, v.p, at, err)
	}
	loc := v.p.source.Resolve(at)
	cp := *x
	cp.Stack = append(append([]Frame(nil), x.Stack...), Frame{View: v.p.key.view, File: loc.File, Line: loc.Line, Col: loc.Col})
	return &cp
}

func (v *viewRun) capture(scope *eval.Scope, f render.Frame, fn func(render.Frame) error) (render.Capture, error) {
	out := render.NewOutput(v.b)
	defer out.Close()
	f.Scope, f.Output = scope, out
	err := fn(f)
	if err != nil && !render.IsTransfer(err) {
		return render.Capture{}, err
	}
	c, copyErr := out.Capture()
	if copyErr != nil {
		return render.Capture{}, copyErr
	}
	return c, err
}

func (v *viewRun) body(op *ir.Op, f render.Frame) (render.Capture, error) {
	var out render.Output
	out.Init(v.b)
	defer out.Close()
	f.Scope, f.Output = f.Scope.Child(), &out
	err := v.machine().Run(op.Body, f)
	if err != nil && !render.IsTransfer(err) {
		return render.Capture{}, err
	}
	c, copyErr := out.Capture()
	if copyErr != nil {
		return render.Capture{}, copyErr
	}
	return c, err
}

func badType(msg string) error { return fmt.Errorf("%w: %s", ErrType, msg) }
