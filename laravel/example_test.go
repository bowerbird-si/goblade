package laravel_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"

	"github.com/bowerbird-si/goblade"
	blade "github.com/bowerbird-si/goblade/laravel"
	"github.com/bowerbird-si/goblade/translate"
	"go.laravel.com"
	"go.laravel.com/config"
	lmail "go.laravel.com/mail"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/validation"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

func ExamplePackage() {
	app, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"SESSION_DRIVER": "memory",
			"APP_URL":        "https://example.test",
		}),
		Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(
			blade.WithFS(fstest.MapFS{"home.blade.html": {Data: []byte(`<h1>{{ config('site.name') }}</h1>`)}}),
			blade.WithConfig("site.name", "Supply Store"),
		)},
	})
	if err != nil {
		panic(err)
	}
	defer app.Close()

	out, err := blade.Render(app.Context(context.Background()), "home", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <h1>Supply Store</h1>
}

func ExampleView() {
	app := exampleBladeApp(blade.Package(blade.WithFS(fstest.MapFS{
		"account.blade.html": {Data: []byte(`<header>Store</header>@fragment('form')<h1>{{ title }}</h1>@endfragment`)},
	})), func(rt *routing.Router, _ *config.Config) {
		rt.Get("/account", func(r *web.Request) *web.Response {
			return blade.View(r, "account", nil).
				With("title", "Account").
				WithFragment("form").
				WithStatus(202).
				WithHeader("X-View", "account").
				ToResponse()
		})
	})
	defer app.Close()

	res := request(app, "/account")
	fmt.Println(res.Code, res.Header().Get("X-View"), res.Body.String())
	// Output: 202 account <h1>Account</h1>
}

