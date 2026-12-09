# Performance and benchmarks

Goblade runs templates either on a pooled, cached-IR interpreter or through ahead-of-time Go code generation (`goblade build`). Both modes enforce identical escaping rules, resource budgets, and conformance tests.

All measurements below were recorded on Linux/amd64 (AMD Ryzen 5 3600, Go 1.27.4) using six `testing.B` samples per cell (`-benchtime=100ms -count=6`, `GOMAXPROCS=2`) and analyzed with `benchstat`. Every renderer is checked for byte-identical HTML output before timing.

## Interpreter vs. compiled Goblade vs. `html/template`

Each cell reports the median **ns/op / B/op / allocs/op** on warm string renders (`Engine` or parsed `html/template` reused across calls). A tilde (`~`) means `benchstat` found no statistically significant time difference at the 5% level.

| Workload | Goblade interpreter | Goblade compiled | `html/template` | Compiled vs. interpreter | Compiled vs. `html/template` |
| --- | ---: | ---: | ---: | ---: | ---: |
| `PlainText` | 1,898 / 1,648 / 16 | 1,065 / 1,472 / 12 | 221 / 336 / 5 | 1.78× (`-43.9%`) | 0.21× (`+381.0%`) |
| `Interpolation` | 3,667 / 2,472 / 25 | 2,767 / 2,360 / 21 | 2,635 / 712 / 23 | 1.33× (`-24.5%`) | ~ (`0.95×`) |
| `Conditionals` | 4,682 / 3,625 / 27 | 3,777 / 3,448 / 25 | 3,606 / 968 / 30 | 1.24× (`-19.3%`) | ~ (`0.95×`) |
| `Loop1000` | 1,561,670 / 672,901 / 5,666 | 1,121,988 / 672,105 / 5,660 | 2,737,473 / 569,531 / 17,752 | 1.39× (`-28.2%`) | 2.44× (`-59.0%`) |
| `Includes1000` | 4,593,473 / 1,153,907 / 15,669 | 1,704,276 / 941,745 / 9,663 | 2,965,419 / 697,550 / 19,752 | 2.70× (`-62.9%`) | 1.74× (`-42.5%`) |
| `Layout` | 10,131 / 6,259 / 65 | 7,840 / 6,017 / 60 | 3,332 / 1,560 / 31 | 1.29× (`-22.6%`) | 0.43× (`+135.3%`) |
| `Components1000` | 9,431,370 / 4,202,935 / 48,425 | 8,789,384 / 3,882,030 / 40,415 | 4,478,890 / 937,589 / 29,753 | ~ (`1.07×`) | 0.51× (`+96.2%`) |
| `ComponentsNamedSlots1000` | 9,504,784 / 4,905,621 / 39,442 | 7,296,383 / 4,808,467 / 33,431 | 3,912,190 / 1,253,289 / 30,754 | 1.30× (`-23.2%`) | 0.54× (`+86.5%`) |
| `CollectionPipeline1000` | 2,482,781 / 1,599,931 / 5,639 | 2,163,534 / 1,598,991 / 5,630 | 2,088,834 / 404,135 / 12,921 | 1.15× (`-12.9%`) | ~ (`0.97×`) |
| `StructToHTML1000` | 2,759,870 / 703,247 / 7,666 | 1,165,594 / 697,734 / 7,404 | 4,041,716 / 530,749 / 15,752 | 2.37× (`-57.8%`) | 3.47× (`-71.2%`) |

Geometric mean across all 10 warm workloads:

| Comparison | Time delta | Speedup | Allocation delta |
| --- | ---: | ---: | ---: |
| Compiled Goblade vs. interpreter | `-32.88%` | **1.49×** | `-13.81%` |
| Compiled Goblade vs. `html/template` | `+12.36%` | 0.89× | **`-16.40%`** |

Key takeaways:

- On 1,000-row loops, partials, and native Go structs (`Loop1000`, `Includes1000`, `StructToHTML1000`), compiled Goblade is **1.74×–3.47× faster** than `html/template` with **51%–68% fewer allocations**.
- On `CollectionPipeline1000` (filter 750 of 1,000 rows, stable-sort, group into 10 buckets, render), compiled Goblade matches a native Go `html/template` pipeline in wall time while allocating **56% fewer objects**.
- On tiny templates (`PlainText`, `Layout`), per-render budget setup (work, depth, output, cancellation) adds a fixed ~1 µs floor compared to `html/template`.
- Always reuse one `*goblade.Engine` across requests. Cold engine construction parses templates on demand or decodes embedded catalogs, so constructing an engine per request wastes CPU.

## Multi-engine Go comparison

An isolated benchmark module at `tools/_benchcmp/` (with its own `go.mod` so third-party template engines stay out of Goblade's dependency graph) compares Goblade against `html/template`, `pongo2/v6`, and `jet/v6` across seven shared HTML-escaping workloads. Cells are 6-sample warm-string medians (**ns/op / allocs/op**):

| Workload | Goblade interpreter | Goblade compiled | `html/template` | `pongo2 v6` | `Jet v6` |
| --- | ---: | ---: | ---: | ---: | ---: |
| `PlainText` | 1,976 / 16 | 1,002 / 12 | 241 / 5 | 464 / 7 | 241 / 4 |
| `Interpolation` | 4,021 / 25 | 2,823 / 21 | 2,837 / 23 | 2,697 / 18 | 550 / 4 |
| `Conditionals` | 5,398 / 27 | 3,701 / 25 | 3,436 / 30 | 3,128 / 20 | 945 / 5 |
| `Loop1000` | 1,631,117 / 5,666 | 1,228,981 / 5,660 | 2,578,882 / 17,752 | 1,115,984 / 12,933 | 954,187 / 4,763 |
| `Includes1000` | 3,837,361 / 15,670 | 1,548,364 / 9,663 | 2,695,578 / 19,752 | 2,727,475 / 19,935 | 1,296,550 / 9,763 |
| `Layout` | 8,746 / 65 | 7,456 / 60 | 3,469 / 31 | 3,329 / 26 | 949 / 6 |
| `StructToHTML1000` | 1,711,486 / 7,666 | 1,392,678 / 7,404 | 2,590,856 / 15,752 | 921,454 / 10,933 | 818,429 / 762 |

On 1,000-row pages, compiled Goblade outperforms `html/template` across all three workloads, beats `pongo2` by 1.76× on `Includes1000` with half the allocations, and allocates fewer objects than `pongo2` on all three 1,000-row workloads and fewer than `Jet` on `Includes1000` — while enforcing full Blade semantics and per-render DoS budgets.

## Fragment and region fast paths

When a request only needs part of a page:

- `RenderFragment` runs the page and extracts one `@fragment('name')` block (`81.9 µs` compiled vs. `104.0 µs` stdlib on a 100-row page).
- `RenderSelectedRegion` enters a pinned `@region` directly without executing the rest of the page (`3.8 µs` compiled).

## Reproducing the benchmarks

```sh
# Core 10-workload + fragment/region suite:
go test -run='^$' -bench='^BenchmarkM7$' -benchmem -benchtime=100ms -count=6 .

# Isolated multi-engine comparison:
cd tools/_benchcmp
go test -run='^$' -bench='^BenchmarkMultiEngine/' -benchmem -benchtime=100ms -count=6 .
```

See `design/PERFORMANCE.md` in the repository for full cold-start, writer-mode, and `benchstat` details.
