# Troubleshooting

Common fixes for Go-first booleans, `ErrMissingKey`, null coalescing, unknown directives, `RenderFragment` fallbacks, `resources/blade` paths, and limits.

## Error reference

Match sentinel categories with `errors.Is(err, target)` and unwrap `*goblade.Error` with `errors.As(err, &bladeErr)` for `View`, `File`, `Line`, `Col`, `Snippet`, and `Stack` (log internally; never expose raw template diagnostics to HTTP clients):

```go
var bladeErr *goblade.Error
if errors.Is(err, goblade.ErrMissingView) {
	http.NotFound(w, r)
	return
}
if errors.As(err, &bladeErr) {
	log.Printf("view=%s %s:%d:%d: %s", bladeErr.View, bladeErr.File, bladeErr.Line, bladeErr.Col, bladeErr.Message)
}
```

| Sentinel | Cause | Typical fix |
| --- | --- | --- |
| `goblade.ErrSyntax` | Invalid template or expression syntax (e.g. PHP `.` concatenation or unclosed directive). | Switch to Go-first expression syntax and run `goblade check`. |
| `goblade.ErrType` | Statically invalid expression or binding (e.g. non-boolean `@if(count)`). | Use explicit boolean comparisons (`@if(count > 0)`) or compatible types. |
| `goblade.ErrRender` | Runtime evaluation error, helper error, nil engine/writer, or recovered panic. | Inspect `bladeErr.Message`, `Line`, and `Stack` in server logs. |
| `goblade.ErrLimit` | Resource budget exceeded (`MaxSourceBytes`, `MaxParseDepth`, `MaxDepth`, `MaxOutputBytes`, `MaxIterations`, `MaxExpansion`, `MaxDataDepth`, or `MaxWork`). | Check for recursive includes or loops first, then raise the specific engine limit if needed. |
| `goblade.ErrMissingView` | No configured loader found the requested view, include, or component. | Check view spelling and loader root (`resources/blade` by default in `goblade/laravel`). |
| `goblade.ErrMissingKey` | Absent field or key while `WithStrictMissingKeys(true)` is enabled. | Match the exported Go field name, add a `blade:"alias"` struct tag, or supply a fallback with `??`. |
| `goblade.ErrJSONEncoding` | `@json` / `@js` serialization error (depth violation, cycle, non-finite float, invalid UTF-8). | Break cycles, avoid `NaN`/`Inf`, or inspect the data passed to `@json`. |
| `ErrRender` at `@dump` or `@dd` | The stock engine reserves those names for extensions. | Remove the directive or register a trusted extension that implements it. |
| `goblade.ErrPolicy` | Untrusted template violated a `RestrictedPolicy` rule (or engine used a zero-value policy). | Remove disallowed constructs (raw echoes, calls, components, `@code`, `@class`/`@style`, etc.) or pass `goblade.RestrictedPolicyV1()`. |
| `goblade.ErrInvalidAttributeName` | `AttributeBag` received a name that cannot appear in HTML syntax. | Validate attribute names before calling `InsertBound`, `InsertLiteral`, or `Merge`. |
| `goblade.ErrAttributeArrayAsText` | Attempted to print an array directly as an HTML attribute value. | Format or join the slice into a string before binding it to an attribute. |
| `goblade.ErrInvalidAttributeValue` | Unsupported, cyclic, or excessively nested value passed to `AttributeBag`. | Pass plain scalar, `bool`, or shallow slice values. |
| `goblade.ErrUntrustedHTML` | `json.Unmarshal` or `UnmarshalText` attempted to populate `goblade.HTML` directly. | Decode into a `string` and wrap only trusted or sanitized markup with `goblade.TrustedHTML`. |

## `ErrType` on `@if(count)` or string concatenation

**Symptom:** `@if(count)` or `{{ a . b }}` fails with `goblade.ErrType` or `goblade.ErrSyntax`.

**Cause:** Goblade uses Go-first expressions, not PHP coercion. Conditions must evaluate to a `bool` (integers and strings are not truthy), and string concatenation uses `+` rather than `.`.

**Fix:** Write explicit boolean expressions and use `+` for strings:

```blade
{{-- Fails --}}
@if(count) {{ first . ' ' . last }} @endif

{{-- Fixed --}}
@if(count > 0) {{ first + ' ' + last }} @endif
```

## Missing struct fields render empty or fail with `ErrMissingKey`

**Symptom:** `{{ user.name }}` prints nothing (or returns `goblade.ErrMissingKey` when `WithStrictMissingKeys(true)` is enabled).

**Cause:** Go struct field access is case-sensitive and only reads exported fields (or names defined via a `blade:"alias"` struct tag). Fields tagged `blade:"-"` are hidden intentionally.

**Fix:** Match the exported Go field name, add a `blade` tag, or index a map key with brackets:

```go
type User struct {
	Name string `blade:"name"`
}
```

```blade
{{ user.Name }}    {{-- exported Go field --}}
{{ user.name }}    {{-- matches blade:"name" tag --}}
{{ row['name'] }}  {{-- map[string]any lookup --}}
```

