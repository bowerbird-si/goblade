package laravel_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bowerbird-si/goblade"
	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/head"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

type testUser struct{ ID int }

func (u testUser) AuthIdentifier() string    { return strconv.Itoa(u.ID) }
func (u testUser) AuthPassword() string      { return "" }
func (u testUser) AuthRememberToken() string { return "" }

type testStringUser struct{ ID string }

func (u testStringUser) AuthIdentifier() string    { return u.ID }
func (u testStringUser) AuthPassword() string      { return "" }
func (u testStringUser) AuthRememberToken() string { return "" }

func TestDerivedContextForViewRenderAndRegion(t *testing.T) {
	t.Parallel()
	const content = `@auth(){{ "A" }}@endauth|@can('edit'){{ "C" }}@endcan|@context('tenant'){{ value }}@endcontext|@session('notice'){{ value }}@endsession|{{ old('email','default') }}|@error('email','login'){{ message }}@enderror|{{ errors.login.count() }}|{{ config('app.name') }}|{{ config('app.key','hidden') }}|{{ route('user.show', {user: 4}) }}|@csrf()`
	app := openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(
			blade.WithConfig("app.name", "Town"),
			blade.WithGate(func(ctx context.Context, name string, _ ...any) (bool, error) {
				return auth.ID(ctx) != "" && name == "edit", nil
			}),
			blade.WithExtensions(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
				"page":    `@fragment('detail')` + content + `@endfragment/outer`,
				"account": `@region('details')` + content + `@endregion`,
			})), goblade.WithRegionView("account")),
		)},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Remove(middleware.EncryptCookies{})
		},
		Routes: laravel.Routes{Web: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/users/{user}", func(*web.Request) *web.Response { return web.NoContent() }).Name("user.show")
			rt.Get("/{mode}", func(r *web.Request) *web.Response {
				s := session.New("", []byte(`{"token":"<&\"'","data":{"notice":"<saved>"}}`))
				s.FlashInput(map[string]any{"email": "new & old", "password": "never"})
				s.FlashErrors("login", validation.Errors{{Field: "email", Messages: []string{"<flashed>"}}})
				r.SetSession(s)
				u := testUser{ID: 7}
				base := blade.WithContextValues(auth.WithUser(r.Context(), &u), map[string]any{"tenant": "<tenant>"})
				ctx, cancel := context.WithTimeout(base, 5*time.Second)
				switch r.PathValue("mode") {
				case "render":
					defer cancel()
					out, err := blade.Render(ctx, "page", nil, goblade.WithFragment("detail"))
					if err != nil {
						return web.Fail(err)
					}
					return web.HTML(out)
				case "region":
					defer cancel()
					e, err := blade.Environment(ctx)
					if err != nil {
						return web.Fail(err)
					}
					key, err := e.TrustedView("account")
					if err != nil {
						return web.Fail(err)
					}
					out, err := blade.RenderRegion(ctx, key, "details", nil)
					if err != nil {
						return web.Fail(err)
					}
					return web.HTML(out)
				}
				t.Cleanup(cancel) // View renders after the route handler returns.
				v := blade.View(ctx, "page", nil).WithFragment("detail").WithStatus(422).WithHeader("X-Blade", "yes").
					WithErrors(&web.InputError{Bag: "login", Fields: validation.Errors{{Field: "email", Messages: []string{"inline"}}}})
				res := v.ToResponse()
				if res != v.ToResponse() {
					return web.Fail(fmt.Errorf("response identity changed"))
				}
				return res.Then(func(_ *web.Request, _ *web.Response) error {
					if got := s.Errors("login").Messages("email"); len(got) != 1 {
						return fmt.Errorf("inline errors leaked into the session")
					}
					return nil
				})
			})
		}},
	})
	want := `A|C|&lt;tenant&gt;|&lt;saved&gt;|new &amp; old|&lt;flashed&gt;|1|Town|hidden|https://example.test/users/4|<input type="hidden" name="_token" value="&lt;&amp;&quot;&#039;" autocomplete="off">`
	for _, mode := range []string{"/render", "/region"} {
		var captured web.Captured
		got := httptest.NewRecorder()
		app.ServeHTTP(got, web.Capture(httptest.NewRequest("GET", "https://example.test"+mode, nil), &captured))
		if got.Code != 200 || got.Body.String() != want {
			t.Fatalf("%s = %d %q (cause: %v)", mode, got.Code, got.Body.String()[:min(400, got.Body.Len())], captured.Cause)
		}
	}
	want = strings.Replace(want, "|1|", "|2|", 1)
	if got := request(app, "/view"); got.Code != 422 || got.Header().Get("X-Blade") != "yes" || got.Body.String() != want {
		t.Fatalf("view = %d %q", got.Code, got.Body.String()[:min(400, got.Body.Len())])
	}
}

