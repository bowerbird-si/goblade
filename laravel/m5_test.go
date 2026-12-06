package laravel_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bowerbird-si/goblade"
	blade "github.com/bowerbird-si/goblade/laravel"
	gobladeMail "github.com/bowerbird-si/goblade/mail"
	"github.com/bowerbird-si/goblade/pagination"
	"github.com/bowerbird-si/goblade/translate"
	"go.laravel.com"
	"go.laravel.com/config"
	lmail "go.laravel.com/mail"
	"go.laravel.com/middleware"
	lp "go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func m5Dictionary(t *testing.T) *translate.Translator {
	t.Helper()
	tr, err := translate.New("fr", "en", translate.MemoryLoader{
		"en.json": map[string]any{"Welcome": "Welcome home"},
		"fr.json": map[string]any{"Welcome": "Bienvenue"},
		"nl.json": map[string]any{
			"Welcome": "Welkom", "Pagination Navigation": "Paginanavigatie",
			"Go to page :page": "Naar pagina :page",
		},
		"nl/pagination.json": map[string]any{"previous": "Vorige", "next": "Volgende"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func m5Locale(r *web.Request) string { return r.Header.Get("X-Locale") }

func TestRequestLocaleForViewRenderAndRegion(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"page.blade.html":   {Data: []byte(`@lang('Welcome')`)},
		"region.blade.html": {Data: []byte(`before @region('main'){{ __('Welcome') }}@endregion after`)},
	}
	app := openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(blade.WithFS(files),
			blade.WithTranslator(m5Dictionary(t)), blade.WithLocale("en"), blade.WithLocaleResolver(m5Locale),
			blade.WithExtensions(goblade.WithRegionView("region")))},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Remove(middleware.EncryptCookies{})
		},
		Routes: laravel.Routes{
			Web: func(rt *routing.Router, _ *config.Config) {
				rt.Get("/view", func(r *web.Request) *web.Response {
					return blade.View(r, "page", nil).ToResponse()
				})
			},
			API: func(rt *routing.Router, _ *config.Config) {
				rt.Get("/render", func(r *web.Request) *web.Response {
					ctx, cancel := context.WithCancel(r.Context())
					defer cancel()
					out, err := blade.Render(ctx, "page", nil)
					if err != nil {
						return web.Fail(err)
					}
					return web.HTML(out)
				})
				rt.Get("/region", func(r *web.Request) *web.Response {
					env, err := blade.Environment(r)
					if err != nil {
						return web.Fail(err)
					}
					key, err := env.TrustedView("region")
					if err != nil {
						return web.Fail(err)
					}
					out, err := blade.RenderRegion(r, key, "main", nil)
					if err != nil {
						return web.Fail(err)
					}
					return web.HTML(out)
				})
			},
		},
	})
	for path, prefix := range map[string]string{"/view": "web", "/api/render": "api", "/api/region": "api"} {
		t.Run(prefix+path, func(t *testing.T) {
			for _, test := range []struct{ locale, want string }{
				{"nl", "Welkom"}, {"fr", "Bienvenue"}, {"", "Welcome home"},
			} {
				got := m5Request(app, path, test.locale)
				if got.Code != 200 || got.Body.String() != test.want {
					t.Errorf("%s (%q) = %d %q, want %q", path, test.locale, got.Code, got.Body.String(), test.want)
				}
			}
		})
	}
}

func m5Request(app *laravel.App, path, locale string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "https://example.test"+path, nil)
	r.Header.Set("X-Locale", locale)
	app.ServeHTTP(w, r)
	return w
}

func TestLaravelPaginationStockAndAppOverrides(t *testing.T) {
	t.Parallel()
	type renderer interface {
		Render(context.Context, *goblade.Environment, ...pagination.RenderOption) (goblade.HTML, error)
	}
	root := t.TempDir()
	writeView(t, root, "resources/blade/vendor/pagination/tailwind.blade.html", `length|{{ __('Welcome') }}|{{ paginator.Total() }}`)
	writeView(t, root, "resources/blade/vendor/pagination/simple-tailwind.blade.html", `simple|{{ __('Welcome') }}|{{ paginator.NextPageURL() }}`)
	page := lp.Page{Number: 2, Size: 1}
	cursor := lp.NewCursor([]int{2}, page, lp.Cursor{}, lp.Cursor{Values: map[string]any{"id": 2}})
	cases := map[string]struct {
		page       renderer
		stockView  string
		wantURL    string
		wantCustom string
	}{
		"length": {pagination.FromPaginator(lp.New([]int{2}, 4, page)), "bootstrap-5", "/?page=3", "length|Welkom|4"},
		"simple": {pagination.FromSimplePaginator(lp.NewSimple([]int{2, 3}, page)), "simple-bootstrap-5", "/?page=3", "simple|Welkom|/?page=3"},
		"cursor": {pagination.FromCursorPaginator(cursor), "simple-bootstrap-5", cursor.NextPageURL(), "simple|Welkom|" + cursor.NextPageURL()},
	}
	app := openApp(t, laravel.Options{
		Env: appEnv(root, false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(blade.WithTranslator(m5Dictionary(t)), blade.WithLocaleResolver(m5Locale))},
		Routes: laravel.Routes{API: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/{kind}/{view}", func(r *web.Request) *web.Response {
				env, err := blade.Environment(r)
				if err != nil {
					return web.Fail(err)
				}
				c := cases[r.PathValue("kind")]
				var opts []pagination.RenderOption
				if r.PathValue("view") == "stock" {
					opts = append(opts, pagination.Template(c.stockView))
				}
				out, err := c.page.Render(r, env, opts...)
				if err != nil {
					return web.Fail(err)
				}
				return web.HTML(out.String())
			})
		}},
	})
	for name, c := range cases {
		got := m5Request(app, "/api/"+name+"/stock", "nl")
		for _, want := range []string{"Volgende", `href="` + c.wantURL + `"`} {
			if got.Code != 200 || !strings.Contains(got.Body.String(), want) {
				t.Errorf("%s stock (%d) missing %q in %q", name, got.Code, want, got.Body.String())
			}
		}
		got = m5Request(app, "/api/"+name+"/override", "nl")
		if got.Code != 200 || got.Body.String() != c.wantCustom {
			t.Errorf("%s override = %d %q, want %q", name, got.Code, got.Body.String(), c.wantCustom)
		}
	}
}