## `??` does not replace `0`, `false`, or `""`

**Symptom:** `{{ count ?? 1 }}` renders `0` instead of `1`, and `{{ label ?? 'Untitled' }}` renders an empty string.

**Cause:** `??` is a null-coalescing operator: it triggers only for `nil` or a missing key, never for zero values (`0`, `false`, `""`).

**Fix:** Use a ternary expression when you want to fall back on empty strings or zero values:

```blade
{{-- Keeps "" when label is empty --}}
{{ label ?? 'Untitled' }}

{{-- Falls back on empty string --}}
{{ label != '' ? label : 'Untitled' }}
```

## A directive appears literally in the HTML output

**Symptom:** `@customBadge('new')` or `@csrf` prints as literal text in the rendered HTML.

**Cause:** Unknown directive names stay literal in Blade output. Either the custom directive was not registered on the `Engine` (`WithDirectiveFunc`, `WithBlockDirective`, `WithLazyBlockDirective`, `WithCondition`), or a Laravel-only directive (`@csrf`, `@error`, `@auth`, `@can`, `@vite`) was rendered on a standalone `goblade.New(...)` engine without the `goblade/laravel` adapter.

**Fix:** Register custom directives on the `Engine` (or via `blade.WithExtensions(...)` in Laravel), and use `goblade/laravel` for request-scoped directives:

```go
engine := goblade.New(
	goblade.WithLoader(views),
	goblade.WithDirectiveFunc("customBadge", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
		if len(ctx.Args) != 1 {
			return goblade.HTML{}, fmt.Errorf("@customBadge expects one label")
		}
		return goblade.TrustedHTML(`<span class="badge">` + html.EscapeString(fmt.Sprint(ctx.Args[0].Value)) + `</span>`), nil
	}),
)
```

## `RenderFragment` returns the entire page instead of an error

**Symptom:** `engine.RenderFragment("orders.index", "typo", data)` succeeds and returns the full HTML page.

**Cause:** Matching Laravel Blade's `@fragment` behavior, if no fragment with the requested name is captured during the render, Goblade returns the full rendered view.

**Fix:** Verify the exact fragment name against `@fragment('...')` in the template, and allow-list request-provided fragment names in Go:

```go
switch fragment := r.URL.Query().Get("fragment"); fragment {
case "rows", "summary":
	return engine.RenderFragment("orders.index", fragment, data)
default:
	return engine.Render("orders.index", data)
}
```

## `blade.Package` cannot find templates placed in `resources/views`

**Symptom:** `blade.View(r.Context(), "account", data)` fails with `goblade.ErrMissingView` even though `resources/views/account.blade.html` exists.

**Cause:** `goblade/laravel` defaults to `resources/blade` (`blade.DefaultRoot`) so Blade templates stay separate from Laravel for Go's native `html/template` views in `resources/views`.

**Fix:** Place Blade templates under `resources/blade/` (for example `resources/blade/account.blade.html`), or pass `blade.WithFS(subFS)` with an embedded `fs.FS` rooted at your Blade directory:

```go
subFS, err := fs.Sub(embeddedViews, "resources/views")
if err != nil {
	log.Fatal(err)
}
opts.Packages = append(opts.Packages, blade.Package(blade.WithFS(subFS)))
```

## `@csrf` renders nothing or `config('app.name')` is empty

**Symptom:** `@csrf` emits an empty string, or `{{ config('app.name') }}` renders nothing.

**Cause:**
1. `@csrf` emits no hidden input when the request has no active session token (for example, on a `Bare` route without session/CSRF middleware, or when a derived context on a bare route did not attach the request via `blade.WithRequest(r.Context(), r)`).
2. `config(key)` only exposes keys explicitly allow-listed with `blade.WithConfig(key, value)`.

**Fix:** Run the route on the `Web` middleware stack (or attach the request with `blade.WithRequest`), and register public config keys explicitly:

```go
blade.Package(
	blade.WithConfig("app.name", "Town Hall"),
)
```

## `ErrLimit` during loops or nested fragments

**Symptom:** Rendering fails with `goblade.ErrLimit`.

**Cause:** Goblade enforces default budgets across the whole render tree (`MaxSourceBytes` 4 MiB, `MaxParseDepth` 256, `MaxDepth` 64, `MaxOutputBytes` 8 MiB, `MaxIterations` 100,000, `MaxExpansion` 100,000, `MaxDataDepth` 128, `MaxWork` `DefaultMaxWork = 1 << 30`). Nested `@fragment` and `@section` captures count their retained output separately from the main buffer.

**Fix:** Check for accidental infinite loops or recursive includes first; for legitimately large pages, raise the specific option on `goblade.New(...)` (or via `blade.WithExtensions(...)`), or pass `goblade.UnlimitedMaxWork()` if you explicitly want to disable work metering:

```go
engine := goblade.New(
	goblade.WithLoader(views),
	goblade.MaxOutputBytes(16<<20),
	goblade.MaxWork(1_000_000),
)
```

