package goblade

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"maps"
	"strings"
	"sync"

	"github.com/bowerbird-si/goblade/internal/bladetransform"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/parser"
	"github.com/bowerbird-si/goblade/internal/render"
	"github.com/bowerbird-si/goblade/internal/span"
)

// Engine compiles and renders views. Construct one with New(WithLoader(views))
// and reuse it across requests. Registered callbacks and translators must be concurrency-safe.
type Engine struct {
	cfg           config
	table         lexer.Table
	tagNamespaces map[string]string
	cache         programCache
	artifacts     map[string]*artifact
}

// Environment is another name for Engine, for adapters storing an environment.
type Environment = Engine

// New constructs an engine, for example New(WithLoader(MemoryLoader(views))).
// Invalid registrations are reported by render calls before executing a template.
func New(opts ...Option) *Engine {
	e := &Engine{cfg: config{limits: defaultLimits(), cacheEntries: 32}}
	for _, opt := range opts {
		if opt != nil {
			opt(&e.cfg)
		}
	}
	e.configure()
	e.configureCompiled()
	return e
}

// NewEnvironment constructs an Engine with the same options as New.
func NewEnvironment(opts ...Option) *Environment { return New(opts...) }

// Loader returns the configured view loader, for example to layer a mail
// namespace over env.Loader(). It may be nil for an inline-only engine.
func (e *Engine) Loader() Loader { return e.cfg.loader }

// Render renders a loader view, for example Render("account", data).
func (e *Engine) Render(view string, data map[string]any, opts ...RenderOption) (string, error) {
	out, err := e.execute(renderInput{view: view}, data, opts, nil)
	return out.text, err
}

// RenderTo renders a view and writes the result, for example RenderTo(w, "home", nil).
// No bytes are written if template execution fails.
func (e *Engine) RenderTo(w io.Writer, view string, data map[string]any, opts ...RenderOption) error {
	_, err := e.execute(renderInput{view: view, writer: true}, data, opts, w)
	return err
}

// RenderString renders trusted inline source, for example RenderString("Hello {{ name }}", data).
func (e *Engine) RenderString(source string, data map[string]any, opts ...RenderOption) (string, error) {
	out, err := e.execute(renderInput{inline: &source}, data, opts, nil)
	return out.text, err
}

// RenderSections executes a view and returns its named sections, for example RenderSections("page", data).
func (e *Engine) RenderSections(view string, data map[string]any, opts ...RenderOption) (map[string]string, error) {
	out, err := e.execute(renderInput{view: view, sections: true}, data, opts, nil)
	return out.sections, err
}

// RenderFragment selects a fragment after executing the entire view, for example
// RenderFragment("page", "results", data). If the name is absent, it returns the full view.
func (e *Engine) RenderFragment(view, fragment string, data map[string]any, opts ...RenderOption) (string, error) {
	out, err := e.execute(renderInput{view: view, fragment: &fragment}, data, opts, nil)
	return out.text, err
}

// Section is a named section in capture order, for example Section{Name: "main", Text: "body"}.
type Section struct {
	Name, Text string
}

// RenderSectionList is the ordered form of RenderSections, for example
// RenderSectionList("page", data) for a structured response.
func (e *Engine) RenderSectionList(view string, data map[string]any, opts ...RenderOption) ([]Section, error) {
	out, err := e.execute(renderInput{view: view, sections: true}, data, opts, nil)
	return out.sectionList, err
}

// RenderFragments returns the requested fragments in order, for example
// RenderFragments("page", []string{"summary", "results"}, data). Nil selects
// every capture in first-capture order. A missing name contributes the full view.
func (e *Engine) RenderFragments(view string, names []string, data map[string]any, opts ...RenderOption) (string, error) {
	out, err := e.execute(renderInput{view: view, fragments: &names}, data, opts, nil)
	return out.text, err
}

type renderInput struct {
	writer           bool
	view             string
	inline, fragment *string
	fragments        *[]string
	sections         bool
	region           *RegionSelection
}

type renderResult struct {
	text        string
	sections    map[string]string
	sectionList []Section
}

