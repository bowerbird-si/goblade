// Package laravel integrates Goblade with Laravel for Go. Install Package()
// in laravel.Options.Packages and return View(r, "account", data).ToResponse().
package laravel

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bowerbird-si/goblade"
	framework "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

// DefaultRoot is relative to the application base path. Native Go templates
// remain in resources/views, for example alongside resources/blade/home.blade.html.
const DefaultRoot = "resources/blade"

// Option configures a single installation, for example WithFS(embeddedBlade).
type Option func(*settings)

type settings struct {
	files       fs.FS
	namespaces  map[string]goblade.Loader
	extensions  []goblade.Option
	rewrite     func(goblade.Source) (string, error)
	guards      map[string]func(context.Context) bool
	gate        Gate
	config      map[string]any
	injections  map[string]any
	viteDirs    map[string]*vite.Vite
	assetOrigin string
}

// WithFS supplies production Blade files rooted at resources/blade, for
// example WithFS(bladeFS) after fs.Sub(embedded, "resources/blade").
// In debug mode the application always uses the live Blade directory.
func WithFS(files fs.FS) Option { return func(s *settings) { s.files = files } }

// WithNamespace installs a fallback loader for a key such as "mail::button".
// A file under resources/blade/vendor/mail takes precedence.
func WithNamespace(name string, loader goblade.Loader) Option {
	return func(s *settings) { s.namespaces[name] = loader }
}

// WithExtensions registers engine options on each app's own engine, for
// example WithExtensions(goblade.WithShare("site", "Example")).
// Use WithPrecompiler to chain source rewriting with the adapter's directives.
func WithExtensions(opts ...goblade.Option) Option {
	owned := slices.Clone(opts)
	return func(s *settings) { s.extensions = append(s.extensions, owned...) }
}

// WithPrecompiler rewrites trusted source before the adapter lowers its
// directive blocks. For example, register an app-specific source alias here.
func WithPrecompiler(fn func(goblade.Source) (string, error)) Option {
	return func(s *settings) { s.rewrite = fn }
}

// Gate resolves a named policy with zero or more subjects. For example,
// dispatch "edit" to a registered auth.Ability for the supplied resource.
type Gate func(ctx context.Context, ability string, subjects ...any) (bool, error)

// WithGate supplies the application's named policy resolver, for example
// WithGate(policies.Check). Without it, named authorization checks are unavailable.
func WithGate(gate Gate) Option { return func(s *settings) { s.gate = gate } }

// WithGuard registers a named authentication check, for example
// WithGuard("admin", adminAuthenticated). The default "web" checks auth.ID.
func WithGuard(name string, check func(context.Context) bool) Option {
	return func(s *settings) { s.guards[name] = check }
}

// WithConfig explicitly exposes one template-safe setting, for example
// WithConfig("app.name", "Town Hall"). No framework settings are implicit.
// Values must be safe to expose and must not be mutated concurrently.
func WithConfig(key string, value any) Option {
	return func(s *settings) { s.config[key] = value }
}

// WithInjection exposes a view dependency by alias, for example
// WithInjection("rates", rates) enables @inject(exchange, 'rates').
func WithInjection(key string, value any) Option {
	return func(s *settings) { s.injections[key] = value }
}

// WithViteDirectory adds an explicitly configured Vite build, for example
// WithViteDirectory("admin", adminAssets) enables @vite(['admin.js'], 'admin').
// Published vite.Vite settings must not be mutated while being used.
func WithViteDirectory(name string, assets *vite.Vite) Option {
	return func(s *settings) { s.viteDirs[name] = assets }
}

// WithAssetOrigin sets a trusted HTTP(S) origin for production Vite asset
// URLs, for example WithAssetOrigin("https://cdn.example.com"). By default,
// asset URLs are root-relative. Hot-server URLs are unaffected.
func WithAssetOrigin(origin string) Option {
	return func(s *settings) { s.assetOrigin = origin }
}

