package goblade

import "github.com/bowerbird-si/goblade/internal/lexer"

type limits struct {
	maxSourceBytes, maxParseDepth, maxDepth, maxOutputBytes int
	maxIterations, maxExpansion, maxDataDepth, maxWork      int
}

func defaultLimits() limits {
	return limits{
		maxSourceBytes: lexer.DefaultMaxSourceBytes, maxParseDepth: 256, maxDepth: 64,
		maxOutputBytes: 8 << 20, maxIterations: 100_000,
		maxExpansion: 100_000, maxDataDepth: 128,
	}
}

type config struct {
	loader Loader
	limits limits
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
	strictMissingKeys bool
	repanic           bool // expose unexpected internal panics in tests
}

// Option configures an engine. Apply options in order, with the last setting winning.
type Option func(*config)

// RenderOption configures one render without changing the engine.
type RenderOption func(*renderConfig)

// WithLoader sets the view source resolver, as in WithLoader(FSLoader(views)).
func WithLoader(loader Loader) Option { return func(c *config) { c.loader = loader } }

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

// MaxOutputBytes sets the render output budget, as in MaxOutputBytes(1 << 20). Nonpositive values keep the current limit.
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

// MaxWork sets the optional aggregate work budget, as in MaxWork(50000). Zero disables it.
func MaxWork(n int) Option {
	return func(c *config) {
		if n >= 0 {
			c.limits.maxWork = n
		}
	}
}

// WithFragment selects a single fragment, as in WithFragment("results").
func WithFragment(name string) RenderOption { return func(c *renderConfig) { c.fragment = name } }

// StrictMissingKeys selects whether missing lookups fail, as in StrictMissingKeys(true).
func StrictMissingKeys(strict bool) RenderOption {
	return func(c *renderConfig) { c.strictMissingKeys = strict }
}