// execute is the shared preparation, execution and recover boundary. Keep
// writer calls inside it so panicking writers cannot escape either.
func (e *Engine) execute(in renderInput, data map[string]any, opts []RenderOption, w io.Writer) (out renderResult, err error) {
	rc := renderConfig{}
	defer func() {
		if p := recover(); p != nil {
			if rc.repanic {
				panic(p)
			}
			out, err = renderResult{}, &Error{Kind: ErrRender, Message: "render panicked"}
		}
	}()
	if e == nil {
		return out, &Error{Kind: ErrRender, Message: "nil engine"}
	}
	rc.strictMissingKeys = e.cfg.strictMissingKeys
	for _, option := range opts {
		if option != nil {
			option(&rc)
		}
	}
	if rc.compiledStats != nil {
		*rc.compiledStats = CompiledStats{}
	}
	if in.fragment != nil {
		rc.fragment, rc.selectFragment = *in.fragment, true
	}
	if rc.ctx == nil {
		rc.ctx = context.Background()
	}
	p, err := prepareRender(rc.ctx, e.cfg, rc, data)
	if err != nil {
		return out, failure(in.view, nil, span.Span{}, err)
	}
	if e.cfg.err != nil {
		return out, e.cfg.err
	}
	s := newSession(e, rc.ctx, p, rc.state, rc.repanic)
	s.stats = rc.compiledStats
	var text render.Capture
	switch {
	case in.region != nil:
		text, err = s.selectedRegion(*in.region)
	case in.inline != nil:
		text, err = s.inline(*in.inline, p.scope, nil)
	default:
		text, err = s.view(in.view, p.scope, nil, nil)
	}
	if err != nil {
		return renderResult{}, failure(in.view, nil, span.Span{}, err)
	}
	if in.sections {
		if s.state != nil && s.state.sharedSections {
			out.sections, out.sectionList, err = s.state.snapshotSections(p.budget)
			if err != nil {
				return renderResult{}, failure(in.view, nil, span.Span{}, err)
			}
		} else {
			out.sections = make(map[string]string, len(s.sections))
			out.sectionList = make([]Section, 0, len(s.sectionOrder))
			for _, k := range s.sectionOrder {
				body := s.sections[k].Text
				out.sections[k] = body
				out.sectionList = append(out.sectionList, Section{Name: k, Text: body})
			}
		}
	}
	if in.fragments != nil {
		names := *in.fragments
		if names == nil {
			names = s.fragmentOrder
		}
		group := render.NewOutput(s.b)
		defer group.Close()
		for _, name := range names {
			if err = s.b.ChargeExpansion(1); err != nil {
				return renderResult{}, failure(in.view, nil, span.Span{}, err)
			}
			if err = s.b.ChargeWork(len(name)); err != nil {
				return renderResult{}, failure(in.view, nil, span.Span{}, err)
			}
			part, ok := s.fragments[name]
			if !ok {
				part = text
			}
			if err = group.Append(part, false); err != nil {
				return renderResult{}, failure(in.view, nil, span.Span{}, err)
			}
		}
		text, err = group.Capture()
		if err != nil {
			return renderResult{}, failure(in.view, nil, span.Span{}, err)
		}
	} else if rc.selectFragment {
		if fragment, ok := s.fragments[rc.fragment]; ok {
			text = fragment
		}
	}
	if err := s.b.CheckCancellation(); err != nil {
		return renderResult{}, failure(in.view, nil, span.Span{}, err)
	}
	out.text = text.Text
	if in.writer {
		if w == nil {
			return renderResult{}, &Error{Kind: ErrRender, Message: "nil output writer"}
		}
		n, err := io.WriteString(w, out.text)
		if err != nil {
			return renderResult{}, failure(in.view, nil, span.Span{}, err)
		}
		if n != len(out.text) {
			return renderResult{}, failure(in.view, nil, span.Span{}, io.ErrShortWrite)
		}
	}
	return out, nil
}

type compileKey struct {
	view, file, revision string
	hash                 [32]byte
}

type compiledView struct {
	sourceBytes int
	key         compileKey
	source      span.SourceMap
	program     *ir.Program
	programErr  error
	blocks      map[*ir.Op]compiledBlock
	entry       func(*CompiledRuntime) error
}

type programCache struct {
	sourceBytes int
	mu          sync.RWMutex
	items       map[string]*compiledView
	order       []string
}

