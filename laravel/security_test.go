package laravel_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestViteAssetOriginIgnoresRequestHost(t *testing.T) {
	for _, origin := range []string{"", "https://cdn.example.com:8443/"} {
		t.Run(origin, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeView(t, root, "public/build/manifest.json", `{"main.js":{"file":"assets/main.js","css":["assets/main.css"]}}`)
			writeView(t, root, "resources/blade/page.blade.html", `@vite('main.js')`)
			app := openApp(t, laravel.Options{
				Env: appEnv(root, false), Logger: quietLogger(),
				Packages: []laravel.Package{blade.Package(blade.WithAssetOrigin(origin))},
				Middleware: func(m *laravel.Middleware, _ *config.Config) {
					m.Remove(middleware.TrustHosts{})
				},
				Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
					rt.Get("/", func(r *web.Request) *web.Response {
						return blade.View(r, "page", nil).ToResponse()
					})
				}},
			})
			r := httptest.NewRequest("GET", "https://example.test/", nil)
			r.Host = "evil.example"
			w := httptest.NewRecorder()
			app.ServeHTTP(w, r)
			prefix := strings.TrimSuffix(origin, "/") + "/build/assets/"
			got := w.Body.String()
			if w.Code != 200 || strings.Contains(got, r.Host) ||
				!strings.Contains(got, `src="`+prefix+`main.js"`) || !strings.Contains(got, `href="`+prefix+`main.css"`) {
				t.Fatalf("Vite response = %d %q", w.Code, got)
			}
		})
	}
}

func TestViteRejectsInvalidAssetOrigin(t *testing.T) {
	for _, origin := range []string{"//cdn.example.com", "javascript:alert(1)", "https://", "https://user@cdn.example.com",
		"https://cdn.example.com/assets", "https://cdn.example.com?", "https://cdn.example.com/#", "https://cdn.example.com/%2f"} {
		app, err := laravel.New(laravel.Options{
			Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
			Packages: []laravel.Package{blade.Package(blade.WithAssetOrigin(origin))},
		})
		if err == nil {
			_ = app.Close()
			t.Errorf("accepted origin %q", origin)
		} else if !strings.Contains(err.Error(), "asset origin") {
			t.Errorf("origin %q: unexpected error %v", origin, err)
		}
	}
}

// observedList separates traversal from the evaluator's argument handling,
// without allocating the potentially large collection advertised by Len.
type observedList struct {
	size, reads int
	item        string
	onRead      func()
}

func (l *observedList) Len() int { return l.size }

func (l *observedList) At(i int) (value.Value, value.Value) {
	l.reads++
	if l.onRead != nil {
		l.onRead()
	}
	return value.Wrap(i), value.Wrap(l.item)
}

func (l *observedList) Lookup(value.Value, *budget.Budget) (value.Value, bool, error) {
	return value.Value{}, false, nil
}

func TestViteEntryListBudgetAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		name, resource string
		limits         []goblade.Option
	}{
		{"expansion", "expansion limit exceeded", []goblade.Option{goblade.MaxExpansion(8)}},
		{"work", "work limit exceeded", []goblade.Option{goblade.MaxWork(256), goblade.MaxExpansion(2_000_000)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := openTemplate(t, `@vite(entries)`, nil, tc.limits...)
			for _, n := range []int{1000, 1_000_000} {
				l := &observedList{size: n, item: "main.js"}
				_, err := blade.Render(app.Context(t.Context()), "page", map[string]any{"entries": l})
				if !errors.Is(err, goblade.ErrLimit) || !strings.Contains(err.Error(), tc.resource) || l.reads != 0 {
					t.Fatalf("n=%d: reads=%d, err=%v", n, l.reads, err)
				}
			}
		})
	}
	app := openTemplate(t, `@vite(entries)`, nil)
	ctx, cancel := context.WithCancel(app.Context(t.Context()))
	defer cancel()
	l := &observedList{size: 5, item: "main.js", onRead: cancel}
	if _, err := blade.Render(ctx, "page", map[string]any{"entries": l}); !errors.Is(err, context.Canceled) || l.reads != 1 {
		t.Fatalf("canceled @vite: reads=%d, err=%v", l.reads, err)
	}
}