func TestIndependentApplications(t *testing.T) {
	for _, name := range []string{"north", "south", "west"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			app := openApp(t, laravel.Options{
				Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
				Packages: []laravel.Package{blade.Package(blade.WithConfig("name", name),
					blade.WithExtensions(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
						"home": `{{ config('name') }}:{{ local }}`,
					})), goblade.WithComposer("home", func(goblade.ViewContext) (map[string]any, error) { return map[string]any{"local": name}, nil })),
				)},
			})
			got, err := blade.Render(app.Context(t.Context()), "home", nil)
			if err != nil || got != name+":"+name {
				t.Fatalf("render=%q, %v", got, err)
			}
		})
	}
}

func TestGuardAndCapabilityFailures(t *testing.T) {
	t.Parallel()
	app := openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(
			blade.WithGuard("broken", func(context.Context) bool { panic("unavailable") }),
			blade.WithExtensions(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
				"test": `@auth(){{ "BAD" }}@endauth
@guest(){{ "OK" }}@endguest
@auth('broken'){{ "BAD" }}@endauth
@guest('broken'){{ "BAD" }}@endguest
@auth('missing'){{ "BAD" }}@endauth
@can('missing'){{ "BAD" }}@endcan
@cannot('missing'){{ "BAD" }}@endcannot
@can(typed){{ "BAD" }}@endcan
@cannot(typed){{ "BAD" }}@endcannot`,
				"escaped": `@@auth @verbatim @can('x') @endverbatim {{ "@guest" }} {{-- @endcontext --}}`,
				"old":     `{{ old('password', 'safe') }}:{{ old('blank', 'fallback') }}{{ csrf_field() }}`,
				"head":    `{{ head() }}`,
			}))),
		)},
		Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/head", func(r *web.Request) *web.Response {
				head.Merge(r, head.Head{Title: "A < B"})
				return blade.View(r, "head", nil).ToResponse()
			})
			rt.Get("/old", func(r *web.Request) *web.Response {
				s := session.New("", nil)
				s.FlashInput(map[string]any{"password": "secret", "blank": ""})
				r.SetSession(s)
				return blade.View(r, "old", nil).ToResponse()
			})
		}},
	})
	ctx := app.Context(t.Context())
	policy := auth.Ability[testUser](func(context.Context, *testUser) error { return nil })
	for _, when := range []context.Context{ctx, auth.WithUser(ctx, &testStringUser{ID: "user"})} {
		got, err := blade.Render(when, "test", map[string]any{"typed": policy})
		want := "OK"
		if auth.ID(when) != "" {
			want = "BAD"
		} // default web resolves the active guard without naming its user type
		if err != nil || got != want {
			t.Errorf("guard render=%q, %v; want %q", got, err, want)
		}
	}
	got, err := blade.Render(ctx, "escaped", nil)
	if err != nil || strings.TrimSpace(got) != `@auth  @can('x')  @guest` {
		t.Errorf("escaped source=%q, %v", got, err)
	}
	if got := request(app, "/head"); got.Code != 200 || !strings.Contains(got.Body.String(), "<title>A &lt; B · Laravel</title>") {
		t.Errorf("head = %d %q", got.Code, got.Body.String()[:min(400, got.Body.Len())])
	}
	if got := request(app, "/old"); got.Code != 200 || !strings.HasPrefix(got.Body.String(), `safe:<input type="hidden"`) {
		t.Errorf("old = %d %q", got.Code, got.Body.String()[:min(400, got.Body.Len())])
	}
	if _, err := blade.Render(t.Context(), "test", nil); err == nil {
		t.Error("missing installation did not produce an error")
	}
}

