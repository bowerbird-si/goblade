# Getting started

Install Goblade, register a loader, and reuse one engine across renders.

```sh
go get github.com/bowerbird-si/goblade
```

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

- `DirLoader(root, reload)` reads files such as `account/profile.blade.html`
  for the logical key `account.profile`. Set `reload` for development.
- `FSLoader(fsys)` takes a filesystem rooted at your views, such as an embedded
  filesystem narrowed with `fs.Sub`.
- `ChainLoader(roots, namespaces)` tries roots in order. For `mail::button` it
  checks `vendor/mail/button.blade.html` in the roots before the namespace loader.

Use `RenderTo(w, view, data)` to write the result. It buffers template output
until the render succeeds. Writer failures can still leave partial writes.
Use `RenderString(source, data)` for trusted inline templates, not user input.
Pass `WithContext(ctx)` for per-render cancellation.

Use `errors.Is` with sentinels such as `ErrMissingView`, `ErrSyntax`, `ErrType`,
`ErrRender`, and `ErrLimit`. Use `errors.As` with `*goblade.Error` for diagnostic
location and view stack when available. Don’t expose those diagnostics to clients.
