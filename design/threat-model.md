# Threat model

Templates, registered extensions and host callbacks are application code.
Standard `goblade.Engine` renders do not sandbox untrusted template authors;
for untrusted inline templates, use the separate sealed `goblade.RestrictedEngine`
(`NewRestricted(RestrictedPolicyV1())`) described below. Request data, decoded
input, host values and dynamic view keys are untrusted unless the application
explicitly promotes them.

| Boundary | Contract and caller responsibility |
| --- | --- |
| Ordinary interpolation | Escape like PHP `ENT_QUOTES \| ENT_SUBSTITUTE` for UTF-8. Both quote characters are escaped and malformed UTF-8 is substituted. This is not general JavaScript, CSS or URL validation. Stack fallbacks and two-argument `@push`, `@prepend` and `@section` use the same escaping. |
| Trusted markup | `TrustedHTML` explicitly promotes host-provided markup. Decoding must not grant trust: `goblade.HTML` rejects `json.Unmarshal` and `UnmarshalText` with `ErrUntrustedHTML`. A raw echo bypasses escaping. `AttributeBag.HTML` and `RenderHTML` validate names and safely serialize double-quoted attributes, but do not validate URL schemes or event-handler semantics. `RenderHTML` exposes errors, while `HTML` returns empty markup on error. Untrusted compatibility output from `String` must not be used as markup. |
| Spread-attribute provenance | On template-tag component openers (including aliases and `<x-dynamic-component>`), `ComponentContext.ForwardedKeys()` records the post-merge keys contributed by unnamed spread expressions (such as `{{ attributes }}`) inside the renderer, outside template-writable bindings (`:attributes` is a named binding, not a spread). `ComponentContext.Opener()` exposes source tag metadata. `WithComponentPrefixOptions` supports opt-in `PreserveSlots()` and `PreserveClosingNewline()` for trusted prefix handlers. |
| JSON and JavaScript | Default `@json` and `@js` flags escape HTML delimiters and quotes in data. Caller-selected JSON flags can opt out. JSON and JS encoders also have a fixed 1,024-container ceiling and enforce depth, cycle, UTF-8 and output limits. |
| Loading | Reject invalid logical keys before filesystem access (`ValidateViewName`, `ValidateComponentName`). Roots, namespace bindings, prepended loaders (`WithPrependedLoader`) and custom loaders are trusted configuration. `DirLoader` uses `os.Root` to confine lookups and reject symlink escapes. `FSLoader` requires a confined filesystem supplied by the caller. Built-in loaders enforce `MaxSourceBytes` during reads. The Laravel adapter defaults to `resources/blade/`, separate from native `resources/views/`. Only allow-list keys a caller is authorized to request. |
| Source rewriting and comment stripping | `WithPrecompiler`, `WithPrecompilerContext` (which receives finalized tag namespace metadata via `PrecompilerContext`) and `WithEchoSourceTransform` are trusted. Rewrites run after checking `MaxSourceBytes`, and returned sources are checked again before parsing; work charges cover original and returned bytes and context cancellation, not the callback's own runtime or allocations. Closed Blade comments (`{{-- ... --}}`) outside `@verbatim`, `@php` and `@code` are stripped before tag and directive scanning so comments cannot split directives or hide unsafe URL schemes. `goblade check` statically flags raw echoes of non-`HTML` values, unquoted attribute echoes, unsafe URL schemes (including comment-split schemes) and trusted markup interpolated inside HTML attributes. |
| Lexer and parser scanning | Quote scanning (`AttributeQuoteEnd`) and `@code` termination (`codeEnd`) use linear-time scans over source whose byte length is checked against `MaxSourceBytes` and charged to the render work budget before parsing. `@parent` expansion has separate direct render-budget charges. |
| Ahead-of-time compiled templates | `goblade build` (`WithCompiled`) enforces the same HTML escaping, call depth (`EnterCall`/`LeaveCall`), work (`ChargeField`/`ChargeMethod`), nil-receiver (`IsNilReceiver`) and context cancellation checks on generated direct Go field, method and function calls as the interpreter. |
| Reflection, host calls and collection handles | Data traversal enforces `MaxDataDepth` and rejects cycles where needed. Template-local assignments cannot mutate caller-owned values through aliases. Render-scoped PHP collection handles (`internal/collections/handle.go`) mutate in place during statement execution, bound nested handle wrapping depth and use cycle-safe JSON encoding. `@php` blocks are migration-only and rejected during rendering. Host functions and methods execute with application privileges and can still mutate, allocate or block. Expose narrow, read-only values. |
| Panic and error boundary | Public rendering converts unexpected synchronous Go panics into `ErrRender`, with location when known and without disclosing the panic payload. It does not undo side effects, catch panics in other goroutines, or interrupt blocked callbacks. Treat diagnostic source, data and view stacks as sensitive. |
| Fragments, regions and shared sections | Ordinary fragment selection executes the full view and falls back to the full result on an absent capture. Nested captures share the session's output/work limits and are charged separately against cumulative retention. Independent regions require an engine-owned `TrustedViewKey` (`WithRegionView`). A pinned selection rejects a changed revision. Early completion is opt-in and limited to the region's direct output. `NewRenderState(WithSharedSections())` must be created per request (never shared across unrelated users or concurrent requests) and bounds shared section writes by `MaxOutputBytes` and a maximum section count. Neither selection method authorizes access to a view. |
| Formatting, mail and dependency surface | `str.markdown` and `str.inlineMarkdown` cap parser input at 64 KiB and execute `laravel-go-format`'s `MarkdownWithLimits`/`InlineMarkdownWithLimits` under the active render output and expansion budgets; their return values remain plain strings and are HTML-escaped by `{{ ... }}`. `goblade/mail` caps cumulative table cells across a document, checks existing output-buffer errors before URL escaping and enforces remaining output capacity on writes, rejects unsafe link schemes in stock button/link components and confines published theme CSS reads. Building with `-tags goblade_no_format` removes all third-party runtime dependencies from core `goblade` and `goblade/translate`. Normal builds pin `go.laravel.com` v0.4.0, `laravel-go-format` v0.3.0 and `golang.org/x/net` v0.64.0. |
| Adapter request data | Install the Laravel adapter per app. Supply only template-safe values through the per-installation `config()` allow-list, injection aliases and request context. No ambient framework configuration is implicitly exposed. Keep data immutable during a render. CSRF fields depend on the session token and do not replace middleware. |
| Adapter authorization and routes | Missing or invalid guards and failed policy checks fail closed. An unavailable or errored policy is not a denial that makes `@cannot` pass. Unknown routes and invalid parameters fail rendering rather than substituting a usable URL. Route helpers do not authorize actions or sanitize arbitrary URL input. Branch directives never replace endpoint authorization. |
| Test recording | `bladetest.RecordedView` is a test-only snapshot keyed by exact response identity. Each recorder keeps at most 32 entries. Per-entry output is clipped at 256 KiB. Data capture omits the snapshot if it exceeds 32 KiB of string data, 1,024 nodes, or depth 16. The snapshot does not retain methods or original data pointers. Treat captures as sensitive and keep recording disabled outside tests. |

