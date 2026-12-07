# Goblade v0.6 Roadmap

This note tracks the post-M7 milestones building on `v0.5.0`.

## M8 — Parity catch-up with Oxblade v0.3.5

- Upgrade package kit to `v0.3.8`.
- **Shared sections:** add opt-in shared sections across renders via `RenderState` (`NewRenderState(WithSharedSections())` + `WithRenderState`), normalizing `@@parent` to `@parent` per span between `@parent` markers on `@yield` (stored sections and fallbacks) and `@show`.
- **Prepend locations:** add `WithPrependedLoader` on `Engine` and `WithPrependedDir` / `WithPrependedFS` / `WithPrependedLoader` on the Laravel adapter (last prepended searched first, before the application root), plus `--prepend` / `prepend_views` support in `goblade check` and `goblade build`.
- **Echo-source transforms:** add `WithEchoSourceTransform` to rewrite escaped `{{ ... }}` echo source before parsing while leaving raw echoes, escaped echoes, verbatim blocks, and comments untouched, bounded by `MaxSourceBytes` and `MaxWork` and keyed into the compile cache.
- **Placeholder deviations:** pin and verify all `placeholder-tokens/*` cases, documenting `placeholder-tokens/verbatim-raw-echo` as a deliberate deviation from Laravel's leaked raw-block placeholder.
- **Markdown differential:** adopt updated `laravel-go-format` and port League CommonMark table cell escaped-pipe handling to `goblade/mail`, verifying byte-identical parity across the full 3,305-case Laravel 13.39 Markdown differential.
- Advance `conformance/pin.toml` and `.github/workflows/conformance.yml` to Oxblade `v0.3.5`, passing both interpreter and `goblade build` codegen modes.

## M9 — Performance optimization and multi-engine benchmarks

- Profile with `pprof` (CPU and `alloc_space`) across all benchmark scenarios.
- Optimize `StaticComponent` and `renderComponentCandidates`: eliminate unconditional SHA-256 site hashing, `ComponentContext`/`DirectiveContext` allocation, and `snapshotData` deep copies for anonymous components; avoid unnecessary maps for small attribute lists; hoist static candidate slices; streamline `@props` and slot capture.
- Optimize the collection pipeline (`internal/collections` and closure invocation) in both interpreter and compiled modes: lazy index maps on list-shaped collections, direct fast paths for `Collect`, `filter`, `sort_by`, and `group_by`.
- Optimize `EchoOp`, `ForeachOp`, and scope allocation in compiled and interpreted modes.
- Benchmark against `html/template` and additional Go template engines in an isolated benchmark module (keeping `goblade/go.mod` unchanged).
- Publish reproducible `benchstat` results in `design/PERFORMANCE.md` and `docs/performance.md`.

## M10 — First-class methods on user types

- Ensure calling exported Go methods on user types (value and pointer receivers, optional leading `context.Context`, `(T)` and `(T, error)` returns, chained calls, optional navigation `?.`) and registered engine methods/functions is first-class, statically type-checked in `goblade check`, and lowered to direct fast paths in `goblade build`.

## M11 — Dependency weight and optional heavy features

- Measure minimal consumer dependency graph and binary footprint.
- Keep the default dependency set and build lean, making heavy features optional while preserving SemVer compatibility.

## M12 — Extensive test-backed documentation and release

- Document every directive, component feature, layout, stack, loop, collection helper, translation, mail, pagination, CLI command (`check`, `build`, `migrate`, `lang`, `report`), and codegen workflow with complete, runnable, CI-verified `Example*` tests.
- Add an expanded cookbook, a side-by-side PHP-to-Go Laravel Blade migration guide, a performance guide, troubleshooting, and an API reference index.
- Run independent audit and security reviews, release via `release.yml`, verify on `proxy.golang.org`, and publish the docs pin.
