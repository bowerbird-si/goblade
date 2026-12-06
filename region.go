package goblade

import (
	"fmt"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/render"
	"strings"
)

// TrustedViewKey is a capability for one engine's region catalogue. Retrieve
// it during trusted application setup with Engine.TrustedView("page").
type TrustedViewKey struct {
	engine *Engine
	key    string
}

// RegionSelection pins a trusted region to the source revision at selection.
// Use Engine.SelectRegion to create one and RenderSelectedRegion to replay it.
type RegionSelection struct {
	key      TrustedViewKey
	name     string
	revision compileKey
	pinned   bool
}

type activeRegion struct {
	output          *render.Output
	early, complete bool
}

// WithRegionView allows independent region entry for a loader key, as in WithRegionView("page").
func WithRegionView(key string) Option {
	return func(c *config) {
		if c.regionViews == nil {
			c.regionViews = make(map[string]bool)
		}
		c.regionViews[key] = true
	}
}

// WithRegion registers a named block pair. For example, WithRegion("island",
// "endisland", true) allows @island("cart") and opt-in early completion.
func WithRegion(open, close string, allowEarlyCompletion bool) Option {
	return WithRegionHandler(open, close, allowEarlyCompletion, nil)
}

// RegionHandler handles a named region inline or during independent entry.
type RegionHandler func(*RegionContext) (HTML, error)

// RegionContext exposes evaluated opener arguments and an optional trusted
// selector. Standalone is true when the enclosing view was bypassed.
type RegionContext struct {
	*DirectiveContext
	Standalone bool
	Selection  RegionSelection
	renderBody func(map[string]any) (HTML, error)
}

// RenderBody renders the region with additional local bindings, for example
// RenderBody(map[string]any{"item": item}). It can be called more than once.
func (r *RegionContext) RenderBody(data map[string]any) (HTML, error) {
	return r.renderBody(data)
}

// WithRegionHandler registers a pair such as WithRegionHandler("island",
// "endisland", true, handle), allowing the host to skip or render the body.
func WithRegionHandler(open, close string, allowEarlyCompletion bool, handler RegionHandler) Option {
	return registerDirective(open, directiveRegistration{region: true, early: allowEarlyCompletion, end: strings.ToLower(close), regionHandler: handler})
}

// TrustedView resolves a name registered through WithRegionView. A diagnostic
// filename, a raw-string template or an unregistered loader key cannot mint one.
func (e *Engine) TrustedView(key string) (out TrustedViewKey, err error) {
	defer recoverRender(&err, false)
	if e == nil || !e.cfg.regionViews[key] {
		return out, untrustedRegion()
	}
	if _, err = e.cfg.loadView(key); err != nil {
		return out, err
	}
	return TrustedViewKey{engine: e, key: key}, nil
}

// SelectRegion pins a named region's current revision, as in SelectRegion(key, "cart").
func (e *Engine) SelectRegion(key TrustedViewKey, name string) (out RegionSelection, err error) {
	defer recoverRender(&err, false)
	if !e.owns(key) {
		return out, untrustedRegion()
	}
	if e.cfg.err != nil {
		return out, e.cfg.err
	}
	src, err := e.cfg.loadView(key.key)
	if err != nil {
		return out, err
	}
	p, err := e.compile(key.key, src, budget.New(budget.Limits{}))
	if err != nil {
		return out, err
	}
	if p.program.Region(name) == nil {
		return out, &Error{Kind: ErrMissingView, View: key.key, Message: "region not found"}
	}
	return RegionSelection{key: key, name: name, revision: p.key, pinned: true}, nil
}

// RenderRegion independently renders the current revision of a catalogue region,
// for example RenderRegion(page, "cart", data).
func (e *Engine) RenderRegion(key TrustedViewKey, name string, data map[string]any, opts ...RenderOption) (string, error) {
	sel := RegionSelection{key: key, name: name}
	return e.RenderSelectedRegion(sel, data, opts...)
}

// RenderSelectedRegion enters a pinned region without executing its surrounding view.
func (e *Engine) RenderSelectedRegion(selection RegionSelection, data map[string]any, opts ...RenderOption) (string, error) {
	r, err := e.execute(renderInput{view: selection.key.key, region: &selection}, data, opts, nil)
	return r.text, err
}

func (e *Engine) owns(k TrustedViewKey) bool {
	return e != nil && k.engine == e && e.cfg.regionViews[k.key]
}
func untrustedRegion() error {
	return &Error{Kind: ErrMissingView, Message: "region view is not in this engine's catalog"}
}

func (s *session) selectedRegion(sel RegionSelection) (render.Capture, error) {
	if !s.engine.owns(sel.key) {
		return render.Capture{}, untrustedRegion()
	}
	return s.load(sel.key.key, s.root, nil, nil, &sel)
}

func (v *viewRun) renderRegion(op *ir.Op, f render.Frame, standalone ...bool) error {
	done, err := v.enter()
	if err != nil {
		return err
	}
	defer done()
	d := v.engine.cfg.directives[op.Name]
	if d.regionHandler == nil {
		c, err := v.regionBody(op, f, nil, d.early)
		if err != nil {
			return err
		}
		return f.Output.Append(c, true)
	}
	args, err := v.directiveArgs(op, f)
	if err != nil {
		return err
	}
	ctx := &RegionContext{DirectiveContext: v.callback(op, f, args), Standalone: len(standalone) > 0 && standalone[0]}
	defer ctx.gate.close()
	if len(args) > 0 && v.engine.cfg.regionViews[v.p.key.view] {
		if name, ok := args[0].Value.(string); ok && v.p.program.Region(name) == op {
			ctx.Selection = RegionSelection{key: TrustedViewKey{engine: v.engine, key: v.p.key.view}, name: name, revision: v.p.key, pinned: true}
		}
	}
	ctx.renderBody = func(data map[string]any) (h HTML, err error) {
		g := ctx.gate
		err = g.use(func() error {
			input, err := snapshotData(g.v.b, data)
			if err != nil {
				return err
			}
			c, err := g.v.regionBody(g.op, g.frame, input, d.early)
			if err != nil {
				return err
			}
			h = g.credit(c)
			return nil
		})
		return
	}
	h, err := d.regionHandler(ctx)
	if err != nil {
		return err
	}
	if err = v.b.CheckCancellation(); err != nil {
		return err
	}
	c, charged := ctx.gate.result(h)
	return f.Output.Append(c, charged)
}

func (v *viewRun) regionBody(op *ir.Op, f render.Frame, data map[string]any, early bool) (render.Capture, error) {
	leave, err := v.enter()
	if err != nil {
		return render.Capture{}, err
	}
	defer leave()
	prior := v.region
	defer func() { v.region = prior }()
	out := render.NewOutput(v.b)
	defer out.Close()
	active := &activeRegion{output: out, early: early}
	v.region = active
	child := f
	child.Output = out
	child.Scope = f.Scope.Overlay(data).Child()
	sub := *v
	sub.slots = nil
	if err = sub.machine().Run(op.Body, child); err != nil {
		if render.IsTransfer(err) {
			return render.Capture{}, fmt.Errorf("%w: control flow escaped a region", ErrRender)
		}
		return render.Capture{}, err
	}
	if !active.complete {
		if err = sub.runLayouts(child, op.Footer); err != nil {
			return render.Capture{}, err
		}
	}
	c, err := out.Capture()
	if err != nil {
		return c, err
	}
	return c.TrimView(v.b)
}
