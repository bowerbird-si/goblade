# Threat model

Templates, registered extensions and host callbacks are application code.
Goblade does not sandbox untrusted template authors. Request data, decoded
input, host values and dynamic view keys are untrusted unless the application
explicitly promotes them.

| Boundary | Contract and caller responsibility |
| --- | --- |
| Ordinary interpolation | Escape like PHP `ENT_QUOTES \| ENT_SUBSTITUTE` for UTF-8. Both quote characters are escaped and malformed UTF-8 is substituted. This is not general JavaScript, CSS or URL validation. Stack fallbacks and two-argument `@push` and `@prepend` use the same escaping. |
| Trusted markup | `TrustedHTML` explicitly promotes host-provided markup. Decoding must not grant trust. A raw echo bypasses escaping. `AttributeBag.HTML` and `RenderHTML` validate names and safely serialize double-quoted attributes, but do not validate URL schemes or event-handler semantics. `RenderHTML` exposes errors, while `HTML` returns empty markup on error. Untrusted compatibility output from `String` must not be used as markup. |
| JSON and JavaScript | Default `@json` and `@js` flags escape HTML delimiters and quotes in data. Caller-selected JSON flags can opt out. JSON and JS encoders also have a fixed 1,024-container ceiling. |
| Loading | Reject invalid logical keys before filesystem access. Roots, namespace bindings and custom loaders are trusted configuration. `DirLoader` uses `os.Root` to confine lookups and reject symlink escapes. `FSLoader` requires a confined filesystem supplied by the caller. Built-in loaders enforce the source limit during reads. The Laravel adapter defaults to `resources/blade/`, separate from native `resources/views/`. Only allow-list keys a caller is authorized to request. |
| Source rewriting | `WithPrecompiler` is trusted, runs on original source after checking `MaxSourceBytes`, and its result is checked again before parsing. Work charges cover the original and returned bytes, not the callback's own runtime or allocations. Register deterministic, concurrency-safe rewrites. Diagnostics use transformed source. |
| Reflection and host calls | Data traversal enforces depth and rejects cycles where needed. Template-local assignments cannot mutate caller-owned values through aliases. Host functions and methods execute with application privileges and can still mutate, allocate or block. Expose narrow, read-only values. |
| Panic and error boundary | Public rendering converts unexpected synchronous Go panics into `ErrRender`, with location when known and without disclosing the panic payload. It does not undo side effects, catch panics in other goroutines, or interrupt blocked callbacks. Treat diagnostic source, data and view stacks as sensitive. |
| Fragments and regions | Ordinary fragment selection executes the full view and falls back to the full result on an absent capture. Nested captures share the session's output/work limits and are charged separately against cumulative retention. Independent regions require an engine-owned view capability. A pinned selection rejects a changed revision. Early completion is opt-in and limited to the region's direct output. Neither selection method authorizes access to a view. |
| Adapter request data | Install the adapter per app. Supply only template-safe values through the per-installation `config()` allow-list, injection aliases and request context. No ambient framework configuration is implicitly exposed. Keep data immutable during a render. CSRF fields depend on the session token and do not replace middleware. |
| Adapter authorization and routes | Missing or invalid guards and failed policy checks fail closed. An unavailable or errored policy is not a denial that makes `@cannot` pass. Unknown routes and invalid parameters fail rendering rather than substituting a usable URL. Route helpers do not authorize actions or sanitize arbitrary URL input. Branch directives never replace endpoint authorization. |
| Test recording | `bladetest.RecordedView` is a test-only snapshot keyed by exact response identity. Each recorder keeps at most 32 entries. Per-entry output is clipped at 256 KiB. Data capture omits the snapshot if it exceeds 32 KiB of string data, 1,024 nodes, or depth 16. The snapshot does not retain methods or original data pointers. Treat captures as sensitive and keep recording disabled outside tests. |

One render shares the following budgets across includes, components, slots,
nested fragments and extension callbacks.

| Budget | Default |
| --- | ---: |
| `MaxSourceBytes`, per original or prepared source before lexing | 4 MiB |
| `MaxParseDepth`, Blade and expression/statement AST depth | 256 |
| `MaxDepth`, active render or callback frames | 64 |
| `MaxOutputBytes`, output and cumulative retained fragments, counted separately | 8 MiB each |
| `MaxIterations`, loop steps | 100,000 |
| `MaxExpansion`, generated collection elements and extension expansion units | 100,000 |
| `MaxDataDepth`, data traversal | 128 |
| `MaxWork`, aggregate interpreter steps and byte operations | Off, opt-in |

Limit exhaustion returns `ErrLimit`. See [work accounting](work-cost-table.md)
for metered operations. Work units are not a bound on native callback time
or process memory. Context cancellation is cooperative.

The lexer/parser, expression/statement evaluator, renderer, HTML escape,
JSON/JS encoders, and attribute bag are fuzzed with committed seed corpora.
Panics are bugs. The evaluator and render fuzz targets disable panic recovery
in tests so unexpected panics fail the campaign.
