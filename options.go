package goblade

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/lexer"
)

// DefaultMaxWork is the default finite aggregate work limit applied to renders
// when neither MaxWork nor UnlimitedMaxWork is configured.
const DefaultMaxWork = budget.DefaultMaxWork

type limits struct {
	maxSourceBytes, maxParseDepth, maxDepth, maxOutputBytes int
	maxIterations, maxExpansion, maxDataDepth, maxWork      int
	unlimitedWork                                           bool
}

func defaultLimits() limits {
	return limits{
		maxSourceBytes: lexer.DefaultMaxSourceBytes, maxParseDepth: 256, maxDepth: 64,
		maxOutputBytes: 8 << 20, maxIterations: 100_000,
		maxExpansion: 100_000, maxDataDepth: 128, maxWork: DefaultMaxWork,
	}
}

// PrecompilerContext exposes finalized engine configuration to a context-aware
// precompiler registered with WithPrecompilerContext.
type PrecompilerContext struct {
	tagNamespaces map[string]string
}

// TagNamespaces returns a copy of the engine's finalized tag-namespace map
// (including namespaces auto-registered for component prefixes).
func (c PrecompilerContext) TagNamespaces() map[string]string {
	if len(c.tagNamespaces) == 0 {
		return nil
	}
	return maps.Clone(c.tagNamespaces)
}

// TagNamespace reports the component prefix registered for a tag namespace.
func (c PrecompilerContext) TagNamespace(namespace string) (string, bool) {
	p, ok := c.tagNamespaces[namespace]
	return p, ok
}

type precompilerPass struct {
	plain   func(Source) (string, error)
	withCtx func(Source, PrecompilerContext) (string, error)
}

func (p precompilerPass) valid() bool { return p.plain != nil || p.withCtx != nil }

type prefixRegistration struct {
	handler                ComponentPrefix
	preserveSlots          bool
	preserveClosingNewline bool
}

type config struct {
	clock                 func() time.Time
	withoutDoubleEncoding bool
	loader                Loader
	prepended             []Loader
	translator            Translator
	locale                string
	templates             map[string]CompiledTemplate
	hasPrecompilers       bool
	precompilers          []precompilerPass
	echoTransforms        []func(string) (string, error)
	limits                limits
	strictMissingKeys     bool
	cacheEntries          int
	shared                map[string]any
	creators, composers   []viewHook
	directives            map[string]directiveRegistration
	conditions            map[string]Condition
	components            map[string]ComponentFactory
	prefixes              map[string]prefixRegistration
	namespaces            map[string]string
	regionViews           map[string]bool
	err                   error
}

func (c config) loadView(key string) (Source, error) {
	if err := ValidateViewName(key); err != nil {
		return Source{}, err
	}
	if c.loader == nil {
		return Source{}, missingView(key)
	}
	limit := c.limits.maxSourceBytes
	if limit <= 0 {
		limit = lexer.DefaultMaxSourceBytes
	}
	return loadSource(c.loader, key, limit)
}

type renderConfig struct {
	fragment          string
	locale            string
	localeShare       string
	selectFragment    bool
	ctx               context.Context
	state             *RenderState
	strictMissingKeys bool
	shared            map[string]any
	compiledStats     *CompiledStats
	repanic           bool // expose unexpected internal panics in tests
}

// Option configures an engine. Apply options in order, with the last setting winning.
type Option func(*config)

// RenderOption configures one render without changing the engine.
type RenderOption func(*renderConfig)

// WithLoader sets the view source resolver, as in WithLoader(FSLoader(views)).
func WithLoader(loader Loader) Option { return func(c *config) { c.loader = loader } }

// WithPrependedLoader prepends a view loader ahead of the engine's main loader,
// as in WithPrependedLoader(DirLoader("themes/dark", true)). Each call prepends
// ahead of earlier prepends, so the last prepended loader is searched first.
// Namespaced lookups keep their registered fallback namespaces.
func WithPrependedLoader(loader Loader) Option {
	return func(c *config) {
		if loader != nil {
			c.prepended = append(c.prepended, loader)
		}
	}
}

