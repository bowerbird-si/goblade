# Troubleshooting

Common fixes for Go-first booleans, ErrMissingKey, null coalescing, unknown directives, RenderFragment fallbacks, resources/blade paths and limits.

## `ErrType` on `@if(count)` or string concatenation

**Symptom:** `@if(count)` or `{{ a . b }}` fails with `goblade.ErrType` or `goblade.ErrSyntax`.

**Cause:** Goblade uses Go-first expressions, not PHP coercion. Conditions must evaluate to a `bool` (integers and strings are not truthy), and string concatenation uses `+` rather than `.`.

**Fix:** Write explicit boolean expressions such as `@if(count > 0)` or `@if(name != '')`, and concatenate strings with `{{ a + b }}`.

## Missing struct fields render empty or fail with `ErrMissingKey`

**Symptom:** `{{ user.name }}` prints nothing (or returns `goblade.ErrMissingKey` when `WithStrictMissingKeys(true)` is enabled).

**Cause:** Go struct field access is case-sensitive and only reads exported fields (or names defined via a `blade:"alias"` struct tag). Fields tagged `blade:"-"` are hidden intentionally.

**Fix:** Match the exported Go field name (`{{ user.Name }}`), add a `blade:"name"` tag, or use `user['name']` for a `map[string]any`.

## `??` does not replace `0`, `false`, or `""`

**Symptom:** `{{ count ?? 1 }}` renders `0` instead of `1`, and `{{ label ?? 'Untitled' }}` renders an empty string.

**Cause:** `??` is a null-coalescing operator: it triggers only for `nil` or a missing key, never for zero values (`0`, `false`, `""`).

**Fix:** Use a ternary expression (`{{ label != '' ? label : 'Untitled' }}`) when you want to fall back on empty strings or zero values.

## A directive appears literally in the HTML output

**Symptom:** `@customBadge('new')` or `@csrf` prints as literal text in the rendered HTML.

**Cause:** Unknown directive names stay literal in Blade output. Either the custom directive was not registered on the `Engine` (`WithDirectiveFunc`, `WithBlockDirective`, `WithLazyBlockDirective`, `WithCondition`), or a Laravel-only directive (`@csrf`, `@error`, `@auth`, `@can`, `@vite`) was rendered on a standalone `goblade.New(...)` engine without the `goblade/laravel` adapter.

**Fix:** Register custom directives on the `Engine` (or via `blade.WithExtensions(...)` in Laravel), and use `goblade/laravel` for request-scoped directives.

## `RenderFragment` returns the entire page instead of an error

**Symptom:** `engine.RenderFragment("orders.index", "typo", data)` succeeds and returns the full HTML page.

**Cause:** Matching Laravel Blade's `@fragment` behavior, if no fragment with the requested name is captured during the render, Goblade returns the full rendered view.

**Fix:** Verify the exact fragment name against `@fragment('...')` in the template, and validate any request-provided fragment name against a fixed allowlist in Go.

## `blade.Package` cannot find templates placed in `resources/views`

**Symptom:** `blade.View(r, "account", data)` fails with `goblade.ErrMissingView` even though `resources/views/account.blade.html` exists.

**Cause:** `goblade/laravel` defaults to `resources/blade` (`blade.DefaultRoot`) so Blade templates stay separate from Laravel for Go's native `html/template` views in `resources/views`.

**Fix:** Place Blade templates under `resources/blade/` (for example `resources/blade/account.blade.html`), or pass `blade.WithFS(subFS)` with an embedded `fs.FS` rooted at your Blade directory.

## `@csrf` renders nothing or `config('app.name')` is empty

**Symptom:** `@csrf` emits an empty string, or `{{ config('app.name') }}` renders nothing.

**Cause:**
1. `@csrf` emits no hidden input when the request has no active session token (for example, on a `Bare` route without session/CSRF middleware, or when a derived context on a bare route did not attach the request via `blade.WithRequest(r.Context(), r)`).
2. `config(key)` only exposes keys explicitly allowlisted with `blade.WithConfig(key, value)`.

**Fix:** Run the route on the `Web` middleware stack (or attach the request with `blade.WithRequest`), and register public config keys explicitly with `blade.WithConfig("app.name", "Town Hall")`.

## `ErrLimit` during loops or nested fragments

**Symptom:** Rendering fails with `goblade.ErrLimit`.

**Cause:** Goblade enforces default budgets across the whole render tree (`MaxSourceBytes` 4 MiB, `MaxParseDepth` 256, `MaxDepth` 64, `MaxOutputBytes` 8 MiB, `MaxIterations` 100,000, `MaxExpansion` 100,000, `MaxDataDepth` 128). Nested `@fragment` captures count their retained output separately from the main buffer.

**Fix:** Check for accidental infinite loops or recursive includes first; for legitimately large pages, raise the specific option on `goblade.New(...)` (or via `blade.WithExtensions(...)`), and keep `MaxWork` set if you want a hard ceiling on interpreter work.

## `AttributeBag.HTML()` silently drops attributes or `TrustedHTML` risk

**Symptom:** `bag.HTML()` outputs an empty string on invalid attributes, or raw HTML fails with `ErrUntrustedHTML`.

**Cause:** `AttributeBag.HTML()` returns empty markup when serialization fails (for example, an array value or invalid attribute name), whereas `bag.RenderHTML()` returns the underlying error. `TrustedHTML` bypasses HTML escaping and should never wrap untrusted user input.

**Fix:** Call `bag.RenderHTML()` in Go when you want to handle serialization errors explicitly, use `InsertBound` for dynamic attribute values, and reserve `goblade.TrustedHTML` for application-owned or independently sanitized HTML.
