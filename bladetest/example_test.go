package bladetest_test

import (
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/bladetest"
	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func ExampleRecorder() {
	var recorder bladetest.Recorder
	app, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"SESSION_DRIVER": "memory",
			"APP_URL":        "https://example.test",
		}),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Packages: []laravel.Package{blade.Package(blade.WithExtensions(
			goblade.WithLoader(goblade.MemoryLoader(map[string]string{
				"account": `<h1>{{ title }}</h1>`,
			})),
		))},
		Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/account", func(r *web.Request) *web.Response {
				r = r.WithContext(recorder.Context(r.Context()))
				return blade.View(r, "account", map[string]any{"title": "Account"}).ToResponse()
			})
		}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer app.Close()

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "https://example.test/account", nil))
	fmt.Println(rec.Code, rec.Body.String())
	// Output: 200 <h1>Account</h1>
}