func assetOrigin(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" ||
		strings.ContainsAny(raw, "?#\\") {
		return "", fmt.Errorf("blade: asset origin must be an HTTP(S) scheme and host, with optional port")
	}
	return u.Scheme + "://" + u.Host, nil
}

// Package registers Blade for one Laravel app. For example, pass
// []laravel.Package{blade.Package(blade.WithFS(files))} in laravel.Options.
func Package(opts ...Option) framework.Package {
	return registration{slices.Clone(opts)}
}

type registration struct{ opts []Option }

// The private concrete service type cannot collide with another package.
type installation struct {
	settings
	engine *goblade.Environment
	env    config.Environment
}

func (p registration) Register(app *framework.Registrar) error {
	s := settings{
		namespaces: map[string]goblade.Loader{},
		guards:     map[string]func(context.Context) bool{},
		config:     map[string]any{},
		injections: map[string]any{},
		viteDirs:   map[string]*vite.Vite{},
	}
	for _, opt := range p.opts {
		if opt == nil {
			return fmt.Errorf("blade: nil package option")
		}
		opt(&s)
	}

	origin, err := assetOrigin(s.assetOrigin)
	if err != nil {
		return err
	}
	s.assetOrigin = origin

	cfg := app.Config().App
	loader := goblade.DirLoader(filepath.Join(cfg.BasePath, DefaultRoot), cfg.Debug)
	if s.files != nil && !cfg.Debug {
		loader = goblade.FSLoader(s.files)
	}
	engineOpts := []goblade.Option{
		goblade.WithLoader(goblade.ChainLoader([]goblade.Loader{loader}, s.namespaces)),
		goblade.WithDirectiveFunc("csrf", renderCSRF),
		goblade.WithDirectiveFunc("method", renderMethod),
		goblade.WithDirectiveFunc("vite", renderVite),
		goblade.WithDirectiveFunc("vitereactrefresh", renderRefresh),
	}
	engineOpts = append(engineOpts, s.extensions...)
	engineOpts = append(engineOpts, goblade.WithPrecompilerPasses(s.rewrite, lowerDirectives))
	app.Middleware(func(m *framework.Middleware) {
		// Route timeouts in Laravel detach request state. Bind inside the
		// route stack so the context sees the same session as the handler.
		m.Web.Prepend(bindRequest{})
		m.API.Prepend(bindRequest{})
	})
	app.Services(&installation{settings: s, env: cfg.Env, engine: goblade.NewEnvironment(engineOpts...)})
	return nil
}

type requestKey struct{}
type bindRequest struct{}

func (bindRequest) Handle(r *web.Request, next web.Next) *web.Response {
	// WithContext shares request state, including the session installed later
	// by route middleware. Use the caller context, not this snapshot's
	// context, for newer values such as the active auth guard.
	return next(r.WithContext(WithRequest(r.Context(), r)))
}

// WithRequest attaches the active request to a context for Blade renderers.
// For example, on a bare route, derive a timeout from WithRequest(r.Context(), r).
// Package installs this binding automatically for the standard Web and API stacks.
func WithRequest(ctx context.Context, r *web.Request) context.Context {
	return context.WithValue(ctx, requestKey{}, r)
}

// Environment returns the engine installed in an application context, for
// example to obtain a region key with env.TrustedView("account").
func Environment(ctx context.Context) (*goblade.Environment, error) {
	app, err := installed(ctx)
	if err != nil {
		return nil, err
	}
	return app.engine, nil
}

func installed(ctx context.Context) (app *installation, err error) {
	// ServicesOf has no non-panicking lookup in v0.2.0. Keep recovery at the
	// framework boundary, and never expose the panic payload.
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("blade: install blade.Package in the Laravel application")
		}
	}()
	return framework.ServicesOf[*installation](ctx), nil
}

// WithContextValues adds trusted request-scoped view context, for example
// r.WithContext(blade.WithContextValues(r.Context(), map[string]any{"tenant": "public"})).
func WithContextValues(ctx context.Context, values map[string]any) context.Context {
	return context.WithValue(ctx, contextKey{}, maps.Clone(values))
}

type contextKey struct{}
