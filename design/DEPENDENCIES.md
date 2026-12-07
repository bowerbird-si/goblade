# Goblade Dependency Weight & Binary Footprint Audit

This note records the package dependency boundaries, binary footprint
measurements, and the optional `goblade_no_format` build tag introduced in
M11 (`GIN-5007`).

## Package Isolation Model

Goblade separates the core template engine from optional subpackages so
consumers pay only for the layers they import:

| Import path | Purpose | External runtime dependencies (default) | External runtime dependencies (`-tags goblade_no_format`) |
| --- | --- | --- | --- |
| `github.com/bowerbird-si/goblade` | Core parser, compiler, interpreter, compiled-template runtime, components, layouts, collections | `laravel-go-format` (+ `regexp2`, `uuid`, `goldmark`, `x/text`) | **None (Go standard library only)** |
| `github.com/bowerbird-si/goblade/translate` | Laravel-compatible translation loader, plural selector, placeholder replacements | `laravel-go-format` (+ `regexp2`, `uuid`, `goldmark`, `x/text`) | **None (Go standard library only)** |
| `github.com/bowerbird-si/goblade/pagination` | Length-aware, simple, and cursor pagination views | `laravel-go-format` + `go.laravel.com/pagination` | `go.laravel.com/pagination` only (1 package) |
| `github.com/bowerbird-si/goblade/mail` | Markdown email renderer, HTML/text channels, CSS inliner | `goldmark`, `x/net/html`, `go.laravel.com/mail`, `laravel-go-format` | `goldmark`, `x/net/html`, `go.laravel.com/mail` (no `laravel-go-format`) |
| `github.com/bowerbird-si/goblade/laravel` | `go.laravel.com/framework` HTTP, gate, Vite, and middleware adapter | `go.laravel.com/framework` + core | `go.laravel.com/framework` (no `laravel-go-format`) |
| `github.com/bowerbird-si/goblade/bladetest` | Testing helpers and response assertions | `go.laravel.com/web` + core | `go.laravel.com/web` (no `laravel-go-format`) |
| `github.com/bowerbird-si/goblade/cmd/goblade` | Offline CLI (`check`, `build`, `migrate`, `lang`, `report`) | `x/tools`, `x/mod`, `x/net`, `BurntSushi/toml`, `laravel-go-format` | Offline build tool only; not linked into server binaries |

Core `goblade` and `goblade/translate` never import `go.laravel.com/*`,
`golang.org/x/tools`, gRPC, OpenTelemetry, or Redis. `goblade/pagination` adds
only the standalone `go.laravel.com/pagination` package (no framework, gRPC, or
OpenTelemetry). Automated dependency boundary tests in `dep_isolation_test.go`
fail CI if any forbidden package leaks into these import graphs.

## Measured Binary Footprints

Measured on `linux/amd64` with `go1.27.4` using minimal standalone consumer
binaries (`go build` and `go build -ldflags="-s -w"`):

| Consumer target | Total packages | Third-party packages | Unstripped | Stripped (`-s -w`) | Delta vs default |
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

### Where the ~6.36 MB Default Core Weight Comes From

In a default build, importing `github.com/bowerbird-si/goblade` registers the
five Laravel formatting helper namespaces (`php.*`, `str.*`, `number.*`,
`carbon.*`, and `js.*`), which link `github.com/bowerbird-si/laravel-go-format`
and its four transitive libraries:

- `laravel-go-format/carbon`: 400+ embedded ICU/CLDR locale tables for
  localized date/time formatting and relative-time strings.
- `laravel-go-format/str` and `php`: PHP 8.4 Unicode case/transliteration
  tables, `yuin/goldmark` (Markdown), `dlclark/regexp2` (PCRE-compatible regex),
  `google/uuid`, and `golang.org/x/text`.

Default builds remain unchanged and 100% SemVer-compatible so Laravel-migrated
templates get every built-in helper out of the box.

## Optional `goblade_no_format` Build Tag

Services that format values in Go (or via Go methods on view structs) and do
not call `php.*`, `str.*`, `number.*`, `carbon.*`, or `js.from(...)` inside
templates can build with:

```sh
go build -tags goblade_no_format ./...
```

### What Continues to Work

- All Blade syntax and directives (`@if`, `@foreach`, `@forelse`, `@switch`,
  `@extends`, `@section`, `@yield`, `@push`, `@stack`, `@include*`, `@each`,
  `@props`, `@aware`, `@class`, `@style`, `@json`, `@js`, `@fragment`,
  `@region`, `@lang`, `@choice`, `@csrf`, `@method`, `@error`, `@session`,
  `@auth`, `@guest`, `@can`, `@env`, `@production`, custom directives).
- Anonymous and class-like components, slots, and `AttributeBag`.
- `goblade build` ahead-of-time compiled catalogs and direct Go method/function
  lowering.
- Core built-ins (`collect`, `arr.*`, `collection.*`, `len`, `count`, `empty`,
  `isset`, `e`, `json`, `js(...)`, `range`, `int`, `float`, `string`, `bool`,
  `__`, `trans`, `trans_choice`).
- `goblade/translate`, `goblade/pagination`, `goblade/mail`, `goblade/laravel`,
  and `goblade/bladetest`.
- Custom helpers registered via `goblade.WithShare` (including registering your
  own `"str"` or `"number"` map/struct if desired).

### Trade-offs Under `-tags goblade_no_format`

- Accessing the disabled built-in namespaces (`php`, `str`, `number`, `carbon`,
  `js.from`, or `@use('str')`) without providing a custom binding via
  `WithShare` or template data returns `goblade.ErrType` with a message naming
  `goblade_no_format`. (`isset(str)` evaluates to `false`; template variables
  named `str`, `number`, etc. continue to work normally.)
- `goblade/translate` switches from `laravel-go-format`'s PHP 8.4 Unicode
  casing/float tables to Go standard-library `unicode.ToUpper` /
  `strings.ToUpper` and `strconv.FormatFloat`. Standard Latin/UTF-8
  translations and all plural rules behave identically; PHP-specific
  multi-character case expansions (such as `ß -> SS`) and PHP uppercase
  scientific float formatting (`1.0E+15`) follow Go's standard library instead.

## Reproducing the Measurements

To re-verify dependency isolation locally:

```sh
# Confirm zero third-party runtime dependencies in core and translate:
go list -tags goblade_no_format -f '{{join .Deps "\n"}}' . ./translate \
  | grep '\.' | grep -v '^github.com/bowerbird-si/goblade' \
  | grep -v '^crypto/' | grep -v '^vendor/'

# Run the full runtime test suite under goblade_no_format:
go test -race -tags goblade_no_format . ./internal/eval ./translate ./pagination ./mail ./bladetest ./laravel
```
