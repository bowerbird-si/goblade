# Security and limits

Keep template sources and registrations under application control, and treat view data as untrusted.

Goblade is not a sandbox for template authors. Templates can call exposed Go
methods and functions with application privileges. Pass narrow values and
functions, not service containers or credentials. Keep shared inputs read-only
while rendering. Whitelist view and component keys chosen from requests.

`{{ value }}` escapes HTML text and both quote characters. Place dynamic
attribute values inside quotes. HTML escaping does not validate URL schemes,
CSS or script syntax. Use `@json` or `@js` with their default flags for script
data, and validate URLs separately. Avoid raw echoes for untrusted values.
Only use `TrustedHTML` for reviewed or independently sanitized markup.

`AttributeBag.HTML()` and `RenderHTML()` quote and escape attribute values.
They do not make an event-handler attribute or an unsafe URL safe.
`RenderHTML` reports errors that `HTML` omits. Use a fixed set of
application-approved attribute names for user-provided data.

| Engine option | Default |
| --- | ---: |
| `MaxSourceBytes`, for each original or precompiled source | 4 MiB |
| `MaxParseDepth`, Blade and expression/statement nesting | 256 |
| `MaxDepth`, active render or callback frames | 64 |
| `MaxOutputBytes`, output and retained fragment copies, counted separately | 8 MiB each |
| `MaxIterations`, loop steps | 100,000 |
| `MaxExpansion`, generated collection elements and extension work units | 100,000 |
| `MaxDataDepth`, data traversal | 128 |
| `MaxWork`, aggregate interpreter steps and byte operations | Off |

Limits apply across nested views, slots, and callbacks within one render.
Nested fragments charge their retained copies separately from output.
Set `MaxWork` to cap interpreter work even when a template emits little
or no text. Limit exhaustion returns `ErrLimit`. Set deadlines with
`WithContext`. Native callbacks may allocate, block or have side effects
outside these limits. They must honor cancellation themselves.

Goblade is fuzzed with committed seed corpora. Panics are bugs, and public
render entry points convert unexpected synchronous panics to `ErrRender`.
This recovery does not undo side effects or catch panics in other goroutines.
