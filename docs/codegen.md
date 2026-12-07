# Ahead-of-time view generation

Generate Go code from Blade views before building your application. Generated and interpreted views can run together in the same engine.

## Build and register a catalog

Put `Hello {{ name }}` in `resources/blade/welcome.blade.html`, then run this from your application module.

```sh
goblade build
goblade build --check
```

The first command writes a Go package to `viewsgen/`. The second verifies it without changing files. Add the generated package to your existing engine setup.

```go
engine := goblade.New(viewsgen.Option())
html, err := engine.Render("welcome", map[string]any{"name": "Ada"})
```

Import `viewsgen` from your application module. The result is `Hello Ada`. Add your existing `goblade.WithLoader(...)` if the catalog covers only part of your view tree. To register selected views or combine catalogs, pass the results of `viewsgen.Templates()` to `goblade.WithCompiled`. The last entry for a logical name wins.

Rendering does not require the source files for compatible generated views. They take precedence over the loader. While editing templates, use an engine without the catalog for live reload, or regenerate after each change. A dynamic include or component uses the same lookup as a static one. A target absent from the catalog is loaded and interpreted normally. Both modes share render limits, scopes, sections, fragments, stacks, and callbacks.

## Flags

| Flag | Default and use |
| --- | --- |
| `--views` | `resources/blade`. Read `*.blade.html` recursively. For instance, `articles/show.blade.html` becomes `articles.show` and `vendor/ui/card.blade.html` becomes `ui::card`. |
| `--prepend` | Prepended view directories (`prepend_views` in TOML) checked before `--views` when resolving overrides. |
| `--out` | `viewsgen`. Write a dedicated Go package. |
| `--pkg` | Output directory basename. Set it if the directory name is not a Go identifier or if an existing package uses a different name. |
| `--types`, `--go-pkg` | Disabled. Pass Go package patterns such as `./...` to discover model types from calls like `Render("account", map[string]any{"user": user})` and discover literal extension registrations. |
| `--tags` | No extra Go build tags. Pass a comma-separated list when discovering types under build tags. |
| `--goos`, `--goarch` | The current platform. Set both to match your target when cross-compiling. |
| `--config` | No build-time source changes or registration overrides. Set to a TOML file for transforms, explicit model types, or grammar. |
| `--max-source-bytes`, `--max-parse-depth` | 4 MiB and 256, matching `goblade check`. |
| `--check` | Off. Exit nonzero if generation or pruning would change the output. |
| `--prune` | On. Remove only obsolete, regular files listed in the ownership manifest and marked with the generated header. |

With model discovery enabled, generated code lowers direct Go field reads, map/slice indexing, exported Go method calls, and `WithShare` global helper functions without reflection:

- **User methods:** Exported methods on structs (value and addressable pointer receivers), pointers, and named interfaces, including optional leading `context.Context`, `T` or `(T, error)` returns, variadic and defined/typed arguments, chained calls (`user.Profile().DisplayName()`, `user.Profile().Handle`), and optional navigation (`user?.Profile()?.DisplayName()`).
- **Loop element inference:** `@foreach(u in users)` infers the slice, array, or map element and key types directly from the iterable expression without needing extra `build.toml` entries.
- **Engine-level `WithShare` globals:** Functions and typed values registered via `goblade.WithShare("formatCents", formatCents)` are discovered alongside render data and lowered to direct Go calls.
- **Parity & safety:** Field-shadows-method precedence, nil-receiver checks (`IsNilReceiver`), single-execution semantics on chained nil errors (`ErrNilSelect`), depth checks (`EnterCall`/`LeaveCall`), and work accounting (`ChargeMethod`) match the interpreter. Unsupported types, mismatched runtime shapes, ambiguous fields, and types that would introduce an import cycle fall back cleanly to the shared expression evaluator. A type in the output package never needs a self-import.

## Transforms and custom grammar

For example, write this in `blade-build.toml`, then run `goblade build --config blade-build.toml`.

```toml
[[Replace]]
Find = "[[title]]"
With = "{{ title }}"
```

Replacements run in order. Runtime errors refer to the original view file, line, column and snippet, including after a replacement inserts or deletes lines. Errors in newly inserted bytes point to the original replacement site. Nested view errors retain their call stack.

Use `Conditions = ["weekend"]` for custom condition families. Use `[Directives]` or `[Regions]` to map opener names to their closing markers. An inline directive has an empty closing marker. Use `[Namespaces]` for custom tag prefixes, `[Components]` for static component-to-view dependency declarations, and tables like `[Models.account]` to map a binding to `"example.com/app/model.User"` or `"*example.com/app/model.User"`. These declarations describe the build, not runtime callback registration. Register the actual handlers on the engine as usual.

If runtime grammar differs from build-time grammar, the engine interprets that view instead. A non-nil runtime precompiler also forces interpretation by default. To use compiled output with a deterministic runtime precompiler, set `verify_transforms = true`. The engine still runs the runtime passes and chooses generated code only when both the original and final source match the embedded build. Set `Laravel = true` to apply the built-in Laravel adapter lowering at build time. Combine it with `verify_transforms = true` for an engine using the Laravel adapter's default runtime passes.

