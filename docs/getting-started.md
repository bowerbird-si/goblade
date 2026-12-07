# Getting started

Install Goblade in Go 1.27 or later, configure a view loader, reuse one Engine across requests and inspect structured render errors.

```sh
go get github.com/bowerbird-si/goblade
```

## Quick example

```go
package main

import (
	"fmt"
	"log"

	"github.com/bowerbird-si/goblade"
)

func main() {
	views := goblade.MemoryLoader(map[string]string{
		"welcome": "<p>Hello {{ name }}</p>",
	})
	engine := goblade.New(goblade.WithLoader(views))
	output, err := engine.Render("welcome", map[string]any{"name": "Go & Blade"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(output) // <p>Hello Go &amp; Blade</p>
}
```

## Choose a loader

Construct one `*goblade.Engine` at startup and reuse it concurrently across requests:

| Loader | Source | Typical use |
| --- | --- | --- |
| `MemoryLoader(views)` | In-memory `map[string]string` | Unit tests and small static templates. |
| `DirLoader(root, reload)` | Local directory (`account/profile.blade.html` for `account.profile`) | Local development (`reload = true`) or filesystem deployments. |
| `FSLoader(fsys)` | Any `fs.FS` rooted at the views directory (such as `fs.Sub(embedFS, "views")`) | Single-binary production deployments with `embed.FS`. |
| `ChainLoader(roots, namespaces)` | Ordered root loaders + named package namespaces (`mail::button`) | Apps with theme overrides and package view namespaces (`vendor/<ns>/...`). |

Layer a theme or tenant override ahead of base templates with `WithPrependedLoader`:

```go
base := goblade.DirLoader("resources/blade", false)
overrides := goblade.DirLoader("resources/theme-blade", false)
engine := goblade.New(
	goblade.WithLoader(base),
	goblade.WithPrependedLoader(overrides),
)
```

## Render entry points

- `engine.Render(view, data, opts...)` — renders a named view to a `string`.
- `engine.RenderTo(w, view, data, opts...)` — buffers output until the template succeeds before writing to `w`.
- `engine.RenderFragment(view, name, data, opts...)` / `RenderFragments` — executes the view and returns the captured `@fragment` block(s).
- `engine.RenderSections(view, data, opts...)` / `RenderSectionList` — returns captured `@section` contents.
- `engine.RenderString(source, data, opts...)` — renders trusted inline template source (never pass untrusted user input as `source`).
- Per-render options: `goblade.WithContext(ctx)` (cancellation/deadlines), `goblade.WithFragment(name)`, `goblade.WithRenderShare(key, val)`, `goblade.StrictMissingKeys(true)`.

```go
var buf bytes.Buffer
err := engine.RenderTo(&buf, "orders.show", map[string]any{"order": order},
	goblade.WithContext(ctx),
	goblade.StrictMissingKeys(true),
)

// Capture only the @fragment('items') block for an HTMX or partial response:
partial, err := engine.RenderFragment("orders.show", "items", map[string]any{"order": order})
_, _ = partial, err
```

## Error handling

Match error categories with `errors.Is` and unwrap structured diagnostics with `errors.As`:

| Sentinel | Meaning |
| --- | --- |
| `goblade.ErrMissingView` | Requested view, include or component was not found by the loader. |
| `goblade.ErrSyntax` | Template or expression parse error. |
| `goblade.ErrType` | Type mismatch (for example, non-boolean condition in `@if`). |
| `goblade.ErrMissingKey` | Undefined identifier or missing key under `WithStrictMissingKeys(true)`. |
| `goblade.ErrRender` | Runtime evaluation error, helper error, or recovered synchronous panic. |
| `goblade.ErrLimit` | Source, depth, output, iteration, expansion or `MaxWork` budget exceeded. |
| `goblade.ErrJSONEncoding` | `@json` / `@js` encoding failure. |
| `goblade.ErrUntrustedHTML` | Untrusted data rejected where `TrustedHTML` is required. |

Unwrap `*goblade.Error` with `errors.As(err, &bladeErr)` to log `View`, `File`, `Line`, `Col`, `Snippet` and `Stack` internally. Do not expose raw template diagnostics to HTTP clients:

```go
out, err := engine.Render("account.show", data, goblade.WithContext(ctx))
if err != nil {
	var bladeErr *goblade.Error
	if errors.As(err, &bladeErr) {
		log.Printf("view=%s %s:%d:%d: %s", bladeErr.View, bladeErr.File, bladeErr.Line, bladeErr.Col, bladeErr.Message)
	}
	return "", err
}
```

## Next steps

- [Expressions and syntax](syntax.md) — Go-first expressions, collections and formatting helpers.
- [Components and slots](components.md) — anonymous and Go components, `@props`, `@aware` and `AttributeBag`.
- [Directives](directives.md) — layouts, stacks, fragments, regions and engine extensions.
- [Ahead-of-time view generation](codegen.md) — compile `.blade.html` trees into Go with `goblade build`, inspect benchmarks, and choose between codegen and the interpreter.
- [Laravel for Go](laravel.md) — `goblade/laravel` adapter and `bladetest` assertions.
- [Cookbook](cookbook.md) — compiled recipes covering standalone and Laravel workflows.
- [Troubleshooting](troubleshooting.md) — common Go-first, fragment, Laravel and limit fixes.
