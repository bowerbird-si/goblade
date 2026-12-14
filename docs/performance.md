# Performance and benchmarks

Compare Goblade's pooled IR interpreter and `goblade build` ahead-of-time Go code generation against `html/template`.

Both modes enforce identical escaping rules, resource budgets (including the default finite `DefaultMaxWork = 1 << 30`), and conformance tests.

All measurements below were recorded on 2026-12-14 on Linux/amd64 (AMD Ryzen 5 3600, Go 1.27.5, Goblade v0.8.1) using six `testing.B` samples per cell (`-benchtime=100ms -count=6`, `GOMAXPROCS=2`) and analyzed with `benchstat`. The core suite checks byte-identical HTML output before timing; the multi-engine suite normalizes entities and surrounding whitespace before comparison.

## Interpreter vs. compiled Goblade vs. `html/template`

Each cell reports the median **ns/op / B/op / allocs/op** on warm string renders (`Engine` or parsed `html/template` reused across calls). A tilde (`~`) means `benchstat` found no statistically significant time difference at the 5% level.

| Workload | Goblade interpreter | Goblade compiled | `html/template` | Compiled vs. interpreter | Compiled vs. `html/template` |
| --- | ---: | ---: | ---: | ---: | ---: |
| `PlainText` | 2,077 / 1,728 / 17 | 1,256 / 1,552 / 13 | 237 / 336 / 5 | 1.65× (`-39.6%`) | 0.19× (`+430.1%`) |
| `Interpolation` | 3,760 / 2,552 / 26 | 2,787 / 2,440 / 22 | 3,081 / 712 / 23 | 1.35× (`-25.9%`) | ~ (`1.11×`) |
| `Conditionals` | 4,943 / 3,705 / 28 | 3,737 / 3,528 / 26 | 3,564 / 968 / 30 | 1.32× (`-24.4%`) | ~ (`0.95×`) |
| `Loop1000` | 2,184,684 / 672,184 / 5,667 | 1,306,099 / 671,639 / 5,661 | 2,878,195 / 569,531 / 17,752 | 1.67× (`-40.2%`) | 2.20× (`-54.6%`) |
| `Includes1000` | 3,308,460 / 1,161,026 / 15,671 | 1,938,544 / 943,542 / 9,664 | 3,176,384 / 697,552 / 19,752 | 1.71× (`-41.4%`) | 1.64× (`-39.0%`) |
| `Layout` | 10,208 / 6,339 / 66 | 8,684 / 6,098 / 61 | 3,791 / 1,560 / 31 | ~ (`1.18×`) | 0.44× (`+129.1%`) |
| `Components1000` | 10,598,213 / 4,191,032 / 48,426 | 10,193,175 / 3,858,471 / 40,415 | 4,762,183 / 937,582 / 29,753 | ~ (`1.04×`) | 0.47× (`+114.0%`) |
| `ComponentsNamedSlots1000` | 9,537,898 / 4,913,721 / 39,443 | 7,774,945 / 4,816,540 / 33,431 | 4,344,294 / 1,253,290 / 30,754 | 1.23× (`-18.5%`) | 0.56× (`+79.0%`) |
| `CollectionPipeline1000` | 2,541,070 / 1,600,769 / 5,640 | 2,192,754 / 1,599,700 / 5,631 | 2,068,601 / 404,138 / 12,921 | 1.16× (`-13.7%`) | ~ (`0.94×`) |
| `StructToHTML1000` | 2,376,089 / 701,467 / 7,667 | 1,396,449 / 697,160 / 7,405 | 2,342,985 / 530,747 / 15,752 | 1.70× (`-41.2%`) | 1.68× (`-40.4%`) |

Geometric mean across all 10 warm workloads:

| Comparison | Time delta | Speedup | Allocation delta |
| --- | ---: | ---: | ---: |
| Compiled Goblade vs. interpreter | `-27.50%` | **1.38×** | `-13.54%` |
| Compiled Goblade vs. `html/template` | `+22.68%` | 0.82× | **`-14.86%`** |