func ExampleRender() {
	app := exampleBladeApp(blade.Package(blade.WithNamespace("store",
		goblade.MemoryLoader(map[string]string{"receipt": `<p>Order {{ number }}</p>`}),
	)), nil)
	defer app.Close()

	out, err := blade.Render(app.Context(context.Background()), "store::receipt", map[string]any{"number": "A-001"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <p>Order A-001</p>
}

func ExampleRenderMail() {
	app := exampleBladeApp(blade.Package(blade.WithFS(fstest.MapFS{
		"mail/receipt.blade.html": {Data: []byte(`<x-mail::message># Receipt {{ number }}</x-mail::message>`)},
	})), nil)
	defer app.Close()

	msg, err := blade.RenderMail(app.Context(context.Background()), lmail.Message{Subject: "Order confirmed"},
		"mail.receipt", map[string]any{"number": "A-001"})
	if err != nil {
		panic(err)
	}
	fmt.Println(msg.Subject, strings.Contains(msg.HTML, "Receipt A-001"), strings.Contains(msg.Text, "Receipt A-001"))
	// Output: Order confirmed true true
}

func ExampleRenderRegion() {
	app := exampleBladeApp(blade.Package(
		blade.WithFS(fstest.MapFS{
			"cart.blade.html": {Data: []byte(`<main>@region('total')<p>{{ count }} items</p>@endregion</main>`)},
		}),
		blade.WithExtensions(goblade.WithRegion("region", "endregion", false), goblade.WithRegionView("cart")),
	), nil)
	defer app.Close()

	ctx := app.Context(context.Background())
	engine, err := blade.Environment(ctx)
	if err != nil {
		panic(err)
	}
	key, err := engine.TrustedView("cart")
	if err != nil {
		panic(err)
	}
	out, err := blade.RenderRegion(ctx, key, "total", map[string]any{"count": 2})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <p>2 items</p>
}

func ExampleEnvironment() {
	app := exampleBladeApp(blade.Package(blade.WithFS(fstest.MapFS{
		"account.blade.html": {Data: []byte("<h1>Account</h1>")},
	})), nil)
	defer app.Close()

	engine, err := blade.Environment(app.Context(context.Background()))
	if err != nil {
		panic(err)
	}
	fmt.Println(engine.Loader().Exists("account"))
	// Output: true
}

func ExampleWithRequest() {
	app := exampleBladeApp(blade.Package(blade.WithFS(fstest.MapFS{
		"form.blade.html": {Data: []byte(`<form>@csrf()@method('PATCH')</form>|@session('notice'){{ value }}@else(){{ 'No notice' }}@endsession|@session('missing'){{ value }}@else(){{ 'No notice' }}@endsession`)},
	})), func(rt *routing.Router, _ *config.Config) {
		rt.Get("/form", func(r *web.Request) *web.Response {
			r.SetSession(session.New("", []byte(`{"token":"form-token","data":{"notice":"Saved"}}`)))
			ctx := blade.WithRequest(r.Context(), r)
			out, err := blade.Render(ctx, "form", nil)
			if err != nil {
				return web.Fail(err)
			}
			return web.HTML(out)
		})
	})
	defer app.Close()

	fmt.Println(request(app, "/form").Body.String())
	// Output: <form><input type="hidden" name="_token" value="form-token" autocomplete="off"><input type="hidden" name="_method" value="PATCH"></form>|Saved|No notice
}

func ExampleWithContextValues() {
	app := exampleBladeApp(blade.Package(blade.WithFS(fstest.MapFS{
		"page.blade.html": {Data: []byte(`@context('tenant'){{ value }}@else(){{ 'Public' }}@endcontext`)},
	})), nil)
	defer app.Close()

	ctx := app.Context(context.Background())
	tenantCtx := blade.WithContextValues(ctx, map[string]any{"tenant": "Store"})
	for _, renderCtx := range []context.Context{tenantCtx, ctx} {
		out, err := blade.Render(renderCtx, "page", nil)
		if err != nil {
			panic(err)
		}
		fmt.Println(out)
	}
	// Output:
	// Store
	// Public
}

func ExampleWithObserver() {
	app := exampleBladeApp(blade.Package(blade.WithFS(fstest.MapFS{
		"page.blade.html": {Data: []byte(`@fragment('summary')<b>{{ status }}</b>@endfragment`)},
	})), func(rt *routing.Router, _ *config.Config) {
		rt.Get("/", func(r *web.Request) *web.Response {
			ctx := blade.WithObserver(r.Context(), func(_ *web.Response, name, fragment string, selected bool, data map[string]any, _ string) {
				fmt.Println(name, fragment, selected, data["status"])
			})
			return blade.View(ctx, "page", map[string]any{"status": "Ready"}).WithFragment("summary").ToResponse()
		})
	})
	defer app.Close()

	fmt.Println(request(app, "/").Body.String())
	// Output:
	// page summary true Ready
	// <b>Ready</b>
}

func ExampleErrorBag() {
	app := exampleBladeApp(blade.Package(blade.WithFS(fstest.MapFS{
		"form.blade.html": {Data: []byte(`{{ errors.profile.count() }}|@error('label', 'profile'){{ message }}@enderror`)},
	})), func(rt *routing.Router, _ *config.Config) {
		rt.Get("/form", func(r *web.Request) *web.Response {
			return blade.View(r, "form", nil).
				WithErrors(&web.InputError{Bag: "profile", Fields: validation.Errors{
					{Field: "label", Messages: []string{"Enter a label.", "Use at least three characters."}},
				}}).ToResponse()
		})
	})
	defer app.Close()

	fmt.Println(request(app, "/form").Body.String())
	// Output: 2|Enter a label.
}

func ExampleWithPrependedDir() {
	dir, err := os.MkdirTemp("", "goblade-overlay-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "title.blade.html"), []byte("Directory"), 0600); err != nil {
		panic(err)
	}
	app := exampleBladeApp(blade.Package(
		blade.WithFS(fstest.MapFS{
			"page.blade.html":   {Data: []byte(`@include('title')|@include('banner')|@include('footer')`)},
			"title.blade.html":  {Data: []byte("Base title")},
			"banner.blade.html": {Data: []byte("Base banner")},
			"footer.blade.html": {Data: []byte("Base footer")},
		}),
		blade.WithPrependedLoader(goblade.MemoryLoader(map[string]string{"footer": "Loader"})),
		blade.WithPrependedFS(fstest.MapFS{
			"title.blade.html":  {Data: []byte("FS title")},
			"banner.blade.html": {Data: []byte("Filesystem")},
		}),
		blade.WithPrependedDir(dir),
	), nil)
	defer app.Close()

	out, err := blade.Render(app.Context(context.Background()), "page", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Directory|Filesystem|Loader
}

func ExampleWithPrecompiler() {
	app := exampleBladeApp(blade.Package(
		blade.WithFS(fstest.MapFS{
			"page.blade.html": {Data: []byte(`[[badge]]@inject(store, 'store.name')<p>{{ store }}</p>`)},
		}),
		blade.WithInjection("store.name", "Supply Store"),
		blade.WithPrecompiler(func(src goblade.Source) (string, error) {
			return strings.ReplaceAll(src.Text, "[[badge]]", "<b>Stock</b>"), nil
		}),
	), nil)
	defer app.Close()

	out, err := blade.Render(app.Context(context.Background()), "page", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <b>Stock</b><p>Supply Store</p>
}

func ExampleWithLocaleResolver() {
	dict, err := translate.New("en", "en", translate.MemoryLoader{
		"en.json": map[string]any{"Ready": "Ready to ship"},
		"nl.json": map[string]any{"Ready": "Gereed"},
	})
	if err != nil {
		panic(err)
	}
	app, err := laravel.New(laravel.Options{
		Env: appEnv("", false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(
			blade.WithFS(fstest.MapFS{"status.blade.html": {Data: []byte(`@lang('Ready')`)}}),
			blade.WithTranslator(dict),
			blade.WithLocale("en"),
			blade.WithLocaleResolver(func(r *web.Request) string { return r.Header.Get("X-Locale") }),
		)},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Remove(middleware.EncryptCookies{}) // The in-memory example has no app key.
		},
		Routes: laravel.Routes{Web: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/status", func(r *web.Request) *web.Response {
				return blade.View(r, "status", nil).ToResponse()
			})
		}},
	})
	if err != nil {
		panic(err)
	}
	defer app.Close()

	for _, locale := range []string{"", "nl"} {
		req := httptest.NewRequest("GET", "https://example.test/status", nil)
		req.Header.Set("X-Locale", locale)
		res := httptest.NewRecorder()
		app.ServeHTTP(res, req)
		fmt.Println(res.Body.String())
	}
	// Output:
	// Ready to ship
	// Gereed
}

