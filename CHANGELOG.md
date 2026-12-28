# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

## [0.10.0] - 2026-12-28

Requires `go.laravel.com` v0.7.0 (was v0.4.0) and `github.com/bowerbird-si/laravel-go-format` v0.4.0 (was v0.3.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.7.0 (was v0.4.0).
- Updated `github.com/bowerbird-si/laravel-go-format` to v0.4.0 (including `tools/_benchcmp/go.mod`).

### Migration from 0.9

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/goblade v0.9.0
    go.laravel.com v0.4.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.7.0 github.com/bowerbird-si/goblade@v0.10.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/goblade v0.10.0
    go.laravel.com v0.7.0
)
```

No package API changes are needed.

## [0.9.0] - 2026-12-17

### Changed

- **Breaking:** Upgraded the minimum `go.laravel.com` requirement from `v0.3.0` to `v0.4.0` and updated `github.com/bowerbird-si/laravel-go-format` from `v0.2.0` to `v0.3.0`.
- Updated the package kit pin to `kit-v0.3.27`.
- Allowed lightweight transitive helper packages of `go.laravel.com/pagination` (`internal/modelstate`, `str`) in `TestDependencyIsolation` while continuing to enforce direct-import and framework-runtime isolation.

### Migration

- **Upgrading from `v0.8.x`:** Upgrade your application to `go.laravel.com v0.4.0` (`go get go.laravel.com@v0.4.0 && go mod tidy`) before bumping to `goblade v0.9.0`. Core `goblade`, `goblade/translate`, `goblade/pagination`, `goblade/mail`, `goblade/laravel`, and `goblade/bladetest` public APIs are unchanged. Applications staying on `go.laravel.com v0.3.0` can continue on `v0.8.x`, which receives security fixes until 17 Mar 2027.

## [0.8.2] - 2026-12-14

### Changed

- Refreshed warm, cold, writer, fragment, region, and multi-engine benchmarks in `design/PERFORMANCE.md`, `docs/performance.md`, and `docs/home.toml` against Go 1.27.5 with default finite `DefaultMaxWork`.
- Updated `design/threat-model.md` and `docs/security.md` to cover finite `DefaultMaxWork`, `RestrictedEngine` / `RestrictedPolicyV1`, spread-attribute provenance (`ForwardedKeys`), ahead-of-time compiled call guards, bounded formatting and mail helpers, collection handle bounds, and the 2026-12-14 13-target fuzz campaign (2,518,676 executions, zero panics or crashes).

## [0.8.1] - 2026-12-14

### Added

- Runnable Go examples for the core API, Blade directives, and the Laravel, testing, mail, pagination, and translation packages.

### Changed

- Updated the directive and API references to cover branch and closing syntax, classic components, and adapter behavior.
- Updated the package kit pin to `kit-v0.3.23`.

## [0.8.0] - 2026-12-11

### Changed

- **Breaking:** Upgraded the minimum `go.laravel.com` requirement from `v0.2.0` to `v0.3.0` and updated `github.com/bowerbird-si/laravel-go-format` from `v0.1.1` to `v0.2.0`.
- Updated `auth.WithUser` examples and test users to implement `go.laravel.com/auth.Authenticatable` (`AuthIdentifier`, `AuthPassword`, `AuthRememberToken`).

### Migration

- **Upgrading from `v0.7.x`:** Upgrade your application to `go.laravel.com v0.3.0` (`go get go.laravel.com@v0.3.0 && go mod tidy`) before bumping to `goblade v0.8.0`. Any code calling `auth.WithUser(ctx, &user)` must pass a type implementing `go.laravel.com/auth.Authenticatable` (`AuthIdentifier() string`, `AuthPassword() string`, `AuthRememberToken() string`). Core `goblade`, `goblade/translate`, `goblade/pagination`, `goblade/mail`, `goblade/laravel`, and `goblade/bladetest` public APIs are unchanged. Applications staying on `go.laravel.com v0.2.0` can continue on `v0.7.x`, which receives security fixes until 11 Mar 2027.

## [0.7.0] - 2026-12-09

### Added

- Sealed `RestrictedPolicy` v1 (`RestrictedPolicyV1`, `NewRestricted`, `RestrictedEngine`, `CheckString`, `RenderString`, `RenderJSON`, `ErrPolicy`) for untrusted inline Blade templates over explicit JSON data, with four-phase resource ceilings (Preparation, Cold Compile/Admission, Evaluation, and reserved Diagnostic <= 256 bytes), strict RFC 8259 JSON / `map[string]any` preflight preserving exact `int64` semantics, a single-slot compile cache with a nonblocking compile permit, and `goblade check --restricted [--format text|json] <file>...` CLI checking.
- Optional indexing (`?.[` such as `empty?.[0] ?? 'none'`) across expression parsing, runtime evaluation, static checking, and restricted mode.
- Render-scoped PHP collection handles (`internal/collections/handle.go`) for migrated PHP templates (`php.collect`, `Collection::empty`/`wrap`/`make`, shared writes across copies and containers, shallow copy semantics, empty-collection truthiness, JSON display, and cycle-safe `toArray`), preserving Go-first immutability of caller Go slices/maps/structs.
- Prefix component options (`WithComponentPrefixOptions`, `PreserveSlots`, `PreserveClosingNewline`), opener and forwarded attribute metadata (`ComponentOpener`, `ForwardedKeys` on `*ComponentContext`), and `WithPrecompilerContext` (`PrecompilerContext.TagNamespaces` / `TagNamespace`).
- Finite default work ceiling (`DefaultMaxWork = 1 << 30`) on `Engine` renders with `UnlimitedMaxWork()` / `MaxWork(0)` opt-out.

### Changed

- Updated the Laravel 13.39 / PHP 8.5 conformance pin to oxblade `v0.5.1` (`1,125` cases, including all 15 `issue-122` collection handle cases and `issue-93` caller-write cases) and reduced corpus pending markers from `18,037` to `17,920` across 7,003 views.
- Updated `SECURITY.md` supported versions row to `0.7.x` and expanded `docs/security.md`, `docs/api-reference.md`, `docs/components.md`, `docs/checker.md`, `docs/troubleshooting.md`, and `example_test.go`.

## [0.6.0] - 2026-12-07

### Added

- First-class user method and function lowering in `goblade build` (`internal/codegen`) and `goblade check` (`internal/check`): direct zero-reflection calls for exported Go methods on user structs, pointers, and named interfaces (including optional leading `context.Context`, `(T, error)` returns, variadic and typed arguments, chained method/field calls, optional navigation `?.`, `@foreach` slice/array/map element type inference, and engine-level `WithShare` globals).
- Shared sections across renders (`NewRenderState(WithSharedSections())`), prepended view loaders (`WithPrependedLoader`, `laravel.WithPrependedDir`/`FS`/`Loader`, `--prepend` / `prepend_views`), and `WithEchoSourceTransform` with source/work bounds.
- Expanded documentation (`docs/performance.md`, `docs/dependencies.md`, `docs/api-reference.md`, and expanded examples across `docs/syntax.md`, `docs/security.md`, `docs/troubleshooting.md`, `docs/getting-started.md`, `docs/checker.md`, `docs/components.md`, `docs/directives.md`, `docs/codegen.md`, `docs/translations.md`, and `docs/migrating-from-php.md`) backed by runnable `Example*` tests across `goblade`, `translate`, `mail`, `pagination`, and `bladetest`.
- Isolated multi-engine benchmark suite (`tools/benchcmp`) comparing Goblade (interpreter and compiled) against `html/template`, `pongo2`, and `Jet`.
- Optional `goblade_no_format` build tag omitting the `laravel-go-format` helper bridge (`php.*`, `str.*`, `number.*`, `carbon.*`, `js.from`) so core `goblade` and `goblade/translate` compile with zero third-party runtime dependencies (-52% stripped binary size), documented in `design/DEPENDENCIES.md` and enforced by `TestDependencyIsolation`.

### Changed

- Reduced runtime allocations and dispatch overhead across both interpreted and compiled execution: inline 4-slot `eval.Scope` bindings, zero-allocation `PushDepth`/`PopDepth`, anonymous component fast-paths, stack-buffered attribute/prop/iterator helpers, zero-allocation clean-ASCII HTML escaping, dense list `collections.Collection`, zero-reflection `map[string]any` lookups, zero-`reflect.New` primitive constant materialization, and hoisted `StaticComponent` candidate slices.
- Updated `mail.Markdown` parity and cumulative table cell caps, upgraded `laravel-go-format` to `v0.1.1` (switching `str.markdown` / `str.inlineMarkdown` to `MarkdownWithLimits` / `InlineMarkdownWithLimits` and expanding Markdown differential coverage to all 3,305 Laravel 13.39 cases), stripped closed Blade comments before lexing tags/directives/echoes, returned ordered translation maps/slices from `trans()` / `__()`, and pinned the conformance oracle to oxblade `v0.3.6` (1,110 cases).

### Fixed

- Hardened lexer comment stripping, linear-time unclosed quote scanning (`codeEnd`, `phpEnd`, `AttributeQuoteEnd`), comment-stripped HTML context checking, comment-aware Laravel directive lowering, and shorthand map entry span remapping.
- Enforced atomic bounded shared section updates, retained-output and work metering for `@section`/`@append`/`@parent`, bounded intermediate `WithEchoSourceTransform` sizes, fast-fail `mail.Markdown` output limits before destination escaping, and stricter caller `MaxOutputBytes` in `mail.Renderer`.
- Fixed prepended override detection for namespaced `pkg::view` keys in compiled views, render-local copying for pointer-receiver methods on value bindings, defined string-keyed map-key-shadows-method preservation, `WithShare(name, nil)` discovery, `str.inlineMarkdown` HTML policy arguments, dynamic scalar keys in `data_get`, and loop-escape scanning across sibling branches.

## [0.5.0] - 2026-12-06

### Added

- Optional ahead-of-time Go code generation via `goblade build` (`cmd/goblade`,
  `internal/codegen`) emitting `gofmt`-formatted `*_blade_gen.go` catalogs
  implementing `goblade.CompiledTemplate` and registered via `goblade.WithCompiled`.
- Deterministic dependency-graph fingerprinting (covering root and transitive
  layouts/includes/components, registrations, transforms, target platform/tags,
  and model types), ownership-manifest verification with exclusive writer lock,
  safe obsolete-file pruning, template/import-cycle safety, stale-generated-code
  recovery, and original-span error mapping after transforms.
- Dual-mode conformance testing (`conformance/codegen_test.go`) verifying all
  1,011 non-diverged Laravel 13.39.0 cases against compiled catalogs with
  `goblade.WithCompiledStats` fast-path execution proofs.
- Full 10-scenario benchmark suite (`bench_test.go`, `internal/benchviews`)
  comparing interpreter, `goblade build` codegen, and `html/template` with
  `benchstat` and `pprof` notes in `design/PERFORMANCE.md`, plus `docs/codegen.md`.

### Changed

- Lazily initialize helper namespaces and render session maps, and use lazy
  `Loop` allocation for `foreach` loops.
- Harden nested migration destinations against in-root directory symlinks via
  shared handle-anchored root helpers (`internal/rootfs`).

## [0.4.0] - 2026-12-06

### Added

- `goblade migrate`, `goblade lang`, and `goblade report` commands
  (`cmd/goblade`, `internal/migrate`) with a bounded pure-Go PHP parser,
  whole-construct inert `todo(...)` markers for unsupported PHP syntax,
  `goblade-migrate.toml` configuration, `--preset livewire`, starter Go
  view-model structs, `--diff OLD..NEW` Git replay, static PHP return-array
  dictionary conversion, round-trip conformance verification, and `FuzzMigrate`.
- Opt-in 63-project / 7,003-view real-world Blade corpus harness (`corpus/`,
  `scripts/corpus`, `tools/corpusworker`, `.github/workflows/corpus.yml`) with
  a locked sandboxed PHP 8.4 + Go baseline (7,003 compiled views, 0 compile
  failures, 0 panics, 1,331/1,466 byte-identical real-world renders) and
  work-cost calibration in `design/work-cost-table.md`.
- Migration CLI guide (`docs/migration.md`).

### Changed

- Top-level `<x-slot>` and `@slot` declarations compile cleanly and report
  `ErrRender` if rendered outside an active component invocation, matching
  Laravel 13.39.0 and supporting layout-slot views and included slot partials.
- Upgraded `package-kit` to `v0.3.3`.

## [0.3.0] - 2026-12-06

### Added

- `goblade/translate` loads JSON dictionaries and renders translation helpers
  and directives with locale fallback, plural forms and ordered replacements.
- `goblade/pagination` adapts Laravel for Go's length-aware, simple and cursor
  paginators and ships translated, overridable stock views.
- `goblade/mail` renders separate HTML and plain-text Markdown mail bodies with
  theme and component overrides before sending or queueing.
- The Laravel adapter exposes translator and locale options, registers the
  stock pagination namespace, and renders messages with `blade.RenderMail`.

### Changed

- The main Laravel byte-oracle suite now runs all 22 previously deferred cases.
  Four documented Go-first divergences remain.
- Upgraded `package-kit` to `v0.3.2` and added `oxblade` twin and related
  package links.

## [0.2.0] - 2026-12-06

### Added

- `goblade check` CLI (`cmd/goblade`) and static type checker (`internal/check`)
  built on `go/packages` and `go/types` with three-outcome classification
  (`valid`, `invalid`, `dynamic`), `warn`/`strict`/`ignore` CI policies, text
  and JSON diagnostics with exact source spans, HTML insertion-context and URL
  scheme checks across static includes, and host-method signature checks.
- Separate-build-directory differential release harness (`scripts/diff-release`,
  `tools/diffrelease`) comparing release tags against `HEAD` on raw output bytes
  and error classes.
- Static checking guide (`docs/checker.md`).

### Changed

- Avoid per-byte slice prefix and empty map lookups in `EchoReader`.

## [0.1.0] - 2026-12-06

### Added

- First release (`0.1.0`) of the Goblade interpreter. Render loader-backed
  or inline Blade templates with escaped echoes, includes, layouts, sections,
  stacks and fragments.
- Go-first expressions and local statements, ordered collections, and string,
  number and date helpers through `laravel-go-format`.
- Components, slots and attribute bags, plus registration hooks for directives,
  conditions, view composers, component families, precompilers and regions.
- An optional `goblade/laravel` adapter for Laravel for Go 0.2 with a separate
  Blade view root and request-bound helpers. `bladetest` records Blade responses
  for tests.
- Six fuzz targets with seed corpora and interpreter benchmarks against
  `html/template`.
- Required CI replay of the pinned Laravel 13.39.0 fixture corpus. Cases
  documented as divergent or deferred do not count as byte matches.