Key takeaways:

- On 1,000-row loops, partials, and native Go structs (`Loop1000`, `Includes1000`, `StructToHTML1000`), compiled Goblade is **1.64×–2.20× faster** than `html/template` with **51%–68% fewer allocations**.
- On `CollectionPipeline1000` (filter 750 of 1,000 rows, stable-sort, group into 10 buckets, render), compiled Goblade matches a native Go `html/template` pipeline in wall time (`~`, no statistically significant difference) while allocating **56% fewer objects**.
- On tiny templates (`PlainText`, `Layout`), per-render setup (including default resource budgets and cancellation checks) keeps Goblade slower than `html/template`.
- Always reuse one `*goblade.Engine` across requests. Cold engine construction parses templates on demand or decodes embedded catalogs, so constructing an engine per request wastes CPU.

## Multi-engine Go comparison

An isolated benchmark module at `tools/_benchcmp/` (with its own `go.mod` so third-party template engines stay out of Goblade's dependency graph) compares Goblade against `html/template`, `pongo2/v6`, and `jet/v6` across seven shared HTML-escaping workloads. Cells are 6-sample warm-string medians (**ns/op / allocs/op**):

| Workload | Goblade interpreter | Goblade compiled | `html/template` | `pongo2 v6` | `Jet v6` |
| --- | ---: | ---: | ---: | ---: | ---: |
| `PlainText` | 2,322 / 17 | 1,299 / 13 | 256 / 5 | 417 / 7 | 230 / 4 |
| `Interpolation` | 3,934 / 26 | 2,862 / 22 | 2,682 / 23 | 2,645 / 18 | 566 / 4 |
| `Conditionals` | 5,383 / 28 | 4,059 / 26 | 3,397 / 30 | 2,969 / 20 | 914 / 5 |
| `Loop1000` | 1,600,246 / 5,667 | 1,137,895 / 5,661 | 2,448,529 / 17,752 | 1,009,916 / 12,933 | 952,368 / 4,763 |
| `Includes1000` | 3,497,107 / 15,670 | 1,810,146 / 9,664 | 2,684,741 / 19,752 | 3,202,176 / 19,935 | 1,305,128 / 9,763 |
| `Layout` | 10,724 / 66 | 7,789 / 61 | 3,795 / 31 | 3,295 / 26 | 1,036 / 6 |
| `StructToHTML1000` | 1,831,113 / 7,667 | 1,365,147 / 7,405 | 2,356,681 / 15,752 | 1,028,378 / 10,933 | 738,272 / 762 |

On 1,000-row pages, compiled Goblade outperforms `html/template` across all three workloads, beats `pongo2` by 1.77× on `Includes1000` with half the allocations, and allocates fewer objects than `pongo2` on all three 1,000-row workloads and fewer than `Jet` on `Includes1000` — while enforcing full Blade semantics and per-render DoS budgets.

## Fragment and region fast paths

When a request only needs part of a page:

- `RenderFragment` runs the page and extracts one `@fragment('name')` block (`92.6 µs` compiled vs. `110.5 µs` stdlib on a 100-row page).
- `RenderSelectedRegion` enters a pinned region directly without executing the rest of the page (`5.7 µs` compiled on the measured `@island` fixture with explicit `@finish()` early completion).

## Reproducing the benchmarks

```sh
# Core 10-workload + fragment/region suite:
go test -run='^$' -bench='^BenchmarkM7$' -benchmem -benchtime=100ms -count=6 .

# Isolated multi-engine comparison:
cd tools/_benchcmp
go test -run='^$' -bench='^BenchmarkMultiEngine/' -benchmem -benchtime=100ms -count=6 .
```

See `design/PERFORMANCE.md` in the repository for full cold-start, writer-mode, and `benchstat` details.
