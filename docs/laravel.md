# Laravel for Go

Register the Goblade adapter in your Laravel application to render Blade views with request-scoped helpers.

The adapter targets Laravel for Go 0.2. Append its package to the
`Packages` in your existing `laravel.Options` before starting the application.

```go
import (
    blade "github.com/bowerbird-si/goblade/laravel"
    "go.laravel.com"
    "go.laravel.com/web"
)

func addBlade(opts *laravel.Options) {
    opts.Packages = append(opts.Packages,
        blade.Package(blade.WithConfig("app.name", "Town Hall")),
    )
}

func account(r *web.Request) *web.Response {
    return blade.View(r, "account", map[string]any{"title": "Account"}).
        ToResponse()
}
```

Place the view at `resources/blade/account.blade.html` under the application
base path. Native Go templates still live under `resources/views`. Debug
mode reads the live Blade directory. For deployment you can pass
`WithFS(files)` with an embedded filesystem already narrowed to the
Blade root. `WithNamespace` supplies package views and
`resources/blade/vendor/<namespace>/` supplies local overrides.

```blade
<h1>{{ title }} · {{ config('app.name') }}</h1>
<form method="post" action="{{ route('account.update') }}">
    @csrf
    @method('PATCH')
    <input name="display_name" value="{{ old('display_name', '') }}">
    @error('display_name')<p>{{ message }}</p>@enderror
    <button>Save</button>
</form>
```

Name the route in the application and use its session and CSRF middleware.
`@csrf` emits no field when there is no session token. Request helpers are
available in components, `@each` rows, and isolated includes. Ordinary
view data still needs to be passed explicitly to those views. Use
`WithErrors` to attach a `*web.InputError` without flashing it to
the session. `@error('field', 'bag')` exposes the first message as
`message`. `@session('key')` and `@context('key')` expose a local
`value` inside the block. The latter reads values supplied with
`WithContextValues`. `@env` and `@production` read the application's
configured environment. Register `WithInjection` aliases for
`@inject(name, 'alias')`.

Use `@auth` and `@guest` for the default guard, or register additional
guards with `WithGuard`. Supply `WithGate` to resolve named checks for
`@can`, `@cannot`, and `@canany`. A failed resolver is not a denial that
`@cannot` can turn into permission. Protect the routes and operations
themselves, not just their rendered links.

`config()` exposes only values registered with `WithConfig`. An unknown
key uses the provided fallback or nil. The `route` helper generates a
URL for a named route and returns an error on lookup or parameter failure.
Use named route parameters, for example `route('account.show', {id: user.ID})`.
Use `@vite` and `@viteReactRefresh` with the application's Vite
configuration. Production asset URLs are root-relative by default.
Set `blade.WithAssetOrigin("https://cdn.example.com")` for a fixed origin.
The request's host does not determine the asset origin, and the option does
not change URLs from a configured hot server.

`View(...).WithFragment("results")` selects a fragment when the response
is finalized. `Render` returns the rendered string or error without
building an HTTP response. Use `RenderRegion` for independent entry into
an engine-catalogued region. All three entry points accept a context derived
from `r.Context()` and keep the request's session and authentication data on
the standard Web and API stacks. On a bare route, attach the request before
deriving a context, for example `ctx := blade.WithRequest(r.Context(), r)`.

## Test rendered responses

Create a `bladetest.Recorder` and attach `recorder.Context(r.Context())` to
the request before rendering. Once Laravel has finalized the response, pass
the same response object to the assertion helper.

```go
bladetest.Assert(t, &recorder, response).
    AssertViewIs("account").
    AssertViewHas("title", "Account").
    AssertSee("Save")
```

The recorder captures the requested fragment and a bounded snapshot of data
and output. Use `recorder.View(response)` to read the snapshot and check
its truncation flags. It is not a production log.
