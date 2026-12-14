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

func ExampleAssert() {
	recorder, response := recordAccount()
	// In a test, pass its *testing.T here.
	bladetest.Assert(exampleTestingT{}, recorder, response).
		AssertViewIs("account").
		AssertViewHas("title", "Account").
		AssertViewHasAll(map[string]any{"title": "Account", "name": "Tea & biscuits"}).
		AssertViewMissing("password").
		AssertFragment("summary").
		AssertSee("<h1>Account</h1>").
		AssertDontSee("Internal").
		AssertSeeText("Tea & biscuits").
		AssertDontSeeText("<h1>").
		AssertSeeInOrder("Account", "Tea & biscuits")
	fmt.Println("All assertions passed")
	// Output: All assertions passed
}

func ExampleRecorder_View() {
	recorder, response := recordAccount()
	view, found := recorder.View(response)
	fmt.Println(found, view.Name, view.Fragment, view.FragmentSelected)
	fmt.Println(view.Output)
	// Output:
	// true account summary true
	// <h1>Account</h1><p>Tea &amp; biscuits</p>
}

type exampleTestingT struct{}

func (exampleTestingT) Helper() {}

func (exampleTestingT) Errorf(format string, args ...any) {
	panic(fmt.Sprintf(format, args...))
}

func recordAccount() (*bladetest.Recorder, *web.Response) {
	var recorder bladetest.Recorder
	var response *web.Response
	app, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"SESSION_DRIVER": "memory",
			"APP_URL":        "https://example.test",
		}),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Packages: []laravel.Package{blade.Package(blade.WithExtensions(
			goblade.WithLoader(goblade.MemoryLoader(map[string]string{
				"account": `@fragment('summary')<h1>{{ title }}</h1><p>{{ name }}</p>@endfragment<footer>Internal</footer>`,
			})),
		))},
		Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/account", func(r *web.Request) *web.Response {
				ctx := recorder.Context(r.Context())
				response = blade.View(ctx, "account", map[string]any{
					"title": "Account",
					"name":  "Tea & biscuits",
				}).WithFragment("summary").ToResponse()
				return response
			})
		}},
	})
	if err != nil {
		panic(err)
	}
	defer app.Close()

	app.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "https://example.test/account", nil))
	return &recorder, response
}
