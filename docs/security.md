# Security and limits

Keep template sources, loaders, and engine registrations under application control, and treat view data as untrusted.

## Trust boundary

Goblade is a server-side template engine, not an untrusted-author sandbox. Templates can invoke exported Go methods on passed values and any functions registered via `WithShare` or custom directives with full application privileges:

- Pass narrow view structs and read-only values, never service containers, database handles, or credentials.
- Do not concurrently mutate data reachable from template inputs while a render is in flight.
- Allow-list any view name (`Engine.Render`), component name (`<x-dynamic-component>`), or fragment name derived from request input.
- Treat `WithPrependedLoader` and `WithPrecompiler` / `WithEchoSourceTransform` inputs as application-trusted code; never allow end users to write files into a prepended view directory.

```go
var allowedViews = map[string]bool{
	"pages.about":   true,
	"pages.pricing": true,
}

func renderPage(engine *goblade.Engine, requested string, data map[string]any) (string, error) {
	if !allowedViews[requested] {
		return "", goblade.ErrMissingView
	}
	return engine.Render(requested, data)
}
```

## Output escaping and markup safety

- `{{ value }}` escapes HTML text and both quote characters (`"`, `'`). Always quote dynamic HTML attribute values (`title="{{ label }}"`).
- HTML escaping does not validate URL schemes (`javascript:`, `data:`), CSS syntax, or JavaScript syntax. Validate URLs in Go before rendering `href`/`src`, and use `@json(v)` or `@js(v)` with their default flags inside `<script>` elements.
- Reserve `{!! expr !!}`, `@lang`, `@choice`, and `goblade.TrustedHTML` for application-owned or independently sanitized HTML. Passing untrusted strings to raw echoes or `TrustedHTML` introduces XSS. `goblade.HTML` rejects `json.Unmarshal` and `UnmarshalText` with `goblade.ErrUntrustedHTML` so untrusted JSON cannot forge trusted markup.

```go
func safeHTTPURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "#"
	}
	return u.String()
}

data := map[string]any{
	"profileURL": safeHTTPURL(userInputURL),
	"badge":      goblade.TrustedHTML(`<span class="verified">Verified</span>`),
}
```

```blade
<a href="{{ profileURL }}">{{ user.Name }}</a> {{ badge }}
<script>const config = @json(clientConfig);</script>
```

- `AttributeBag.RenderHTML()` and `HTML()` quote and escape attribute values, but do not sanitize event-handler names (`onclick`, `onerror`) or URL attributes. Only accept dynamic attribute names from an explicit allow-list, and prefer `RenderHTML()` in Go so invalid attribute names or values return an error instead of empty markup:

```go
bag, err := goblade.NewAttributeBag(goblade.Attribute{Name: "class", Value: "btn"})
if err != nil {
	return err
}
bag, err = bag.InsertBound("data-label", untrustedLabel)
if err != nil {
	return err
}
markup, err := bag.RenderHTML()
```

- `goblade check` statically flags raw echoes of non-`goblade.HTML` values, unquoted attribute echoes, unsafe URL schemes (including schemes split by Blade comments), and trusted markup interpolated inside HTML attributes.

## Hardened formatting, mail, and compiled code

- **Bounded Markdown helpers:** `str.markdown` and `str.inlineMarkdown` cap parser input at 64 KiB and execute `laravel-go-format`'s `MarkdownWithLimits` / `InlineMarkdownWithLimits` under the active render output and expansion budgets. Their return values remain plain strings and are HTML-escaped by `{{ ... }}`.
- **Mail Markdown and CSS:** `goblade/mail` caps cumulative table cells across a document, checks existing output-buffer errors before URL escaping and enforces remaining output capacity on writes, rejects unsafe link schemes in stock button/link components, and bounds published theme CSS reads.
- **Compiled method calls (`goblade build`):** Generated direct Go method and function calls enforce the same depth (`EnterCall`/`LeaveCall`), work (`ChargeMethod`), nil-receiver (`IsNilReceiver`), and context cancellation checks as the interpreter.
- **Echo transforms (`WithEchoSourceTransform`):** Rewrites are bounded by `MaxSourceBytes`, `MaxWork`, and context cancellation before parsing.
- **Shared sections (`NewRenderState(WithSharedSections())`):** Create a fresh `RenderState` per request; never share a `RenderState` across unrelated users or concurrent requests. Shared section writes are bounded by `MaxOutputBytes` and a maximum section count.
- **Minimal attack surface (`-tags goblade_no_format`):** Building with `-tags goblade_no_format` removes all third-party runtime dependencies (`laravel-go-format`, `goldmark`, `regexp2`, `uuid`, `x/text`) from core `goblade` and `goblade/translate` when templates do not use `php.*`/`str.*`/`number.*`/`carbon.*`/`js.from`. See [Dependencies and binary footprint](dependencies.md).

## Resource limits