// WithEchoSourceTransform appends a source transform applied to the expression
// source inside each escaped echo (`{{ ... }}`) before parsing. Raw echoes,
// escaped `@{{ ... }}`, `@verbatim` blocks, and comments are not rewritten.
// Rewritten templates are bounded by MaxSourceBytes and charged to MaxWork.
func WithEchoSourceTransform(fn func(string) (string, error)) Option {
	return func(c *config) {
		if fn != nil {
			c.echoTransforms = append(c.echoTransforms, fn)
		}
	}
}

// WithRenderState attaches a request-scoped RenderState to a render, for example
// Render("page", data, WithRenderState(state)) to share sections or extension
// state across multiple renders in the same response.
func WithRenderState(state *RenderState) RenderOption {
	return func(c *renderConfig) { c.state = state }
}

// WithTranslator installs a dictionary or adapter, as in New(WithTranslator(translator)).
// Nil uses the built-in translator, which treats missing keys as literal messages.
func WithTranslator(t Translator) Option { return func(c *config) { c.translator = t } }

// WithLocale sets the engine's default translation locale, for example New(WithLocale("nl")).
func WithLocale(locale string) Option { return func(c *config) { c.locale = locale } }

// WithRenderLocale overrides the request and engine locales for one render,
// as in Render("home", data, WithRenderLocale("nl")).
func WithRenderLocale(locale string) RenderOption {
	return func(c *renderConfig) { c.locale = locale }
}

// WithRenderLocaleShare exposes the selected translation locale in a render
// binding, for example WithRenderLocaleShare("language") for an HTML layout.
func WithRenderLocaleShare(name string) RenderOption {
	return func(c *renderConfig) { c.localeShare = name }
}

// WithPrecompiler rewrites trusted source before parsing, including loaded
// views and inline templates. For example, WithPrecompiler(func(s Source)
// (string, error) { return strings.ReplaceAll(s.Text, "[[title]]", "{{ title }}"), nil }).
// The callback must be deterministic and concurrency-safe. Cache hits may
// skip it. Both input and result are subject to MaxSourceBytes, and spans
// refer to the transformed source. A nil callback disables preprocessing.
func WithPrecompiler(fn func(Source) (string, error)) Option {
	return WithPrecompilerPasses(fn)
}

// WithPrecompilerPasses replaces the source rewriting pipeline, for example
// WithPrecompilerPasses(expandAliases, lowerDirectives). Each pass receives
// the previous pass's text, which is checked against MaxSourceBytes and
// charged to MaxWork before the next pass runs. Nil passes are skipped.
// Passes have the same requirements as WithPrecompiler.
func WithPrecompilerPasses(passes ...func(Source) (string, error)) Option {
	owned := slices.Clone(passes)
	return func(c *config) {
		c.precompilers = make([]precompilerPass, 0, len(owned))
		c.hasPrecompilers = false
		for _, f := range owned {
			if f != nil {
				c.precompilers = append(c.precompilers, precompilerPass{plain: f})
				c.hasPrecompilers = true
			}
		}
	}
}

// WithPrecompilerContext appends a source rewriting pass that can inspect the
// engine's finalized tag-namespace map (including namespaces registered later
// in New(...)). Nil passes are ignored.
func WithPrecompilerContext(fn func(Source, PrecompilerContext) (string, error)) Option {
	return func(c *config) {
		if fn != nil {
			c.precompilers = append(c.precompilers, precompilerPass{withCtx: fn})
			c.hasPrecompilers = true
		}
	}
}

// MaxSourceBytes sets the source limit, as in MaxSourceBytes(1 << 20). Nonpositive values keep the current limit.
func MaxSourceBytes(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.limits.maxSourceBytes = n
		}
	}
}

// MaxParseDepth sets the parser nesting limit, as in MaxParseDepth(128). Nonpositive values keep the current limit.
func MaxParseDepth(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.limits.maxParseDepth = n
		}
	}
}

