# Goblade specification

Goblade compiles Blade markup and directives for Go applications. The compatibility reference for Blade behavior is Laravel **13.39.0**, with PHP 8.4 as the fixture runtime. For equivalent supported templates and inputs, the target is byte-identical rendered HTML, including whitespace. Go expressions and host values are governed by [Semantics](SEMANTICS.md). A recognized directive in the M0 syntax tree does not imply that it already renders.

## Public API direction

This sketch names the intended rendering surface. M0 supplies the source, option, trust, and error contracts, with no public rendering entry point yet.

```go
views := goblade.MemoryLoader(map[string]string{
    "account": "<p>{{ user.Name }}</p>",
})
engine := goblade.New(goblade.WithLoader(views), goblade.MaxDepth(32))
html, err := engine.Render("account", map[string]any{"user": user})
err = engine.RenderTo(w, "account", data, goblade.WithFragment("details"))
```

Source providers implement `Load(key string) (Source, error)` and `Exists(key string) bool`. `FSLoader` accepts embedded or other `fs.FS` sources. `DirLoader(dir, true)` reloads when a file's mtime or size changes. With reload off, successfully loaded revisions remain cached. `ChainLoader` checks ordered roots, including `vendor/pkg/view.blade.html` overrides for `pkg::view`, before a namespace fallback. Logical keys have dot-separated ASCII alphanumeric, hyphen or underscore segments, optionally preceded by one namespace and `::`. Validation precedes all filesystem access. Keys are not filenames. Directory mounts and namespace bindings are trusted configuration. `DirLoader` uses `os.Root` to resolve paths and does not follow symlinks outside the configured root. `FSLoader` requires a caller-supplied confined filesystem such as `embed.FS` or `root.FS()`. Built-in file loaders read at most `MaxSourceBytes` plus one byte and return `ErrLimit` for oversized sources before hashing, caching, or converting to text. Standalone loads default to 4 MiB. Custom loaders receive the same size check on the source they return.

`WithPrecompiler(func(Source) (string, error))` rewrites trusted source before parsing. It applies to loaded views and inline templates, with `MaxSourceBytes` enforced before and after the callback. Compiled revisions may be cached, so the callback must be deterministic and concurrency-safe. Diagnostics locate the transformed source.

`RenderFragment` and `WithFragment` execute the full view and select the named capture when it exists. An absent fragment returns the full rendered view, matching Laravel 13.39.0. The output byte limit also applies separately to the cumulative copies retained by fragment captures, including nested captures.

`Error` reports a sentinel kind, source location and view stack. Use `errors.Is(err, goblade.ErrMissingView)` or `errors.As` instead of matching text. Missing sources differ from missing data keys. Empty source is valid and produces no output. An immutable engine serves concurrent isolated renders. Custom loaders and callbacks must provide their own synchronization. Mutating caller data concurrently with a render is outside the contract.

## Language and compatibility

- Regular echoes `{{ value }}` and triple echoes `{{{ value }}}` escape text. `{!! value !!}` is explicit raw output. `TrustedHTML` is the host-side trust boundary.
- Stack fallbacks and two-argument `@push` and `@prepend` use the same escaping as regular echoes. Explicitly trusted HTML is preserved.
- Blade keeps its established directives, comments, escaped forms, component/tag syntax, and named slots. `@foreach (value in items)` binds values and `@foreach (key, value in items)` binds both. `@for` uses Go's loop header. `@code` uses a bounded Go-first statement subset, never PHP or arbitrary native Go.
- Identifiers have no PHP sigil. Struct members, map indexing, function calls, numeric types and conditions use Go semantics. Single-quoted strings, ordered map literals, compact closures, ranges, `?.`, `??` and `?:` extend the Go syntax. There is no PHP coercion, loose equality, unchecked code execution, import or arbitrary reflection API.
- Unknown directives remain literal. Built-in and registered Goblade directive names compare case-insensitively. Raw PHP is retained for migration and diagnosed on Go-first compilation. Goblade does not reproduce PHP parser accidents or promise runtime compatibility for PHP source.
- Templates and registrations are trusted code. View data is not. Defaults and limits are specified in the [threat model](threat-model.md).

## Whitespace contract

| Rule | Owner | Behavior |
| --- | --- | --- |
| W1 | Lexer | Keep literal bytes, including CR, CRLF and nonbreaking spaces. |
| W2 | Lexer/parser | A whole-tag directive consumes one directly following LF, CRLF or CR. Horizontal padding after the directive prevents this. Comments vanish before the decision. `@class`, `@style`, `@extends` and `@extendsFirst` keep it. `@switch` uses W12 instead. |
| W3 | Lexer | Echoes keep a following LF or CRLF. A lone CR is consumed by the PHP closing tag. |
| W4 | Lexer | Remove comments, preserving adjacent text. |
| W5 | Lexer/parser | Closing component/slot tags and self-closing component tags consume one adjacent newline. Opening tags do not remove a newline from slot content. |
| W6 | Renderer | Trim each rendered slot with PHP's byte set: space, tab, LF, CR, NUL and vertical tab. |
| W7 | Lexer | Raw blocks, then comments, then component tags, then statements and echoes. ASCII word bytes before an `@` stop directive recognition. Escaped directives/echoes print their literal form. |
| W8 | Parser | Keep terminal newlines unless W2 or W5 consumes one. |
| W9 | Renderer | Left-trim every rendered view with the W6 byte set, after expression evaluation. |
| W10 | Lexer/parser | Names match without ASCII case. A balanced argument group may follow a name after horizontal spacing. No argument group means the spacing stays text. |
| W11 | Parser | A named slot opening adds a space on each side. Its closer has a leading space only. The slot's own trim applies at render time. |
| W12 | Parser/renderer | Discard the prefix inside `@switch` before its first arm. Keep the newline after escaped directives and `@verbatim`. Leading view whitespace in an inherited render follows W9. |

## Staged scope

| Stage | Acceptance boundary |
| --- | --- |
| M0 | Design, contracts, loader, lossless scanner, recoverable Blade AST and Go-first syntax AST. |
| v0.1 | Standalone escaped/raw echoes, core evaluation, loops, code, includes and stable diagnostics. |
| v0.2 | Layouts, sections, stacks, components, slots, props, aware, and attribute handling. |
| v0.3 | Laravel for Go integration, authorization/session/translation adapters, and extension registration. |
| v0.4 | Region and fragment tooling, static checking, and bounded cache/prepare behavior. |
| v0.5 | Migration and fixture coverage for the supported directive matrix. |

No PHP interpreter, PHP class components, or universal translations of PHP application code are implied by this roadmap.