func TestCanAnyTraversalBudgetAndCancellation(t *testing.T) {
	const tpl = `@canany(abilities, 'subject'){{ 'allowed' }}@endcanany`
	for _, n := range []int{10, 1_000_000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			l := &observedList{size: n, item: "edit"}
			calls := 0
			app := openTemplate(t, tpl, []blade.Option{blade.WithGate(func(_ context.Context, name string, subjects ...any) (bool, error) {
				calls++
				if name != "edit" || len(subjects) != 1 || subjects[0] != "subject" {
					t.Errorf("gate received %q: %v", name, subjects)
				}
				return false, nil
			})}, goblade.MaxIterations(2))
			_, err := blade.Render(app.Context(t.Context()), "page", map[string]any{"abilities": l})
			if !errors.Is(err, goblade.ErrLimit) || !strings.Contains(err.Error(), "iterations") || l.reads != 2 || calls != 2 {
				t.Fatalf("reads=%d, calls=%d, err=%v", l.reads, calls, err)
			}
		})
	}
	t.Run("work", func(t *testing.T) {
		l := &observedList{size: 1_000_000, item: "edit"}
		calls := 0
		app := openTemplate(t, tpl, []blade.Option{blade.WithGate(func(context.Context, string, ...any) (bool, error) {
			calls++
			return false, nil
		})}, goblade.MaxWork(512))
		_, err := blade.Render(app.Context(t.Context()), "page", map[string]any{"abilities": l})
		if !errors.Is(err, goblade.ErrLimit) || !strings.Contains(err.Error(), "work") || calls == 0 || calls > 512 || l.reads != calls {
			t.Fatalf("reads=%d, calls=%d, err=%v", l.reads, calls, err)
		}
	})
	t.Run("early success", func(t *testing.T) {
		l := &observedList{size: 1_000_000, item: "edit"}
		app := openTemplate(t, tpl, []blade.Option{blade.WithGate(func(context.Context, string, ...any) (bool, error) {
			return true, nil
		})}, goblade.MaxIterations(1))
		got, err := blade.Render(app.Context(t.Context()), "page", map[string]any{"abilities": l})
		if err != nil || got != "allowed" || l.reads != 1 {
			t.Fatalf("reads=%d, got=%q, err=%v", l.reads, got, err)
		}
	})
	t.Run("cancel during traversal", func(t *testing.T) {
		l := &observedList{size: 10, item: "edit"}
		calls := 0
		app := openTemplate(t, tpl, []blade.Option{blade.WithGate(func(context.Context, string, ...any) (bool, error) {
			calls++
			return false, nil
		})})
		ctx, cancel := context.WithCancel(app.Context(t.Context()))
		defer cancel()
		l.onRead = cancel
		_, err := blade.Render(ctx, "page", map[string]any{"abilities": l})
		if !errors.Is(err, context.Canceled) || calls != 0 || l.reads != 1 {
			t.Fatalf("reads=%d, calls=%d, err=%v", l.reads, calls, err)
		}
	})
}

func TestPrecompilerRejectsOversizeIntermediateBeforeLowering(t *testing.T) {
	const limit = 64
	for _, n := range []int{limit + 1, 1 << 20} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			// Lowering an invalid @inject would yield a syntax error. Its
			// presence distinguishes an early size check from a late one.
			const bad = "@inject(bad)"
			app := openTemplate(t, "rewrite me", []blade.Option{
				blade.WithPrecompiler(func(goblade.Source) (string, error) {
					return bad + strings.Repeat("x", n-len(bad)), nil
				}),
			}, goblade.MaxSourceBytes(limit))
			if _, err := blade.Render(app.Context(t.Context()), "page", nil); !errors.Is(err, goblade.ErrLimit) {
				t.Fatalf("oversized intermediate: %v", err)
			}
		})
	}
	app := openTemplate(t, "rewrite me", []blade.Option{
		blade.WithPrecompiler(func(goblade.Source) (string, error) { return "@inject(bad)", nil }),
	}, goblade.MaxSourceBytes(limit))
	if _, err := blade.Render(app.Context(t.Context()), "page", nil); !errors.Is(err, goblade.ErrSyntax) {
		t.Fatalf("small intermediate did not reach lowering: %v", err)
	}
}

func openTemplate(t *testing.T, tpl string, opts []blade.Option, extra ...goblade.Option) *laravel.App {
	t.Helper()
	opts = append(opts, blade.WithExtensions(append([]goblade.Option{
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{"page": tpl})),
	}, extra...)...))
	return openApp(t, laravel.Options{
		Env: appEnv(t.TempDir(), false), Logger: quietLogger(),
		Packages: []laravel.Package{blade.Package(opts...)},
	})
}