## Standard engine budgets

One render shares the following budgets across includes, components, slots,
nested fragments, compiled views and extension callbacks.

| Budget | Default |
| --- | ---: |
| `MaxSourceBytes`, per original, precompiled or echo-transformed source before lexing | 4 MiB |
| `MaxParseDepth`, Blade and expression/statement AST depth | 256 |
| `MaxDepth`, active render, include, component or callback frames | 64 |
| `MaxOutputBytes`, output and cumulative retained fragments/sections, counted separately | 8 MiB each |
| `MaxIterations`, loop steps | 100,000 |
| `MaxExpansion`, generated collection elements and extension expansion units | 100,000 |
| `MaxDataDepth`, data traversal | 128 |
| `MaxWork`, aggregate interpreter/compiled steps and byte operations | `1 << 30` (`DefaultMaxWork`; opt out with `UnlimitedMaxWork()` or `MaxWork(0)`) |

Limit exhaustion returns `ErrLimit`. See [work accounting](work-cost-table.md)
for metered operations. Work units are not a bound on native callback time
or process memory. Context cancellation (`WithContext`) is cooperative.

## Restricted mode for untrusted templates

Untrusted inline templates must use `goblade.NewRestricted(goblade.RestrictedPolicyV1())`
(never `goblade.Engine`), and can be statically verified with `goblade check --restricted`:

