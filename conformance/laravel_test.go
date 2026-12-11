package conformance

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/collections"
	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

type oracleUser struct {
	ID   int
	Name string `blade:"name"`
}

func (u oracleUser) AuthIdentifier() string    { return strconv.Itoa(u.ID) }
func (u oracleUser) AuthPassword() string      { return "" }
func (u oracleUser) AuthRememberToken() string { return "" }

type fixtureErrors []web.InputError

func oracleErrors(v any) (fixtureErrors, error) {
	bags, ok := v.(*collections.Collection)
	if !ok {
		return nil, fmt.Errorf("invalid error bags: %T", v)
	}
	var out fixtureErrors
	for i := 0; i < bags.Len(); i++ {
		name, bag := bags.At(i)
		fields, ok := bag.Unwrap().(*collections.Collection)
		if !ok {
			return nil, fmt.Errorf("invalid error bag: %v", name.Unwrap())
		}
		entry := web.InputError{Bag: fmt.Sprint(name.Unwrap())}
		for j := 0; j < fields.Len(); j++ {
			key, value := fields.At(j)
			messages, ok := value.Unwrap().([]any)
			if !ok {
				return nil, fmt.Errorf("invalid error messages: %v", key.Unwrap())
			}
			for _, message := range messages {
				entry.Fields.Add(fmt.Sprint(key.Unwrap()), fmt.Sprint(message))
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

func renderLaravelFixture(t *testing.T, c fixture, views map[string]string, data map[string]any, setup fixtureSetup) (string, error) {
	t.Helper()
	return renderLaravelFixtureWith(t, c, views, data, setup, nil, nil)
}

func renderLaravelFixtureWith(t *testing.T, c fixture, views map[string]string, data map[string]any, setup fixtureSetup, extra []goblade.Option, stats *goblade.CompiledStats) (string, error) {
	t.Helper()
	root := t.TempDir()
	public := filepath.Join(root, "public")
	if err := os.MkdirAll(public, 0700); err != nil {
		t.Fatal(err)
	}
	opts := []blade.Option{
		blade.WithExtensions(append(fixtureOptions(views, setup), extra...)...),
		blade.WithInjection("rates", map[string]any{"convert": func(amount int, from, to string) (int, error) {
			if from != "EUR" || to != "USD" {
				return 0, fmt.Errorf("unregistered fixture exchange pair")
			}
			return amount * 11 / 10, nil
		}}),
		blade.WithGate(func(_ context.Context, name string, _ ...any) (bool, error) {
			return setup.Abilities[name], nil
		}),
	}
	switch setup.Vite {
	case "":
	case "hot":
		copyAsset(t, filepath.Join(c.dir, "../../../php/vite-hot.txt"), filepath.Join(public, "hot"))
	case "manifest":
		opts = append(opts, blade.WithAssetOrigin("https://example.test"))
		copyAsset(t, filepath.Join(c.dir, "../../../php/public/build/manifest.json"), filepath.Join(public, "build/manifest.json"))
	case "case-manifest":
		opts = append(opts, blade.WithAssetOrigin("https://example.test"))
		assets := vite.New(filepath.Join(c.dir, "public"))
		assets.BuildDir = "custom"
		opts = append(opts, blade.WithViteDirectory("custom", assets))

	default:
		t.Fatalf("unknown Vite setup %q", setup.Vite)
	}

	env := config.NewEnv(map[string]string{
		"APP_BASE_PATH":  root,
		"APP_ENV":        cmp.Or(setup.Environment, "production"),
		"APP_URL":        "https://example.test",
		"SESSION_DRIVER": "memory",
	})
	requestURL := cmp.Or(setup.URL, "https://example.test/places")
	app, err := laravel.New(laravel.Options{
		Env:      env,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Packages: []laravel.Package{blade.Package(opts...)},
		Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
			registerOracleRoutes(rt)
			rt.Get("/__blade_fixture", func(r *web.Request) *web.Response {
				token, _ := setup.Session["_token"].(string)
				if setup.Session != nil || setup.OldInput != nil {
					payload, err := json.Marshal(map[string]any{"token": token, "data": setup.Session})
					if err != nil {
						return web.Fail(err)
					}
					s := session.New("", payload)
					s.FlashInput(setup.OldInput)
					r.SetSession(s)
				}
				ctx := blade.WithContextValues(r.Context(), setup.Context)
				if setup.User != nil {
					ctx = auth.WithUser(ctx, setup.User)
				}
				r = r.WithContext(ctx)
				env, err := blade.Environment(r)
				if err != nil {
					return web.Fail(err)
				}
				bindPaginators(r, data, env)
				errs, _ := data["errors"].(fixtureErrors)
				delete(data, "errors")
				out := blade.View(r, "template", data, goblade.StrictMissingKeys(setup.ExpectedError == "ErrorException"), goblade.WithCompiledStats(stats))
				for i := range errs {
					out.WithErrors(&errs[i])
				}
				if setup.Fragment != nil && (setup.FragmentIf == nil || *setup.FragmentIf) {
					out.WithFragment(*setup.Fragment)
				}
				return out.ToResponse()
			})
		}},
	})
	if err != nil {
		return "", err
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	host, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(requestURL, "https://"), "http://"), "/")
	scheme, _, _ := strings.Cut(requestURL, "://")
	request := httptest.NewRequest("GET", scheme+"://"+host+"/__blade_fixture", nil)
	rec := httptest.NewRecorder()
	var captured web.Captured
	app.ServeHTTP(rec, web.Capture(request, &captured))
	if rec.Code != http.StatusOK {
		if captured.Cause != nil {
			return "", captured.Cause
		}
		return "", fmt.Errorf("Laravel fixture response status %d: %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String(), nil
}

func copyAsset(t *testing.T, from, to string) {
	t.Helper()
	contents := readFile(t, from)
	if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, contents, 0600); err != nil {
		t.Fatal(err)
	}
}

func registerOracleRoutes(rt *routing.Router) {
	for name, uri := range map[string]string{
		"home": "/", "libraries.index": "/libraries",
		"libraries.country": "/libraries/{country}", "places.show": "/places/{country}/{city}",
		"feedback.edit": "/feedback/{review}/edit", "destination": "/destination",
	} {
		rt.Get(uri, func(*web.Request) *web.Response { return web.NoContent() }).Name(name)
	}
}