func ExampleRender_environmentDirectives() {
	app := exampleBladeApp(blade.Package(blade.WithFS(fstest.MapFS{
		"page.blade.html": {Data: []byte(`@env('local'){{ 'Local' }}@else(){{ 'Hosted' }}@endenv|` +
			`@production(){{ 'Production' }}@else(){{ 'Development' }}@endproduction`)},
	})), nil)
	defer app.Close()

	out, err := blade.Render(app.Context(context.Background()), "page", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Hosted|Production
}

func ExampleWithGuard() {
	app := exampleBladeApp(blade.Package(
		blade.WithGuard("staff", func(context.Context) bool { return true }),
		blade.WithGuard("members", func(context.Context) bool { return false }),
		blade.WithFS(fstest.MapFS{
			"page.blade.html": {Data: []byte(
				`@auth('members'){{ 'Member' }}@elseauth('staff'){{ 'Staff' }}@else(){{ 'Public' }}@endauth|` +
					`@guest('staff'){{ 'Public staff page' }}@elseguest('members'){{ 'Join' }}@else(){{ 'Account' }}@endguest`)},
		}),
	), nil)
	defer app.Close()

	out, err := blade.Render(app.Context(context.Background()), "page", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Staff|Join
}

func ExampleWithGate() {
	app := exampleBladeApp(blade.Package(
		blade.WithGate(func(_ context.Context, ability string, _ ...any) (bool, error) {
			return ability == "view", nil
		}),
		blade.WithFS(fstest.MapFS{
			"page.blade.html": {Data: []byte(
				`@can('edit'){{ 'Edit' }}@elsecan('view'){{ 'Read' }}@else(){{ 'Hidden' }}@endcan|` +
					`@cannot('view'){{ 'Hidden' }}@elsecannot('edit'){{ 'Read only' }}@else(){{ 'Editable' }}@endcannot|` +
					`@canany(['edit','delete']){{ 'Manage' }}@elsecanany(['view']){{ 'View' }}@else(){{ 'Hidden' }}@endcanany`)},
		}),
	), nil)
	defer app.Close()

	out, err := blade.Render(app.Context(context.Background()), "page", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Read|Read only|View
}

func ExampleWithViteDirectory() {
	root, err := os.MkdirTemp("", "goblade-vite-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)
	public := filepath.Join(root, "public")
	admin := vite.New(public)
	admin.BuildDir = "admin"
	if err := os.MkdirAll(filepath.Join(public, admin.BuildDir), 0700); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(public, admin.BuildDir, "manifest.json"),
		[]byte(`{"main.js":{"file":"assets/main.js"}}`), 0600); err != nil {
		panic(err)
	}
	app, err := laravel.New(laravel.Options{
		Env: appEnv(root, false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(
			blade.WithFS(fstest.MapFS{
				"page.blade.html": {Data: []byte(`@viteReactRefresh()@vite('main.js', 'admin')`)},
			}),
			blade.WithViteDirectory("admin", admin),
			blade.WithAssetOrigin("https://cdn.example.test"),
		)},
	})
	if err != nil {
		panic(err)
	}
	defer app.Close()

	ctx := app.Context(context.Background())
	out, err := blade.Render(ctx, "page", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(out, `src="https://cdn.example.test/admin/assets/main.js"`))
	fmt.Println(strings.Contains(out, "@react-refresh"))
	// Output:
	// true
	// false
}

func ExampleRender_reactRefresh() {
	root, err := os.MkdirTemp("", "goblade-vite-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)
	public := filepath.Join(root, "public")
	if err := os.MkdirAll(public, 0700); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(public, "hot"), []byte("http://localhost:5173"), 0600); err != nil {
		panic(err)
	}
	app, err := laravel.New(laravel.Options{
		Env: appEnv(root, false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(blade.WithFS(fstest.MapFS{
			"page.blade.html": {Data: []byte(`@viteReactRefresh()@vite('main.js')`)},
		}))},
	})
	if err != nil {
		panic(err)
	}
	defer app.Close()

	out, err := blade.Render(app.Context(context.Background()), "page", nil)
	if err != nil {
		panic(err)
	}
	refresh := strings.Index(out, "http://localhost:5173/@react-refresh")
	entry := strings.Index(out, `src="http://localhost:5173/main.js"`)
	fmt.Println(refresh >= 0 && entry > refresh)
	// Output: true
}

func exampleBladeApp(pkg laravel.Package, routes func(*routing.Router, *config.Config)) *laravel.App {
	app, err := laravel.New(laravel.Options{
		Env: appEnv("", false), Logger: quietLogger(),
		Packages: []laravel.Package{pkg},
		Routes:   laravel.Routes{Bare: routes},
	})
	if err != nil {
		panic(err)
	}
	return app
}
