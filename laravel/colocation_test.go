package laravel_test

import (
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestColocation(t *testing.T) {
	for _, debug := range []bool{false, true} {
		t.Run(fmt.Sprintf("debug=%t", debug), func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeView(t, root, "resources/views/native.html", `<p>disk {{.Title}}</p>`)
			// A Go-template parser cannot even parse the single-quoted
			// multi-character literal in this Blade-only source.
			writeView(t, root, "resources/blade/home.blade.html", `@if(true)<x-alert />{{ 'disk' }}@endif`)
			writeView(t, root, "resources/blade/components/alert.blade.html", `<b>disk</b>`)
			writeView(t, root, "resources/blade/vendor/ui/widget.blade.html", `disk override`)
			opts := laravel.Options{
				Env:    appEnv(root, debug),
				Logger: quietLogger(),
				Views:  fstest.MapFS{"native.html": {Data: []byte(`<p>embedded {{.Title}}</p>`)}},
				Packages: []laravel.Package{blade.Package(blade.WithFS(fstest.MapFS{
					"home.blade.html":             {Data: []byte(`@if(true)<x-alert />{{ 'embedded' }}@endif`)},
					"components/alert.blade.html": {Data: []byte(`<b>embedded</b>`)},
					"vendor/ui/widget.blade.html": {Data: []byte(`embedded override`)},
				}))},
				Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
					rt.Get("/native", func(*web.Request) *web.Response { return web.View("native", map[string]string{"Title": "Go"}) })
					rt.Get("/blade", func(r *web.Request) *web.Response { return blade.View(r, "home", nil).ToResponse() })
					rt.Get("/vendor", func(r *web.Request) *web.Response { return blade.View(r, "ui::widget", nil).ToResponse() })
				}},
			}
			app := openApp(t, opts)
			source := "embedded"
			if debug {
				source = "disk"
			}
			for path, want := range map[string]string{
				"/native": "<p>" + source + " Go</p>",
				"/blade":  "<b>" + source + "</b>" + source,
				"/vendor": source + " override",
			} {
				res := request(app, path)
				if res.Code != 200 || res.Body.String() != want {
					t.Errorf("%s got %d %q, want %q", path, res.Code, res.Body.String()[:min(200, res.Body.Len())], want)
				}
			}
			writeView(t, root, "resources/blade/home.blade.html", `@if(true)<b>reloaded Blade</b>@endif`)
			got := request(app, "/blade")
			want := "<b>embedded</b>embedded"
			if debug {
				want = "<b>reloaded Blade</b>"
			}
			if got.Code != 200 || got.Body.String() != want {
				t.Fatalf("reload: got %d %q, want %q", got.Code, got.Body.String()[:min(200, got.Body.Len())], want)
			}
		})
	}
}

func writeView(t *testing.T, root, path, text string) {
	t.Helper()
	name := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func appEnv(root string, debug bool) *config.Env {
	return config.NewEnv(map[string]string{
		"APP_BASE_PATH": root, "APP_DEBUG": fmt.Sprint(debug),
		"APP_ENV": "production", "APP_URL": "https://example.test", "SESSION_DRIVER": "memory",
	})
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func openApp(t *testing.T, opts laravel.Options) *laravel.App {
	t.Helper()
	app, err := laravel.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	return app
}

func request(app *laravel.App, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "https://example.test"+path, nil))
	return w
}