func (e *Engine) compile(view string, src Source, b *budget.Budget) (*compiledView, error) {
	l := e.cfg.limits
	if err := b.CheckCancellation(); err != nil {
		return nil, err
	}
	if len(src.Text) > l.maxSourceBytes && l.maxSourceBytes > 0 {
		return nil, sourceLimit(view)
	}
	if err := b.ChargeWork(len(src.Text)); err != nil {
		return nil, err
	}
	if src.Name == "" {
		src.Name = view
	}
	key := compileKey{view, src.Name, src.Revision, sha256.Sum256([]byte(src.Text))}
	c := &e.cache
	e.cache.mu.RLock()
	found := c.items[view]
	e.cache.mu.RUnlock()
	if found != nil && found.key == key {
		return found, nil
	}

	for _, rewrite := range e.cfg.precompilers {
		if !rewrite.valid() {
			continue
		}
		var text string
		var err error
		if rewrite.withCtx != nil {
			text, err = rewrite.withCtx(src, PrecompilerContext{tagNamespaces: e.tagNamespaces})
		} else {
			text, err = rewrite.plain(src)
		}
		if canceled := b.CheckCancellation(); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
		if len(text) > l.maxSourceBytes && l.maxSourceBytes > 0 {
			return nil, sourceLimit(view)
		}
		if err := b.ChargeWork(len(text)); err != nil {
			return nil, err
		}
		src.Text = text
	}
	if len(e.cfg.echoTransforms) > 0 {
		text, err := e.applyEchoTransforms(view, src.Text, b)
		if err != nil {
			return nil, err
		}
		src.Text = text
	}
	var mapped *artifact
	if a := e.artifacts[view]; a != nil && a.compatible && (e.cfg.hasPrecompilers || len(e.cfg.echoTransforms) > 0) && a.metadata.VerifyTransforms && a.view.key.hash == key.hash && a.metadata.Text == src.Text {
		if a.canReuse(l.maxParseDepth) {
			if a.view.programErr != nil {
				return nil, a.view.programErr
			}
			entry := *a.view
			// Cache under the loader revision, not the build fingerprint.
			// Verification and its work charges now have the same cache
			// lifetime as a normal interpreted precompiler result.
			entry.key = key
			return e.cacheCompiled(&entry), nil
		}
		mapped = a
	}
	return e.compileParsed(view, src, key, b, mapped)
}

func (e *Engine) applyEchoTransforms(view, text string, b *budget.Budget) (string, error) {
	limit := e.cfg.limits.maxSourceBytes
	stripped, cmap, stripDs := lexer.StripComments(1, text, lexer.TemplateMode, limit)
	if len(stripDs) != 0 {
		// Defer syntax errors to normal parsing so diagnostics keep original spans.
		return text, nil
	}
	res := lexer.Lex(1, stripped, &e.table, lexer.TemplateMode, limit)
	if len(res.Diagnostics) != 0 {
		// Defer syntax errors to normal parsing so diagnostics keep original spans.
		return text, nil
	}
	var edits []bladetransform.Edit
	total := len(text)
	for _, tok := range res.Tokens {
		if tok.Kind != lexer.Echo || tok.Name != "escaped" || tok.Body == nil {
			continue
		}
		expr := stripped[tok.Body.Start:tok.Body.End]
		rewritten := expr
		for _, fn := range e.cfg.echoTransforms {
			if fn == nil {
				continue
			}
			if err := b.CheckCancellation(); err != nil {
				return "", err
			}
			if err := b.ChargeWork(len(rewritten) + 1); err != nil {
				return "", err
			}
			next, err := fn(rewritten)
			if err != nil {
				return "", err
			}
			if err := b.CheckCancellation(); err != nil {
				return "", err
			}
			if limit > 0 && len(next) > limit {
				return "", sourceLimit(view)
			}
			if err := b.ChargeWork(len(next)); err != nil {
				return "", err
			}
			rewritten = next
		}
		if rewritten != expr {
			mapped := cmap.Remap(*tok.Body)
			delta := len(rewritten) - (mapped.End - mapped.Start)
			if delta > 0 && limit > 0 && delta > limit-total {
				return "", sourceLimit(view)
			}
			total += delta
			edits = append(edits, bladetransform.Edit{
				Start: mapped.Start,
				End:   mapped.End,
				Text:  rewritten,
			})
		}
	}
	if len(edits) == 0 {
		return text, nil
	}
	out := bladetransform.Apply(text, edits)
	if limit > 0 && len(out) > limit {
		return "", sourceLimit(view)
	}
	if err := b.ChargeWork(len(out)); err != nil {
		return "", err
	}
	return out, nil
}

