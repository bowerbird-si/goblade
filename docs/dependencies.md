# Dependencies and binary footprint

Goblade separates the core template engine from optional framework, mail, pagination, and CLI packages so applications only link the layers they import.

## Package isolation

| Import path | Purpose | Third-party runtime dependencies (default) | Third-party runtime dependencies (`-tags goblade_no_format`) |
| --- | --- | --- | --- |
| `github.com/bowerbird-si/goblade` | Core engine, IR, interpreter, compiled runtime, components, layouts, collections | `laravel-go-format` (`regexp2`, `uuid`, `goldmark`, `x/text`) | **None (Go standard library only)** |
| `github.com/bowerbird-si/goblade/translate` | JSON dictionaries, plural selector, placeholder replacements | `laravel-go-format` (`regexp2`, `uuid`, `goldmark`, `x/text`) | **None (Go standard library only)** |
| `github.com/bowerbird-si/goblade/pagination` | Length-aware, simple, and cursor pagination views | `laravel-go-format` + `go.laravel.com/pagination` | `go.laravel.com/pagination` only (1 package) |
| `github.com/bowerbird-si/goblade/mail` | Markdown email renderer, HTML/text channels, CSS inliner | `goldmark`, `x/net/html`, `go.laravel.com/mail`, `laravel-go-format` | `goldmark`, `x/net/html`, `go.laravel.com/mail` |
| `github.com/bowerbird-si/goblade/laravel` | Laravel for Go adapter (`@csrf`, `@error`, `@auth`, `@can`, `@vite`) | `go.laravel.com/framework` + core | `go.laravel.com/framework` |
| `github.com/bowerbird-si/goblade/bladetest` | View response recorder and test assertions | `go.laravel.com/web` + core | `go.laravel.com/web` |
| `github.com/bowerbird-si/goblade/cmd/goblade` | Offline CLI (`check`, `build`, `migrate`, `lang`, `report`) | `x/tools`, `x/mod`, `x/net`, `BurntSushi/toml`, `laravel-go-format` | Offline build tool; never linked into servers |

Core `goblade` and `goblade/translate` never import `go.laravel.com/*`, `golang.org/x/tools`, gRPC, OpenTelemetry, or Redis. `goblade/pagination` imports only the standalone `go.laravel.com/pagination` package. Automated tests (`TestDependencyIsolation`) enforce these boundaries in CI.

## Measured binary sizes

Measured on `linux/amd64` with Go 1.27.4 using minimal consumer binaries (`go build` and `go build -ldflags="-s -w"`):

| Consumer target | Total packages | Third-party packages | Unstripped | Stripped (`-s -w`) | Savings vs. default |
| --- | ---: | ---: | ---: | ---: | ---: |
| `html/template` (stdlib baseline) | 89 | 0 | 6.08 MB | 4.11 MB | — |
| `goblade` (`-tags goblade_no_format`) | 134 | **0** | 8.56 MB | **5.80 MB** | **-52.3%** |
| `goblade` (default) | 175 | 20 | 16.12 MB | 12.16 MB | — |
| `goblade/translate` (`-tags goblade_no_format`) | 81 | **0** | 4.10 MB | **2.72 MB** | **-22.1%** |
| `goblade/translate` (default) | 150 | 17 | 5.17 MB | 3.49 MB | — |
| `goblade/pagination` (`-tags goblade_no_format`) | 142 | 1 | 8.97 MB | **6.11 MB** | **-50.6%** |
| `goblade/pagination` (default) | 178 | 21 | 16.38 MB | 12.36 MB | — |
| `goblade/mail` (`-tags goblade_no_format`) | 294 | 56 | 13.89 MB | **9.61 MB** | **-34.4%** |
| `goblade/mail` (default) | 304 | 66 | 19.72 MB | 14.66 MB | — |
| `goblade/laravel` (`-tags goblade_no_format`) | 564 | 303 | 26.10 MB | **18.05 MB** | **-21.4%** |
| `goblade/laravel` (default) | 573 | 312 | 31.81 MB | 22.96 MB | — |

In a default build, the extra ~6.36 MB in core `goblade` comes from `laravel-go-format` (400+ embedded Carbon ICU/CLDR locale tables, PHP 8.4 Unicode casing tables, `goldmark`, `regexp2`, `uuid`, and `golang.org/x/text`).

## Zero-dependency core with `-tags goblade_no_format`

If your templates format values in Go (or through methods on Go view structs and `WithShare` helpers) rather than calling `php.*`, `str.*`, `number.*`, `carbon.*`, or `js.from(...)` in templates, build with:

```sh
go build -tags goblade_no_format ./...
```

### What stays enabled

- All Blade syntax and directives (`@if`, `@foreach`, `@forelse`, `@switch`, `@extends`, `@section`, `@yield`, `@push`, `@stack`, `@include*`, `@each`, `@props`, `@aware`, `@class`, `@style`, `@json`, `@js`, `@fragment`, `@region`, `@lang`, `@choice`, `@csrf`, `@method`, `@error`, `@session`, `@auth`, `@guest`, `@can`, `@env`, `@production`, custom directives).
- Components, slots, `AttributeBag`, prepended loaders, shared sections, echo source transforms, and `goblade build` compiled catalogs.
- Core built-ins: `collect`, `arr.*`, `collection.*`, `len`, `count`, `empty`, `isset`, `e`, `json`, `js(...)`, `range`, `int`, `float`, `string`, `bool`, `__`, `trans`, `trans_choice`.
- All optional subpackages (`translate`, `pagination`, `mail`, `laravel`, `bladetest`) and custom helpers via `WithShare`.

### What changes under `-tags goblade_no_format`

- Calling the omitted formatting namespaces (`php.*`, `str.*`, `number.*`, `carbon.*`, `js.from(...)`, or `@use('str')`) without registering a custom replacement via `WithShare` or template data returns `goblade.ErrType` naming `goblade_no_format`. `isset(str)` evaluates to `false`, and template variables named `str`, `number`, etc. work normally.
- `goblade/translate` uses Go standard-library `unicode.ToUpper` / `strings.ToUpper` and `strconv.FormatFloat` instead of `laravel-go-format`'s PHP 8.4 Unicode/float tables. Plural rules and standard UTF-8 translations behave identically; PHP-specific multi-character uppercase expansions (such as `ß -> SS`) and uppercase scientific float formatting follow Go's standard library instead.