## Regeneration and CI

A build formats each `*_blade_gen.go` file and writes `goblade_blade_manifest.json` with file hashes and view fingerprints. Fingerprints include compiler schema, source bytes, transitive static dependencies, model and helper signatures, registrations, transform config, and target build settings. Cycles are finite in the fingerprint and still subject to the runtime depth limit.

Run `goblade build --check` before compiling committed output in CI. If a changed model makes old generated Go fail to compile, rerun `goblade build` with the original options. Model discovery temporarily overlays owned generated files with package stubs so stale selectors do not block regeneration. To replace or prune an existing Go file, the build requires both a manifest entry and the exact generated header on its first line. It does not change handwritten or untracked Go files.

Give the build exclusive control of its output directory. Writers hold `.goblade-build.lock` from the manifest read through publication. A second writer fails while the lock exists. `--check` is read-only and should run when no writer is active. The lock coordinates Goblade builds, not editors or other tools. If a build is killed and leaves the lock behind, remove it only after confirming no build is active, or build into a fresh output directory.

If the manifest is missing or corrupt, regenerate into a fresh `--out` directory and update your application's import. If type discovery scans the old directory or imports its registry, move the whole old directory out of the scanned module or update those imports first. Do not delete just the manifest and rebuild in place. Without it, the build cannot replace conflicting files or recognize obsolete generated files for pruning.

For a smoke test, pass `goblade.WithCompiledStats(&stats)` to a render. `CompiledViews` counts generated view entries, `FastOps` counts generated operations that took a specialized path, `FallbackOps` counts generated operations using the shared evaluator or generic operation handler, and `InterpreterFallbacks` counts fully interpreted views, including inline component templates.

## Performance and when to use codegen

Both execution paths share the same 1,110-case conformance suite, resource limits, and escaping rules. In the M9 benchmark suite (10 warm string workloads on Linux/amd64, AMD Ryzen 5 3600, Go 1.27.4, `benchstat` across 6 samples), generated code was **1.49× faster** overall (geometric mean `-32.88%` time, `-13.81%` allocations) than the cached-IR interpreter, and used **16.40% fewer allocations** than `html/template`:

| Workload | Goblade interpreter | Goblade compiled | Speedup vs. interpreter | Speedup vs. `html/template` |
| --- | ---: | ---: | ---: | ---: |
| `Includes1000` (1,000 partials) | 4.59 ms | 1.70 ms | 2.70× (`-62.9%`) | 1.74× (`-42.5%`) |
| `StructToHTML1000` (1,000 Go structs) | 2.76 ms | 1.17 ms | 2.37× (`-57.8%`) | 3.47× (`-71.2%`) |
| `PlainText` | 1.90 µs | 1.06 µs | 1.78× (`-43.9%`) | 0.21× |
| `Loop1000` (1,000 dynamic rows) | 1.56 ms | 1.12 ms | 1.39× (`-28.2%`) | 2.44× (`-59.0%`) |
| `Interpolation` | 3.67 µs | 2.77 µs | 1.33× (`-24.5%`) | ~ (`0.95×`) |
| `ComponentsNamedSlots1000` | 9.50 ms | 7.30 ms | 1.30× (`-23.2%`) | 0.54× |
| `Layout` (inheritance + stack) | 10.1 µs | 7.84 µs | 1.29× (`-22.6%`) | 0.43× |
| `CollectionPipeline1000` | 2.48 ms | 2.16 ms | 1.15× (`-12.9%`) | ~ (`0.97×`) |
| **10-workload geometric mean** | — | — | **1.49× (`-32.9%`)** | **0.89× (`-16.4%` allocs)** |

See [Performance and benchmarks](performance.md) for the full 10-workload table, fragment/region timings, and multi-engine comparison against `html/template`, `pongo2 v6`, and `Jet v6`.

**Choosing a mode:**

- Start with the **cached-IR interpreter** (`DirLoader` with reload during development, `FSLoader` with `embed.FS` in production) when you want zero codegen steps.
- Add **`goblade build`** when you want faster warm loops, partials, and layouts, self-contained generated packages that do not need `.blade.html` files at runtime, or CI drift checks via `goblade build --check`.

See [design/PERFORMANCE.md](https://github.com/bowerbird-si/goblade/blob/main/design/PERFORMANCE.md) in the repository for all 10 warm, cold, writer, fragment/region, and `pprof` tables plus exact reproduction commands.

## Next steps

- [Getting started](getting-started.md) — install Goblade, choose a loader, and inspect `*goblade.Error`.
- [Static checking](checker.md) — run `goblade check` alongside `goblade build --check` in CI.
- [Laravel for Go](laravel.md) — combine `Laravel = true` and `verify_transforms = true` with `goblade/laravel`.
- [Migration CLI](migration.md) — convert PHP Blade trees before running `goblade build`.
- [Troubleshooting](troubleshooting.md) — diagnose interpreter fallbacks, `.goblade-build.lock`, and manifest issues.
