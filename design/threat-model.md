# Threat model

Templates, registered extensions and host callbacks are application code. They are trusted and are not a sandbox for untrusted authors. Data, decoded input, reflected values and dynamic view keys are untrusted unless the application explicitly promotes them.

| Boundary | Contract |
| --- | --- |
| Ordinary interpolation | Escape like PHP `ENT_QUOTES \| ENT_SUBSTITUTE` for UTF-8. Both quote characters are escaped and malformed input is substituted. This is HTML text/attribute escaping, not general JavaScript, CSS or URL validation. |
| Trusted markup | Nonempty `goblade.HTML` comes from explicit host promotion (`TrustedHTML`, the unsafe raw markup boundary) or from the library-controlled `AttributeBag.RenderHTML` and `AttributeBag.HTML`. The latter quote and escape attribute values but do not validate URL or event-handler semantics. JSON and text decoding must not grant trust. Raw echo opts out of escaping deliberately. |
| Translations | `@lang` and `@choice` emit raw output to match Blade. Use an escaped translation echo for untrusted catalogues or substitutions. |
| Host calls | Go methods and registered callbacks execute with application privileges. No ambient method that would make rendering unsafe should be exposed. A recover boundary translates synchronous Go panics into `ErrRender`, with location when known. It does not undo side effects, catch failures in other goroutines, or interrupt a blocked Go callback. |
| Loading | Reject invalid logical keys before filesystem access. Loader roots, namespace bindings and custom loaders belong to trusted configuration. `DirLoader` uses `os.Root` to confine filesystem lookups and reject symlink escapes. `FSLoader` relies on the caller to supply an already-confined filesystem, such as `embed.FS` or `root.FS()`. Built-in file loaders enforce the source limit during the read, before hashing or caching. |
| Reflection | Enforce data depth and reject cycles on traversal where needed. Never let a template mutate caller-owned values through a local alias. |

Default budgets are shared across nested execution of one render:

| Budget | Default |
| --- | ---: |
| `MaxSourceBytes`, per original or prepared source before lexing | 4 MiB |
| `MaxParseDepth`, combined Blade and expression/statement AST depth | 256 |
| `MaxDepth`, render calls | 64 |
| `MaxOutputBytes`, output bytes and cumulative retained fragment bytes, with separate counters | 8 MiB each |
| `MaxIterations`, loop steps | 100,000 |
| `MaxExpansion`, generated collection elements or extension expansion units | 100,000 |
| `MaxDataDepth`, data traversal | 128 |
| `MaxWork`, aggregate interpreter steps | off, opt-in |

Limit exhaustion returns `ErrLimit`. M0 checks source and parse depth. The JSON and JS encoders also have a fixed 1,024-container ceiling that PHP compatibility flags cannot bypass. Render budgets are enforced when their renderer is implemented. No claim is made that work units account for arbitrary native callback time or memory.

Fuzz targets cover lexer byte partitioning, echo and attribute delimiter handling, parser recovery and depth, standalone expression and statement regions, and loader name rejection. Runtime fuzzing adds escaped output, attribute composition and encoder inputs, reflection over nil and cyclic values, and budget accounting as those execution paths become available.
