// Package laravel integrates Goblade with Laravel for Go. Install Package()
// in laravel.Options.Packages and return View(r, "account", data).ToResponse().
package laravel

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bowerbird-si/goblade"
	gobladeMail "github.com/bowerbird-si/goblade/mail"
	"github.com/bowerbird-si/goblade/pagination"
	"github.com/bowerbird-si/goblade/translate"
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
	files          fs.FS
	prepended      []prependedSource
	namespaces     map[string]goblade.Loader
	extensions     []goblade.Option
	rewrite        func(goblade.Source) (string, error)
	guards         map[string]func(context.Context) bool
	gate           Gate
	config         map[string]any
	injections     map[string]any
	viteDirs       map[string]*vite.Vite
	assetOrigin    string
	translator     goblade.Translator
	locale         string
	localeResolver func(*web.Request) string
}

type prependedSource struct {
	dir    string
	files  fs.FS
	loader goblade.Loader
}

// WithFS supplies production Blade files rooted at resources/blade, for
// example WithFS(bladeFS) after fs.Sub(embedded, "resources/blade").
// In debug mode the application always uses the live Blade directory.
func WithFS(files fs.FS) Option { return func(s *settings) { s.files = files } }

// WithPrependedDir prepends a view directory ahead of resources/blade for
// nested views, layouts, and anonymous component overrides. The last prepended
// location is searched first.
func WithPrependedDir(dir string) Option {
	return func(s *settings) {
		if dir != "" {
			s.prepended = append(s.prepended, prependedSource{dir: dir})
		}
	}
}

// WithPrependedFS prepends a confined fs.FS ahead of resources/blade. The last
// prepended location is searched first.
func WithPrependedFS(files fs.FS) Option {
	return func(s *settings) {
		if files != nil {
			s.prepended = append(s.prepended, prependedSource{files: files})
		}
	}
}

// WithPrependedLoader prepends a custom Loader ahead of resources/blade. The
// last prepended location is searched first.
func WithPrependedLoader(loader goblade.Loader) Option {
	return func(s *settings) {
		if loader != nil {
			s.prepended = append(s.prepended, prependedSource{loader: loader})
		}
	}
}

// WithNamespace installs a fallback loader for a key such as "mail::button".
// A file under resources/blade/vendor/mail takes precedence.
func WithNamespace(name string, loader goblade.Loader) Option {
	return func(s *settings) { s.namespaces[name] = loader }
}

// WithTranslator configures translation in views and Markdown mail, for
// example blade.Package(blade.WithTranslator(dictionary)).
func WithTranslator(t goblade.Translator) Option {
	return func(s *settings) { s.translator = t }
}

// WithLocale sets the default Blade locale, for example WithLocale("nl").
// A request locale takes precedence.
func WithLocale(locale string) Option { return func(s *settings) { s.locale = locale } }

// WithLocaleResolver selects a locale on the Web and API stacks, for example
// WithLocaleResolver(func(r *web.Request) string { return r.Header("X-Locale") }).
// Return an empty string to leave the context locale and default unchanged.
func WithLocaleResolver(fn func(*web.Request) string) Option {
	return func(s *settings) { s.localeResolver = fn }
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
	mail   *gobladeMail.Renderer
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
	root := filepath.Join(cfg.BasePath, DefaultRoot)
	loader := goblade.DirLoader(root, cfg.Debug)
	var files fs.FS = rootedFS(root)
	if s.files != nil && !cfg.Debug {
		files = s.files
		loader = goblade.FSLoader(files)
	}
	if _, supplied := s.namespaces["pagination"]; !supplied {
		s.namespaces["pagination"] = pagination.Views()
	}
	sharedOpts := slices.Clone(s.extensions)
	if s.translator != nil {
		sharedOpts = append(sharedOpts, goblade.WithTranslator(s.translator))
	}
	if s.locale != "" {
		sharedOpts = append(sharedOpts, goblade.WithLocale(s.locale))
	}
	roots := make([]goblade.Loader, 0, len(s.prepended)+1)
	for i := len(s.prepended) - 1; i >= 0; i-- {
		p := s.prepended[i]
		switch {
		case p.loader != nil:
			roots = append(roots, p.loader)
		case p.files != nil:
			roots = append(roots, goblade.FSLoader(p.files))
		case p.dir != "":
			dir := p.dir
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(cfg.BasePath, dir)
			}
			roots = append(roots, goblade.DirLoader(dir, cfg.Debug))
		}
	}
	roots = append(roots, loader)
	engineOpts := []goblade.Option{
		goblade.WithLoader(goblade.ChainLoader(roots, s.namespaces)),
		goblade.WithDirectiveFunc("csrf", renderCSRF),
		goblade.WithDirectiveFunc("method", renderMethod),
		goblade.WithDirectiveFunc("vite", renderVite),
		goblade.WithDirectiveFunc("vitereactrefresh", renderRefresh),
	}
	engineOpts = append(engineOpts, sharedOpts...)
	engineOpts = append(engineOpts, goblade.WithPrecompilerPasses(s.rewrite, lowerDirectives))
	engine := goblade.NewEnvironment(engineOpts...)
	mailLocale := s.locale
	if (mailLocale == "" || mailLocale == "0") && s.translator != nil {
		if tr, ok := s.translator.(interface{ Locale() string }); ok {
			mailLocale = tr.Locale()
		}
	}
	if mailLocale == "" || mailLocale == "0" {
		mailLocale = "en"
	}
	mailer := gobladeMail.NewRenderer(
		gobladeMail.WithBladeOptions(append(sharedOpts, goblade.WithPrecompilerPasses(s.rewrite))...),
		gobladeMail.WithLoader(engine.Loader()),
		gobladeMail.WithFS(files),
		gobladeMail.WithApplication(cfg.Name, cfg.URL, mailLocale),
	)
	app.Middleware(func(m *framework.Middleware) {
		// Route timeouts in Laravel detach request state. Bind inside the
		// route stack so the context sees the same session as the handler.
		m.Web.Prepend(bindRequest{s.localeResolver})
		m.API.Prepend(bindRequest{s.localeResolver})
	})
	app.Services(&installation{settings: s, env: cfg.Env, engine: engine, mail: mailer})
	return nil
}

type requestKey struct{}
type bindRequest struct{ resolveLocale func(*web.Request) string }

// Use the same symlink confinement as DirLoader for raw mail theme files.
type rootedFS string

func (root rootedFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) || strings.Contains(name, "\\") {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	return os.OpenInRoot(string(root), filepath.FromSlash(name))
}

func (b bindRequest) Handle(r *web.Request, next web.Next) *web.Response {
	// WithContext shares request state, including the session installed later
	// by route middleware. Use the caller context, not this snapshot's
	// context, for newer values such as the active auth guard.
	ctx := WithRequest(r.Context(), r)
	if b.resolveLocale != nil {
		if locale := b.resolveLocale(r); locale != "" {
			ctx = translate.WithLocale(ctx, locale)
		}
	}
	return next(r.WithContext(ctx))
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
