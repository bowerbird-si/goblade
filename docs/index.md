# Goblade guide

Render Blade layouts, components, slots, directives and fragments in Go 1.27+ using Go-first expressions and optional Laravel for Go integration.

The core module (`github.com/bowerbird-si/goblade`) runs with zero framework dependencies. The optional `github.com/bowerbird-si/goblade/laravel` adapter integrates with Laravel for Go 0.3 and pairs with `github.com/bowerbird-si/goblade/bladetest` for response assertions. Laravel 13.39.0 is the conformance reference for rendered markup, not a PHP runtime.

## Start here

- [Getting started](getting-started.md) — install Goblade, choose a loader, render views and inspect typed errors.
- [Migrating from PHP](migrating-from-php.md) — map PHP Blade templates to Go-first expressions and review semantic differences.
- [Migration CLI](migration.md) — convert PHP Blade trees and language files with `goblade migrate`, `goblade lang`, and `goblade report`.

## Core guide

- [Expressions and syntax](syntax.md) — echoes, escaping, `?.` / `??`, structs, collections, `@let` / `@code`, and `str`/`number`/`carbon` helpers.
- [Components and slots](components.md) — anonymous and Go components, `@props`, `@aware`, named slots, `AttributeBag` and dynamic components.
- [Directives](directives.md) — control flow, layouts, stacks, fragments, regions and custom directive/composer hooks.
- [Translations](translations.md) — JSON dictionaries, plural forms, placeholders and request locales.
- [Security and limits](security.md) — trust boundaries, `TrustedHTML`, `AttributeBag` safety, resource limits and panic recovery.

## Laravel and testing

- [Laravel for Go](laravel.md) — `blade.Package(...)`, request-scoped directives (`@csrf`, `@error`, `@auth`, `@can`, `@vite`), fragments and `bladetest`.
- [Pagination views](pagination.md) — length-aware, simple and cursor links with translated stock views.
- [Markdown mail](mail.md) — independent HTML and text bodies with component and theme overrides.
- [Static checking](checker.md) — run `goblade check` to type-check templates against Go view models, catch unsafe HTML output and enforce CI policies.
- [Ahead-of-time generation](codegen.md) — build a Go view catalog, register it on an engine and check generated files in CI.

## Recipes, performance, and reference

- [Cookbook](cookbook.md) — compiled, test-backed recipes for layouts, components, formatting helpers, extensions, limits and Laravel views.
- [Performance and benchmarks](performance.md) — warm/cold `benchstat` results for interpreter vs. `goblade build` vs. `html/template`, `pongo2 v6`, and `Jet v6`.
- [Dependencies and binary footprint](dependencies.md) — package isolation matrix, measured binary sizes, and zero-third-party-dependency builds via `-tags goblade_no_format`.
- [API and CLI reference](api-reference.md) — quick index of every exported Go package and `goblade` CLI command.
- [Troubleshooting](troubleshooting.md) — common fixes for Go-first booleans, `ErrMissingKey`, `??`, `RenderFragment`, `resources/blade` and `@csrf`.

Community package, not affiliated with Laravel.
