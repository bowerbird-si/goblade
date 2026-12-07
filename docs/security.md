# Security and limits

Keep template sources, loaders, and engine registrations under application control, and treat view data as untrusted.

## Trust boundary

Goblade is a server-side template engine, not an untrusted-author sandbox. Templates can invoke exported Go methods on passed values and any functions registered via `WithShare` or custom directives with full application privileges:

- Pass narrow view structs and read-only values, never service containers, database handles, or credentials.
- Do not concurrently mutate data reachable from template inputs while a render is in flight.
- Allow-list any view name (`Engine.Render`), component name (`<x-dynamic-component>`), or fragment name derived from request input.
- Treat `WithPrependedLoader` and `WithPrecompiler` / `WithEchoSourceTransform` inputs as application-trusted code; never allow end users to write files into a prepended view directory.

## Output escaping and markup safety

- `{{ value }}` escapes HTML text and both quote characters (`"`, `'`). Always quote dynamic HTML attribute values (`title="{{ label }}"`).
- HTML escaping does not validate URL schemes (`javascript:`, `data:`), CSS syntax, or JavaScript syntax. Validate URLs in Go before rendering `href`/`src`, and use `@json(v)` or `@js(v)` with their default flags inside `<script>` elements.
- Reserve `{!! expr !!}`, `@lang`, `@choice`, and `goblade.TrustedHTML` for application-owned or independently sanitized HTML. Passing untrusted strings to raw echoes or `TrustedHTML` introduces XSS.
- `AttributeBag.RenderHTML()` and `HTML()` quote and escape attribute values, but do not sanitize event-handler names (`onclick`, `onerror`) or URL attributes. Only accept dynamic attribute names from an explicit allow-list.
- `goblade check` statically flags raw echoes of non-`goblade.HTML` values, unquoted attribute echoes, and trusted markup interpolated inside HTML attributes.

## Hardened formatting, mail, and compiled code

- **Bounded Markdown helpers:** `str.markdown` and `str.inlineMarkdown` cap parser input at 64 KiB and execute `laravel-go-format v0.1.1`'s `MarkdownWithLimits` / `InlineMarkdownWithLimits` under the active render output and expansion budgets. Their return values remain plain strings and are HTML-escaped by `{{ ... }}`.
- **Mail Markdown and CSS:** `goblade/mail` caps cumulative table cells across a document, rejects unsafe link schemes in stock button/link components, and bounds published theme CSS reads.
- **Compiled method calls (`goblade build`):** Generated direct Go method and function calls enforce the same depth (`EnterCall`/`LeaveCall`), work (`ChargeMethod`), nil-receiver (`IsNilReceiver`), and context cancellation checks as the interpreter.
- **Echo transforms (`WithEchoSourceTransform`):** Rewrites are bounded by `MaxSourceBytes`, `MaxWork`, and context cancellation before parsing.
- **Shared sections (`NewRenderState(WithSharedSections())`):** Create a fresh `RenderState` per request; never share a `RenderState` across unrelated users or concurrent requests.
- **Minimal attack surface (`-tags goblade_no_format`):** Building with `-tags goblade_no_format` removes all third-party runtime dependencies (`laravel-go-format`, `goldmark`, `regexp2`, `uuid`, `x/text`) from core `goblade` and `goblade/translate` when templates do not use `php.*`/`str.*`/`number.*`/`carbon.*`/`js.from`. See [Dependencies and binary footprint](dependencies.md).

## Resource limits

| Engine option | Default | Scope |
| --- | ---: | --- |
| `MaxSourceBytes` | 4 MiB | Each original, precompiled, or echo-transformed template source |
| `MaxParseDepth` | 256 | Blade block and expression/statement nesting |
| `MaxDepth` | 64 | Active render, include, component, or method call frames |
| `MaxOutputBytes` | 8 MiB | Rendered output and retained fragment copies (tracked separately) |
| `MaxIterations` | 100,000 | Loop iterations across all loops in one render |
| `MaxExpansion` | 100,000 | Generated collection items and extension work units |
| `MaxDataDepth` | 128 | Host struct/map/slice traversal depth |
| `MaxWork` | Off | Aggregate interpreter/compiled work steps and byte operations |

Limits apply cumulatively across nested views, includes, components, slots, and callbacks within a single render. Exhausting any ceiling returns `goblade.ErrLimit`. Set `MaxWork` on untrusted-data endpoints to cap CPU even when output is small, and always pass a deadline via `WithContext`.

## Fuzzing and panic recovery

Goblade maintains committed fuzz targets and seed corpora for the lexer, parser, expression evaluator, encoder, and migration pipeline. Public render entry points recover unexpected synchronous panics and convert them into `goblade.ErrRender` without exposing raw panic payloads (which might contain secrets from host methods). Panic recovery does not undo host side effects or catch panics in spawned goroutines.