## `AttributeBag.HTML()` silently drops attributes or `TrustedHTML` risk

**Symptom:** `bag.HTML()` outputs an empty string on invalid attributes, or raw HTML fails with `ErrUntrustedHTML`.

**Cause:** `AttributeBag.HTML()` returns empty markup when serialization fails (for example, an array value or invalid attribute name), whereas `bag.RenderHTML()` returns the underlying error. `TrustedHTML` bypasses HTML escaping and should never wrap untrusted user input.

**Fix:** Call `bag.RenderHTML()` in Go to surface serialization errors, use `InsertBound` for dynamic values, and decode untrusted JSON into a `string` before sanitizing:

```go
bag, err := goblade.NewAttributeBag()
if err != nil {
	return err
}
bag, err = bag.InsertBound("title", userTitle)
if err != nil {
	return err
}
markup, err := bag.RenderHTML()
```

## `goblade migrate` exits 0 even though views contain `todo(...)` markers

**Symptom:** `goblade migrate` returns exit status `0`, yet converted `.blade.html` files still contain `{{-- todo(...) --}}` comments.

**Cause:** Normal conversion exits `0` whenever all outputs write cleanly, even when PHP-only constructs were flagged as pending markers. Exit status `1` is reserved for `--diff` merge conflicts (conflicted destination files are preserved untouched), and exit status `2` indicates usage, config, or I/O errors.

**Fix:** Always pass `--report` and inspect it with `goblade report`:

```sh
goblade migrate resources/views --out resources/blade --report migration.json
goblade report migration.json
```

## `goblade migrate` rejects `--report` path or source symlinks

**Symptom:** `goblade migrate` or `goblade lang` fails with exit status `2` mentioning the report path, symlinks, file size, or nesting depth.

**Cause:** To avoid re-reading its own output or traversing outside the project tree, the CLI requires `--report` to live outside both the source and output directories (for single-file input, the source directory is the file's parent). Both commands also reject source symlinks, cap each input file at 4 MiB, and limit PHP nesting to 96.

**Fix:** Write `--report` to a sibling path outside source and `--out` (or use `--report -` for JSON on stdout), replace symlinks with regular files, and split oversized inputs.

## `goblade lang` fails on a PHP language file

**Symptom:** `goblade lang` exits `2` with a file and line diagnostic on a `lang/<locale>/*.php` file.

**Cause:** `goblade lang` converts static PHP arrays (literal strings including heredoc/nowdoc, static string concatenation, numbers, booleans, null, and nested arrays) without executing PHP. Variable interpolation, function calls, and `require`/`include` statements are rejected.

**Fix:** Replace dynamic expressions in the source PHP file with static strings or convert that locale file to JSON directly.

## Generated views fall back to the interpreter at runtime

**Symptom:** Views compiled by `goblade build` render through the interpreter (`stats.InterpreterFallbacks > 0` under `goblade.WithCompiledStats(&stats)`).

**Cause:** The engine falls back to interpreting a view whenever runtime grammar (custom directives, conditions, regions, or namespaces) differs from the build-time config, or when a non-nil runtime precompiler is installed without `verify_transforms = true`.

**Fix:** Match build-time grammar in `blade-build.toml` to your runtime engine registrations, set `Laravel = true` with `verify_transforms = true` when using `goblade/laravel`'s default lowering passes, and assert zero fallbacks in a test:

```go
var stats goblade.CompiledStats
_, err := engine.Render("home", data, goblade.WithCompiledStats(&stats))
if err != nil || stats.InterpreterFallbacks != 0 {
	t.Fatalf("err=%v fallbacks=%d", err, stats.InterpreterFallbacks)
}
```

See [Ahead-of-time view generation](codegen.md#transforms-and-custom-grammar).

## `goblade build` fails on `.goblade-build.lock` or a missing manifest

**Symptom:** `goblade build` exits nonzero reporting an active build lock or a missing/corrupt `goblade_blade_manifest.json`.

**Cause:** Writers hold `.goblade-build.lock` for exclusive control of `--out`, and the build refuses to overwrite or prune Go files without both a manifest entry and the generated header line.

**Fix:** Confirm no other build is running before removing a stale `.goblade-build.lock` (or run `--check` only when no writer is active). If the manifest is missing or corrupt, do not delete only the manifest and rebuild in place — regenerate into a fresh `--out` directory and update your import path. See [Regeneration and CI](codegen.md#regeneration-and-ci).

## Next steps

- [Getting started](getting-started.md) — install Goblade, configure a loader, and inspect `*goblade.Error`.
- [Ahead-of-time view generation](codegen.md) — compile Blade views to Go with `goblade build` and verify with `--check`.
- [Migration CLI](migration.md) — convert PHP Blade trees, replay Git diffs, and read the corpus baseline.
- [Migrating from PHP](migrating-from-php.md) — Go-first expression equivalents and semantic differences.
- [Security and limits](security.md) — trust boundaries, `TrustedHTML`, and resource budgets.
- [Static checking](checker.md) — catch missing views, type errors, and unsafe HTML in CI with `goblade check`.