- **Fail-closed language:** admits only literal text (`@@` escapes and `@verbatim`), Blade
  comments, double-encoded escaped echoes (`{{ ... }}` / `{{{ ... }}}`), `@if` / `@elseif` /
  `@else` / `@unless`, single-binding `@foreach` / `@forelse` over JSON arrays and the six
  boolean inline directives (`@checked`, `@selected`, `@disabled`, `@readonly`, `@required`,
  `@bool`). Expressions allow only literals, identifiers, `.` / `?.` field access, `[` / `?.[`
  indexing, `!`, `??`, `&&`, `||`, `==` and `!=`. Raw echoes, `@code`, `@let`, `@php`,
  `@class`, `@style`, collection literals, calls, methods, components, includes, layouts,
  sections, regions and all host or ambient state are denied. A zero-value `RestrictedPolicy{}`
  always fails closed with `ErrPolicy`.
- **Strict JSON data preflight:** `RenderString` accepts only JSON-shaped Go values (`nil`,
  `bool`, in-range integers, finite floats, `json.Number`, `string`, `[]any`, `map[string]any`),
  rejecting `goblade.HTML`, `AttributeBag`, structs, cycles and out-of-range integers without
  float fallback. `RenderJSON` requires a top-level JSON object up to 512 KiB and parses raw
  JSON bytes under the same bounds while preserving exact `int64` precision.
- **Four-phase budgets and bounded diagnostics:** source <= 64 KiB; preparation (512 KiB raw
  JSON input, 1M work, 256 KiB alloc, depth 32, 16,384 values, width 4,096, 256 KiB combined
  strings, 32 KiB per string, 128 B per number); cold compile/admission (8M work, 16 MiB alloc,
  8,192 Blade tokens, 8,192 syntax tokens, 8,192 nodes, depth 32); evaluation (depth 32,
  10,000 iterations, 16,384 expansion, 256 KiB output, 1M work, 2 MiB alloc); diagnostic
  rendering (131,072 work, 1 KiB alloc); single-slot compile cache (2 MiB max retained,
  nonblocking compile permit). Errors return empty output and a single located `*goblade.Error`
  of at most 256 bytes without leaking data values or source lines.
- **HTML sanitization boundary:** the template's own literal HTML markup (including `@verbatim`)
  is emitted verbatim. Sanitize rendered HTML or isolate its serving origin when untrusted
  authors can write markup viewed by other users.

## Fuzzing

All 13 fuzz targets across the root and internal packages carry committed inline
seed corpora replayed by ordinary `go test`. Panics are bugs; the evaluator and
render fuzz targets disable panic recovery in tests so unexpected panics fail
the campaign.

On 2026-12-14 against `v0.8.1` (Go 1.27.5, `-parallel=4`, 15 s per core target
and 10 s per loader/internal target), all 13 targets completed **2,518,676
executions** with 0 panics, 0 crashes, 0 OOMs, 0 timeouts and no observed
budget violations:

| Package | Target | Executions | New interesting |
| --- | --- | ---: | ---: |
| `goblade` | `FuzzLexParse` | 266,909 | 182 |
| `goblade` | `FuzzExpr` | 121,652 | 210 |
| `goblade` | `FuzzRender` | 68,926 | 97 |
| `goblade` | `FuzzRestricted` | 143,301 | 267 |
| `goblade` | `FuzzEscape` | 117,240 | 63 |
| `goblade` | `FuzzJSONJS` | 131,832 | 130 |
| `goblade` | `FuzzAttributes` | 427,561 | 150 |
| `goblade` | `FuzzValidateViewName` | 151,323 | 118 |
| `internal/parser` | `FuzzTemplateRecovery` | 68,426 | 76 |
| `internal/lexer` | `FuzzLosslessPartition` | 698,800 | 204 |
| `internal/expr` | `FuzzParsing` | 136,391 | 193 |
| `internal/eval` | `FuzzEvaluator` | 51,907 | 117 |
| `internal/migrate` | `FuzzMigrate` | 134,408 | 109 |