| Engine option | Default | Scope |
| --- | ---: | --- |
| `MaxSourceBytes` | 4 MiB | Each original, precompiled, or echo-transformed template source |
| `MaxParseDepth` | 256 | Blade block and expression/statement nesting |
| `MaxDepth` | 64 | Active render, include, component, or method call frames |
| `MaxOutputBytes` | 8 MiB | Rendered output and retained fragment/section copies (tracked separately) |
| `MaxIterations` | 100,000 | Loop iterations across all loops in one render |
| `MaxExpansion` | 100,000 | Generated collection items and extension work units |
| `MaxDataDepth` | 128 | Host struct/map/slice traversal depth |
| `MaxWork` | `1 << 30` (`DefaultMaxWork`) | Aggregate interpreter/compiled work steps and byte operations (`UnlimitedMaxWork()` or `MaxWork(0)` disables) |

Limits apply cumulatively across nested views, includes, components, slots, and callbacks within a single render. Exhausting any ceiling returns `goblade.ErrLimit`. Lower `MaxWork` on untrusted-data endpoints to cap CPU even when output is small, and always pass a deadline via `WithContext`:

```go
engine := goblade.New(
	goblade.WithLoader(views),
	goblade.MaxOutputBytes(512*1024),
	goblade.MaxIterations(10_000),
	goblade.MaxWork(250_000),
)

ctx, cancel := context.WithTimeout(r.Context(), 200*time.Millisecond)
defer cancel()

html, err := engine.Render("feed", data, goblade.WithContext(ctx))
if errors.Is(err, goblade.ErrLimit) || errors.Is(err, context.DeadlineExceeded) {
	http.Error(w, "render budget exceeded", http.StatusServiceUnavailable)
	return
}
```

## Restricted policy for untrusted templates

When templates come from a database column or an untrusted author, do not pass them to `goblade.Engine`. Use the separate, sealed `goblade.RestrictedEngine` constructed with `goblade.NewRestricted(goblade.RestrictedPolicyV1())`:

- **Small, fixed language:** admits only literal text (including `@@` escapes and `@verbatim`), Blade comments, escaped echoes (`{{ ... }}` / `{{{ ... }}}`, always double-encoded), `@if` / `@elseif` / `@else` / `@unless`, `@foreach` / `@forelse` with a single item binding over JSON arrays, and the six boolean inline directives (`@checked`, `@selected`, `@disabled`, `@readonly`, `@required`, `@bool`). Expressions allow literals, identifiers, `.` / `?.` field access, `[` / `?.[` indexing, `!`, `??`, `&&`, `||`, `==`, and `!=`.
- **Fail-closed isolation:** denies raw echoes (`{!! ... !!}`), `@code`, `@let`, `@php`, `@class`, `@style`, collection literals, calls, methods, components, includes, layouts, sections, regions, and all host or ambient state (`errors`, `user`, `loop`). A zero-value `RestrictedPolicy{}` always fails closed with `goblade.ErrPolicy`.
- **Strict JSON data preflight:** `RenderString` accepts only JSON-shaped Go values (`nil`, `bool`, in-range integers, finite floats, `json.Number`, `string`, `[]any`, `map[string]any`), rejecting `goblade.HTML`, `AttributeBag`, structs, cycles, and out-of-range integers without float fallback. `RenderJSON` requires a top-level JSON object up to 512 KiB and parses raw JSON bytes directly under the same bounds while preserving exact `int64` precision.
- **Four-phase budgets and bounded diagnostics:** caps source size (64 KiB), preparation (512 KiB raw JSON input, 1M work, 256 KiB alloc, depth 32, 16,384 values, width 4,096, 256 KiB combined strings, 32 KiB per string, 128 bytes per number), cold compile/admission (8M work, 16 MiB alloc, 8,192 Blade tokens, 8,192 syntax tokens, 8,192 nodes, depth 32), evaluation (depth 32, 10,000 iterations, 16,384 expansion, 256 KiB output, 1M work, 2 MiB alloc), diagnostic rendering (131,072 work, 1 KiB alloc), and single-slot compile caching (2 MiB max retained, nonblocking compile permit). Errors return empty output and a single located `*goblade.Error` of at most 256 bytes without leaking data values or source lines.

```go
restricted := goblade.NewRestricted(goblade.RestrictedPolicyV1())
html, err := restricted.RenderJSON(
	`<p>Hello {{ user?.name ?? 'guest' }}</p>`,
	[]byte(`{"user":{"name":"Maya & Sam"}}`),
)
if errors.Is(err, goblade.ErrPolicy) {
	// Untrusted template used a disallowed construct.
}
```

**What restricted mode does not sanitize:** the template's own literal HTML markup (including `@verbatim`) is emitted verbatim. Escaping data does not make unquoted attributes, URLs, CSS, or `<script>` blocks safe. Sanitize the rendered HTML or serve it in an isolated origin if untrusted authors can write markup viewed by other users.

## Fuzzing and panic recovery

Goblade maintains 13 committed fuzz targets and seed corpora across the lexer, parser, expression evaluator, renderer, restricted engine, HTML/JSON/JS/attribute encoders, view-name validator, and migration pipeline (2,518,676 executions on 2026-12-14 with zero panics, crashes, OOMs, or timeouts and no observed budget violations). Public render entry points recover unexpected synchronous panics and convert them into `goblade.ErrRender` without exposing raw panic payloads (which might contain secrets from host methods):

```go
out, err := engine.Render("profile", data)
if errors.Is(err, goblade.ErrRender) {
	// err carries a scrubbed message ("render panicked") without the raw panic value.
	log.Printf("template render failed: %v", err)
}
```

Panic recovery does not undo host side effects or catch panics in spawned goroutines.