// MaxDepth sets the render call depth, as in MaxDepth(32). Nonpositive values keep the current limit.
func MaxDepth(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.limits.maxDepth = n
		}
	}
}

// MaxOutputBytes sets independent ceilings for output and retained fragment
// copies, as in MaxOutputBytes(1 << 20). Nonpositive values keep the current limit.
func MaxOutputBytes(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.limits.maxOutputBytes = n
		}
	}
}

// MaxIterations sets the shared loop budget, as in MaxIterations(1000). Nonpositive values keep the current limit.
func MaxIterations(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.limits.maxIterations = n
		}
	}
}

// MaxExpansion sets the expansion budget, as in MaxExpansion(1000). Nonpositive values keep the current limit.
func MaxExpansion(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.limits.maxExpansion = n
		}
	}
}

// MaxDataDepth sets the data traversal depth, as in MaxDataDepth(32). Nonpositive values keep the current limit.
func MaxDataDepth(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.limits.maxDataDepth = n
		}
	}
}

// MaxWork sets the aggregate per-render work budget, as in MaxWork(50000).
// By default New uses DefaultMaxWork. Zero disables work metering (equivalent
// to UnlimitedMaxWork); negative values keep the current limit.
func MaxWork(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.limits.maxWork = n
			c.limits.unlimitedWork = false
		} else if n == 0 {
			c.limits.maxWork = 0
			c.limits.unlimitedWork = true
		}
	}
}

// UnlimitedMaxWork explicitly opts out of the default finite per-render work
// budget (DefaultMaxWork) for templates known to require unbounded work.
func UnlimitedMaxWork() Option {
	return func(c *config) {
		c.limits.maxWork = 0
		c.limits.unlimitedWork = true
	}
}

// WithFragment selects a single fragment, as in WithFragment("results").
// A missing fragment returns the full view.
func WithFragment(name string) RenderOption {
	return func(c *renderConfig) { c.fragment, c.selectFragment = name, true }
}

// StrictMissingKeys selects whether missing lookups fail, as in StrictMissingKeys(true).
func StrictMissingKeys(strict bool) RenderOption {
	return func(c *renderConfig) { c.strictMissingKeys = strict }
}

// WithContext supplies cancellation and callback context, as in Render("home", nil, WithContext(ctx)).
func WithContext(ctx context.Context) RenderOption { return func(c *renderConfig) { c.ctx = ctx } }

// WithStrictMissingKeys changes the engine default, as in New(WithStrictMissingKeys(true)).
func WithStrictMissingKeys(strict bool) Option {
	return func(c *config) { c.strictMissingKeys = strict }
}

// WithCache sets the number of compiled views to retain. Use WithCache(0) to disable it.
func WithCache(entries int) Option {
	return func(c *config) { c.cacheEntries = min(max(entries, 0), 256) }
}

// WithShare provides a shared read-only binding, as in New(WithShare("site", "Example")).
func WithShare(name string, v any) Option {
	return func(c *config) {
		if c.shared == nil {
			c.shared = make(map[string]any)
		}
		c.shared[name] = v
	}
}

// WithRenderShare provides a read-only binding for one render, for example
// Render("home", data, WithRenderShare("locale", "en")). Components, @each and
// isolated includes inherit it without inheriting caller data. It overrides
// an engine share of the same name, but local view bindings take precedence.
func WithRenderShare(name string, value any) RenderOption {
	return func(c *renderConfig) {
		if c.shared == nil {
			c.shared = make(map[string]any)
		}
		c.shared[name] = value
	}
}

// WithClock fixes the source of the render clock, for example WithClock(time.Now).
// The callback is called once per render and must be safe for concurrent calls.
func WithClock(clock func() time.Time) Option { return func(c *config) { c.clock = clock } }

// WithoutDoubleEncoding preserves existing HTML entities in regular echoes.
// For example, with this option {{ text }} renders "&amp;" unchanged.
func WithoutDoubleEncoding() Option { return func(c *config) { c.withoutDoubleEncoding = true } }