func (e *Engine) compileParsed(view string, src Source, key compileKey, b *budget.Budget, mapped *artifact) (*compiledView, error) {
	l := e.cfg.limits
	entry := &compiledView{key: key, sourceBytes: len(src.Text)}
	var file span.FileID
	if mapped != nil {
		entry.source = mapped.view.source
		file = 1
	} else {
		file = entry.source.Add(src.Name, src.Text)
	}
	tree, ds := parser.Parse(file, src.Text, &e.table, l.maxSourceBytes, l.maxParseDepth)
	if len(ds) == 0 {
		entry.program, ds = ir.Compile(tree, ir.Settings{Source: src.Text, Custom: e.classifyDirective, Condition: e.hasCondition})
	}
	if len(ds) != 0 {
		return nil, syntaxFailure(entry, ds[0])
	}
	return e.cacheCompiled(entry), nil
}

func (e *Engine) cacheCompiled(entry *compiledView) *compiledView {
	c := &e.cache
	key := entry.key
	view := key.view
	// Bound both entries and per-entry retained source. Oversized views still
	// execute but do not displace the ordinary templates in the cache.
	if e.cfg.cacheEntries > 0 && entry.sourceBytes <= 256<<10 {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.items == nil {
			c.items = make(map[string]*compiledView)
		}
		if previous := c.items[view]; previous != nil {
			if previous.key == key {
				return previous
			}
			c.sourceBytes -= previous.sourceBytes
			delete(c.items, view)
			for i, k := range c.order {
				if k == view {
					c.order = append(c.order[:i], c.order[i+1:]...)
					break
				}
			}
		}
		const maxCachedSourceBytes = 512 << 10
		for len(c.order) >= e.cfg.cacheEntries || c.sourceBytes+entry.sourceBytes > maxCachedSourceBytes {
			evict := c.order[0]
			c.sourceBytes -= c.items[evict].sourceBytes
			delete(c.items, evict)
			copy(c.order, c.order[1:])
			c.order = c.order[:len(c.order)-1]
		}
		c.order = append(c.order, view)
		c.items[view] = entry
		c.sourceBytes += entry.sourceBytes
	}
	return entry
}

func failure(key string, p *compiledView, at span.Span, err error) error {
	var existing *Error
	if errors.As(err, &existing) && (existing.File != "" || p == nil) {
		return err
	}
	var tested *eval.Error
	if errors.As(err, &tested) && tested.Span.File != 0 {
		at = tested.Span
	}
	kind := ErrRender
	var lim *budget.Error
	for _, k := range []error{ErrSyntax, ErrType, ErrLimit, ErrMissingView, ErrMissingKey, ErrDebugAbort} {
		if errors.Is(err, k) {
			kind = k
			break
		}
	}
	if errors.As(err, &lim) && lim.Kind == budget.KindLimit {
		kind = ErrLimit
	}
	msg := err.Error()
	if tested != nil && tested.Cause != nil {
		msg = tested.Cause.Error()
	}
	msg = strings.TrimPrefix(msg, kind.Error()+": ")
	x := &Error{Kind: kind, View: key, Message: msg, cause: err}
	if errors.Is(err, encode.ErrDepth) || errors.Is(err, encode.ErrInvalidUTF8) ||
		errors.Is(err, encode.ErrNonFiniteFloat) || errors.Is(err, encode.ErrRecursion) {
		x.cause = errors.Join(err, ErrJSONEncoding)
	}
	if existing != nil {
		x.Stack = existing.Stack
		if existing.Message != "" {
			x.Message = existing.Message
		}
	}
	if p != nil {
		loc := p.source.Resolve(at)
		x.File, x.Line, x.Col, x.Snippet = loc.File, loc.Line, loc.Col, loc.Snippet
	}
	return x
}

func snapshotData(b *budget.Budget, data map[string]any) (map[string]any, error) {
	if err := budget.CheckSlots(len(data), 64); err != nil {
		return nil, err
	}
	if err := b.ChargeWork(len(data)); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return make(map[string]any), nil
	}
	return maps.Clone(data), nil
}
