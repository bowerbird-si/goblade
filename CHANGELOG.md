# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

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