func TestLaravelPaginationExplicitNamespace(t *testing.T) {
	t.Parallel()
	app := openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(blade.WithNamespace("pagination",
			goblade.MemoryLoader(map[string]string{"tailwind": `explicit:{{ paginator.Total() }}`})))},
	})
	ctx := app.Context(t.Context())
	env, err := blade.Environment(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pagination.NewLengthAware([]int{2}, 5, 1, 2).Render(ctx, env)
	if err != nil || out.String() != "explicit:5" {
		t.Fatalf("explicit pagination namespace = %q, %v", out.String(), err)
	}
}

type m5Transport struct{ sent *lmail.Email }

func (t *m5Transport) Send(_ context.Context, email *lmail.Email) error {
	t.sent = email
	return nil
}

func TestLaravelRenderMailSendAndQueue(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"mail/receipt.blade.html": {Data: []byte(`<x-mail::message>
## {{ __('Welcome') }}

{{ order_label }} {{ id }}
</x-mail::message>`)},
		"vendor/mail/html/header.blade.html": {Data: []byte(`@props(['url'])<tr><td><a href="{{ url }}">HTML header: {{ slot }}</a></td></tr>`)},
		"vendor/mail/text/header.blade.html": {Data: []byte(`@props(['url'])Text header: {{ slot }} at {{ url }}`)},
	}
	base := lmail.Message{
		Subject: "Receipt", To: []lmail.Address{{Email: "buyer@example.test"}},
		View: "wrong-view", TextView: "wrong-text-view", HTML: "stale", Text: "stale",
	}
	var message lmail.Message
	app := openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false).With(map[string]string{"APP_NAME": "Town Hall"}), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(blade.WithFS(files), blade.WithTranslator(m5Dictionary(t)),
			blade.WithLocale("en"), blade.WithLocaleResolver(m5Locale),
			blade.WithExtensions(goblade.WithShare("order_label", "Order")))},
		Routes: laravel.Routes{API: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/mail", func(r *web.Request) *web.Response {
				var err error
				message, err = blade.RenderMail(r, base, "mail.receipt", map[string]any{"id": 42}, gobladeMail.Theme("default"))
				if err != nil {
					return web.Fail(err)
				}
				return web.NoContent()
			})
		}},
	})
	got := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "https://example.test/api/mail", nil)
	req.Header.Set("X-Locale", "nl")
	var captured web.Captured
	app.ServeHTTP(got, web.Capture(req, &captured))
	if got.Code != 204 {
		t.Fatalf("render mail returned %d: %s (cause: %v)", got.Code, got.Body.String(), captured.Cause)
	}
	if message.View != "" || message.TextView != "" || message.Subject != base.Subject || message.To[0] != base.To[0] {
		t.Fatalf("message view names or envelope are incorrect: %+v", message)
	}
	for body, want := range map[string][]string{
		message.HTML: {`lang="nl"`, `<title>Town Hall</title>`, `href="https://example.test"`, "HTML header: Town Hall", "<h2", "Welkom", "Order 42"},
		message.Text: {"Text header: Town Hall at https://example.test", "## Welkom", "Order 42"},
	} {
		for _, needle := range want {
			if !strings.Contains(body, needle) {
				t.Errorf("mail body missing %q: %.1000s", needle, body)
			}
		}
	}
	ctx := app.Context(t.Context())
	background, err := blade.RenderMail(ctx, base, "mail.receipt", map[string]any{"id": 43})
	if err != nil || !strings.Contains(background.HTML, `lang="en"`) || !strings.Contains(background.Text, "## Welcome home") {
		t.Fatalf("background mail default locale = %q, %v", background.Text, err)
	}

	assertBodies := func(email *lmail.Email) error {
		if email == nil || email.HTML != message.HTML || email.Text != message.Text {
			return fmt.Errorf("mailer changed the rendered HTML or text")
		}
		return nil
	}
	outbox := &m5Transport{}
	var queued *lmail.Email
	cfg := config.Default()
	cfg.Mail.Mailer = "record"
	cfg.Mail.FromAddress = "store@example.test"
	mailer, err := lmail.New(lmail.Options{
		Config: cfg, Transports: map[string]lmail.Transport{"record": outbox},
		Queue: func(_ context.Context, entry lmail.QueuedEmail, payload []byte) error {
			if err := assertBodies(entry.Email); err != nil {
				return err
			}
			return json.Unmarshal(payload, &queued)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := mailer.Send(ctx, message); err != nil {
		t.Fatal(err)
	}
	if err := assertBodies(outbox.sent); err != nil {
		t.Fatal(err)
	}
	if err := mailer.Queue(ctx, message); err != nil {
		t.Fatal(err)
	}
	if err := assertBodies(queued); err != nil {
		t.Fatal(err)
	}
}