func TestRequestSharesInIsolatedViews(t *testing.T) {
	t.Parallel()
	const child = `[{{ private ?? 'isolated' }}|@auth(){{ "A" }}@endauth|@error('field'){{ message }}@enderror|{{ old('field') }}|{{ route('form') }}|{{ config('site') }}|@csrf()]`
	opts := blade.WithExtensions(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"form":             `{{ private }}<x-input />@each('row', rows, 'row')@includeIsolated('row')`,
		"components.input": child,
		"row":              child,
	})))
	app := openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(opts, blade.WithConfig("site", "Example"))},
		Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/form", func(r *web.Request) *web.Response {
				s := session.New("", []byte(`{"token":"request-token"}`))
				s.FlashInput(map[string]any{"field": "old"})
				s.FlashErrors("", validation.Errors{{Field: "field", Messages: []string{"invalid"}}})
				r.SetSession(s)
				r = r.WithContext(auth.WithUser(r.Context(), &testUser{ID: 1}))
				return blade.View(r, "form", map[string]any{
					"private": "root-only", "rows": []string{"one"}, "old": "reserved helper",
				}).ToResponse()
			}).Name("form")
		}},
	})
	want := "root-only" + strings.Repeat(`[isolated|A|invalid|old|https://example.test/form|Example|<input type="hidden" name="_token" value="request-token" autocomplete="off">]`, 3)
	if got := request(app, "/form"); got.Code != 200 || got.Body.String() != want {
		t.Fatalf("isolated children: got %d %q, want %q", got.Code, got.Body.String(), want)
	}
}

func TestWithRequestForBareRoute(t *testing.T) {
	t.Parallel()
	app := openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(blade.WithExtensions(
			goblade.WithLoader(goblade.MemoryLoader(map[string]string{"page": `{{ csrf_token() }}`})),
		))},
		Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/", func(r *web.Request) *web.Response {
				r.SetSession(session.New("", []byte(`{"token":"bare-token"}`)))
				ctx, cancel := context.WithTimeout(blade.WithRequest(r.Context(), r), 5*time.Second)
				defer cancel()
				out, err := blade.Render(ctx, "page", nil)
				if err != nil {
					return web.Fail(err)
				}
				return web.HTML(out)
			})
		}},
	})
	if got := request(app, "/"); got.Code != 200 || got.Body.String() != "bare-token" {
		t.Fatalf("bare route = %d %q", got.Code, got.Body.String()[:min(400, got.Body.Len())])
	}
}

func TestPrependedLocations(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "banner.blade.html"), []byte("dir-banner"), 0600); err != nil {
		t.Fatal(err)
	}
	baseFS := fstest.MapFS{
		"page.blade.html":   {Data: []byte("@include('banner')|@include('footer')|@include('extra')")},
		"banner.blade.html": {Data: []byte("base-banner")},
		"footer.blade.html": {Data: []byte("base-footer")},
		"extra.blade.html":  {Data: []byte("base-extra")},
	}
	overlayFS := fstest.MapFS{
		"banner.blade.html": {Data: []byte("fs-banner")},
		"footer.blade.html": {Data: []byte("fs-footer")},
	}
	app := openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(
			blade.WithFS(baseFS),
			blade.WithPrependedFS(overlayFS),
			blade.WithPrependedDir(dir),
			blade.WithPrependedLoader(goblade.MemoryLoader(map[string]string{"extra": "loader-extra"})),
		)},
	})
	got, err := blade.Render(app.Context(t.Context()), "page", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "dir-banner|fs-footer|loader-extra"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
