package laravel_test

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/bladetest"
	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestCookbookLaravelViewsAndBladetest(t *testing.T) {
	t.Parallel()
	var recorder bladetest.Recorder
	var captured *web.Response

	app, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_BASE_PATH":  t.TempDir(),
			"SESSION_DRIVER": "memory",
			"APP_URL":        "https://example.test",
		}),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Remove(middleware.EncryptCookies{})
		},
		Packages: []laravel.Package{
			blade.Package(
				blade.WithConfig("app.name", "Town Hall"),
				blade.WithGate(func(ctx context.Context, ability string, _ ...any) (bool, error) {
					return auth.ID(ctx) != "" && ability == "edit-account", nil
				}),
				blade.WithExtensions(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
					"account": strings.Join([]string{
						`<header>{{ config('app.name') }}</header>`,
						`@fragment('form')`,
						`<form method="post" action="{{ route('account.update') }}">`,
						`@method('PATCH')`,
						`<h1>{{ title }}</h1>`,
						`@can('edit-account')<button>Save</button>@endcan`,
						`</form>`,
						`@endfragment`,
					}, "\n"),
				}))),
			),
		},
		Routes: laravel.Routes{
			Web: func(rt *routing.Router, _ *config.Config) {
				rt.Patch("/account", func(*web.Request) *web.Response {
					return web.NoContent()
				}).Name("account.update")
				rt.Get("/account", func(r *web.Request) *web.Response {
					user := struct{ ID int }{7}
					ctx := auth.WithUser(recorder.Context(r.Context()), &user)
					res := blade.View(ctx, "account", map[string]any{"title": "Account"}).
						WithFragment("form").
						ToResponse()
					captured = res
					return res
				})
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "https://example.test/account", nil))
	if rec.Code != 200 {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}

	bladetest.Assert(t, &recorder, captured).
		AssertViewIs("account").
		AssertViewHas("title", "Account").
		AssertFragment("form").
		AssertSee("https://example.test/account").
		AssertSee("Save").
		AssertDontSee("Town Hall")
}
