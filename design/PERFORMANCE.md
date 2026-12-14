# Goblade performance

Measured on Linux/amd64 with an AMD Ryzen 5 3600 and Go 1.27.5 against
Goblade v0.8.1 (with finite `DefaultMaxWork = 1 << 30` enabled by default) on
2026-12-14. These are measurements of the supplied workloads on a shared
machine, not release gates.

## What changed since M7

M9 focused on runtime allocation and dispatch overhead across both the
interpreter and compiled execution modes while preserving every budget,
escaping, and conformance invariant:

- **Lexical scopes and depth tracking:** Added an inline 4-slot local binding
  array on `eval.Scope` (avoiding map allocations on loop and component scopes)
  and switched hot render/eval depth frames from closure-returning `EnterDepth`
  to zero-allocation `PushDepth`/`PopDepth`.
- **Anonymous components, slots, and attributes:** Skipped constructing unused
  `ComponentContext` / SHA-256 site hashes / `snapshotData` clones on anonymous
  components, fast-pathed empty slot bodies and lazy named-slot maps, replaced
  small attribute/prop maps with stack-buffered linear scans (`<= 8` entries),
  added zero-allocation lowercase `propKebab`, added stack-buffered
  `value.IterInto`, and hoisted generated `StaticComponent` candidate slices.
- **Escaping and output:** Removed the per-call method-value closure in
  `value.EchoText`, added clean-ASCII fast returns to `encode.Escape` and
  `encode.EscapeAttribute`, avoided double attribute escape scans on clean
  ASCII in `renderAttributes`, and stack-initialized `render.Output` in
  `runView` and `body`.
- **Collections, maps, and constants:** Switched dense integer-indexed
  `collections.Collection` lists to omit the key hash map until a
  non-sequential key arrives, passed `key` by value into `selector` and
  1-/2-parameter `Invoke1`/`Invoke2` collection callbacks (avoiding `int64`
  and slice boxing), fast-pathed `map[string]any`/`map[string]string` lookups
  in `value.GetAttr`/`GetIndexWith` with zero-cost `boxedAny` tracking, avoided
  `reflect.New` when materializing primitive untyped constants in `eval.fit`,
  and reused `*CompiledRuntime` across `ForeachOp` iterations.

## What was measured

[The suite](../bench_test.go) uses the same Blade sources for the interpreter
and [the catalog emitted by `goblade build`](../internal/benchviews). It checks
byte equality against `html/template` before timing, including the writer
variants. The checks use `WithCompiledStats` to require both a generated view
entry and fast operations. The struct case also checks that only the iterable
expression uses the shared evaluator, with no view or field-access fallback.
The timed calls do not collect stats.

- **Warm string** reuses the Goblade engine or parsed stdlib template after a
  successful render. It includes the returned string. The warm interpreter
  still checks loader revisions and the compile cache.
- **Warm writer** reuses a reset destination buffer. Goblade's `RenderTo`
  buffers the render before handing it to the writer. `html/template` writes
  into the supplied buffer during execution.
- **Cold string** includes fresh engine or template construction and first
  render. The interpreter compiles on demand from an existing memory loader.
  The compiled engine registers only the scenario's views and decodes and
  prepares their embedded programs during construction. It does not rerun
  `goblade build` inside the timer. The stdlib path parses and first executes
  a fresh template, including its initial contextual escape analysis.
- Input data, loader construction, and the compiled catalog entries are
  prepared outside all timers. Loop, include, and component cases use
  1,000 dynamic rows. **StructToHTML1000** passes 1,000 native Go structs to
  each renderer without JSON conversion. Generated code asserts the row
  type and uses direct Go field access. It still uses shared iteration,
  scoping, budget checks, and field descriptor accounting.
- **Includes1000** calls a named partial for each row. **Layout** uses
  inheritance, sections, and an asset stack. **Components1000** merges
  default and passed classes with `AttributeBag`. **ComponentsNamedSlots1000**
  captures both a named heading and a default slot. The stdlib equivalents
  compose known attributes directly and use named templates for partials,
  layout blocks, and slot content. They do not model Blade's dynamic
  component or layout semantics.
- **CollectionPipeline1000** filters 750 of 1,000 rows, stable-sorts by rank,
  groups into 10 groups, and renders the rows. A native Go function called
  during `html/template` execution does the same filter, sort, and grouping.
  Its output is not precomputed.
- **Fragment** runs the original 100-row page but returns just the heading.
  The stdlib renders the full page and truncates its buffer. **Region**
  independently enters a pinned region and completes before the 100-row
  table. The stdlib executes just the named heading. Cold region timing also
  includes pinning the Goblade region. Goblade has no selected-region writer
  API, so no writer result is reported for that case.

## Reproduce

From the repository root, `go generate .` regenerates the catalog. Check it
without writing files with the same build arguments and `--check`.

```sh
GOMAXPROCS=4 nice -n 10 go generate .
GOMAXPROCS=4 nice -n 10 go run ./cmd/goblade build --views internal/benchviews/views \
  --out internal/benchviews --config internal/benchviews/build.toml --check

results=.build/m9
mkdir -p "$results"
GOMAXPROCS=2 nice -n 10 go test -run='^$' -bench='^BenchmarkM7$' \
  -benchmem -benchtime=100ms -count=6 . > "$results/bench.txt"

for engine in GobladeInterpreter GobladeCompiled Stdlib; do
  awk -v engine="$engine" '
    /^goos:|^goarch:|^pkg:|^cpu:/ { print; next }
    /^BenchmarkM7\// && $1 ~ ("/" engine "-2$") {
      sub("/" engine "-2$", "-2", $1)
      print
    }
  ' "$results/bench.txt" > "$results/$engine.txt"
done

tool=golang.org/x/perf/cmd/benchstat@v0.0.0-20261117185222-4febdb082b2c
filter='.fullname:/^M7\/[^/]+\/WarmString-2$/ AND -.fullname:/^M7\/(Fragment|Region)\//'
for base in GobladeInterpreter Stdlib; do
  GOMAXPROCS=2 nice -n 10 go run "$tool" -filter "$filter" \
    "$results/$base.txt" "$results/GobladeCompiled.txt"
done
```

The timed run used six samples per cell, a 100 ms benchmark target, and
`GOMAXPROCS=2` at nice level 10. Cases run sequentially in benchmark order, not
in randomized pairs.

## Warm string results

Each renderer's cell is the median **ns/op / B/op / allocs/op**. Time
columns show the benchstat delta from the named baseline to compiled and
the baseline time divided by compiled time. A ratio above 1 favors compiled.
A tilde means benchstat did not detect a time difference at its default
5% significance level. Those ratios are descriptive only. Oxblade's column
is in **µs/render** and is not part of benchstat.

| Workload | Goblade interpreter | Goblade compiled | html/template | Time vs interpreter | Time vs html/template | Oxblade (µs) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| PlainText | 2,077 / 1,728 / 17 | 1,255.5 / 1,552 / 13 | 236.8 / 336 / 5 | -39.55% / 1.65× | +430.08% / 0.19× | 0.202 |
| Interpolation | 3,760 / 2,552 / 26 | 2,787 / 2,440 / 22 | 3,081 / 712 / 23 | -25.88% / 1.35× | ~ / 1.11× | 0.845 |
| Conditionals | 4,943 / 3,705 / 28 | 3,737 / 3,528 / 26 | 3,563.5 / 968 / 30 | -24.40% / 1.32× | ~ / 0.95× | 0.958 |
| Loop1000 | 2,184,683.5 / 672,184 / 5,667 | 1,306,099 / 671,638.5 / 5,661 | 2,878,195 / 569,530.5 / 17,752 | -40.22% / 1.67× | -54.62% / 2.20× | 268.618 |
| Includes1000 | 3,308,460 / 1,161,026 / 15,671 | 1,938,543.5 / 943,542 / 9,664 | 3,176,384 / 697,551.5 / 19,752 | -41.41% / 1.71× | -38.97% / 1.64× | 655.615 |
| Layout | 10,208 / 6,339 / 66 | 8,683.5 / 6,097.5 / 61 | 3,790.5 / 1,560 / 31 | ~ / 1.18× | +129.09% / 0.44× | 1.650 |
| Components1000 | 10,598,212.5 / 4,191,031.5 / 48,426 | 10,193,175 / 3,858,470.5 / 40,414.5 | 4,762,182.5 / 937,582 / 29,753 | ~ / 1.04× | +114.04% / 0.47× | 633.943 |
| ComponentsNamedSlots1000 | 9,537,897.5 / 4,913,720.5 / 39,443 | 7,774,945 / 4,816,539.5 / 33,431 | 4,344,293.5 / 1,253,289.5 / 30,754 | -18.48% / 1.23× | +78.97% / 0.56× | 2,957.488 |
| CollectionPipeline1000 | 2,541,069.5 / 1,600,769 / 5,640 | 2,192,753.5 / 1,599,700 / 5,631 | 2,068,601 / 404,138 / 12,921 | -13.71% / 1.16× | ~ / 0.94× | 916.004 |
| StructToHTML1000 | 2,376,089 / 701,467 / 7,667 | 1,396,449 / 697,159.5 / 7,405 | 2,342,984.5 / 530,747 / 15,752 | -41.23% / 1.70× | -40.40% / 1.68× | 653.900 |

The benchstat geometric means below cover only these ten warm string
workloads. Deltas are relative to the named baseline.

| Compiled relative to | Time delta | Baseline time / compiled time | B/op delta | allocs/op delta |
| --- | ---: | ---: | ---: | ---: |
| Interpreter | -27.50% | 1.38× | -5.43% | -13.54% |
| html/template | +22.68% | 0.82× | +179.96% | -14.86% |

Compared to the M7 baseline, compiled Goblade reduced warm allocations across
the ten-workload suite from +50.12% to **-14.86% relative to `html/template`**
(including the +1 allocation / +80 B per render for v0.7.0's default finite
`DefaultMaxWork` budget), and narrowed the overall time gap from +55.74% to
+22.68%:

- **Loop1000**, **Includes1000**, and **StructToHTML1000** are 1.64×–2.20×
  faster than `html/template` with 51%–68% fewer allocations.
- **CollectionPipeline1000** dropped from 31,094 to 5,631 allocs/op (-81.9%)
  and reached statistical parity with the native Go `html/template` pipeline
  while using 56% fewer allocations.
- **Components1000** dropped from 113,422 to 40,414.5 allocs/op (-64.4%) and
  from 7.54 MB to 3.86 MB per render (-48.8%).
- **ComponentsNamedSlots1000** dropped from 72,436 to 33,431 allocs/op
  (-53.8%).

## Warm fragment and region

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| Fragment | 107,108.5 / 69,639.5 / 532 | 92,598.5 / 69,462 / 529 | 110,487 / 36,917 / 826 |
| Region | 5,530 / 4,193 / 37 | 5,690 / 3,824 / 33 | 1,465.5 / 464 / 14 |

## Cold string results

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| PlainText | 6,053.5 / 4,433 / 43 | 12,336 / 5,710 / 48 | 10,972.5 / 10,736 / 65 |
| Interpolation | 11,595 / 11,211 / 85 | 31,582.5 / 11,825 / 74 | 16,216 / 12,785 / 115 |
| Conditionals | 28,428.5 / 27,422.5 / 153 | 80,048 / 25,935.5 / 125 | 27,604 / 15,098 / 178 |
| Loop1000 | 1,633,599 / 690,867 / 5,764 | 1,359,248.5 / 691,774.5 / 5,734.5 | 2,791,208.5 / 583,787.5 / 17,873 |
| Includes1000 | 3,656,737.5 / 1,174,915.5 / 15,805 | 1,965,011 / 962,882.5 / 9,763.5 | 2,736,005 / 714,048 / 19,895 |
| Layout | 45,787.5 / 38,192 / 268 | 100,220 / 32,216 / 181 | 50,249.5 / 27,108 / 236 |
| Components1000 | 11,341,521 / 4,226,378.5 / 48,660 | 8,771,847.5 / 3,906,985 / 40,571.5 | 4,603,941 / 955,400.5 / 29,934 |
| ComponentsNamedSlots1000 | 9,425,472 / 4,949,364 / 39,663.5 | 7,789,080.5 / 4,853,912 / 33,602 | 4,086,331.5 / 1,275,074.5 / 30,962 |
| CollectionPipeline1000 | 2,821,043.5 / 1,629,605.5 / 5,840 | 2,504,282.5 / 1,627,847.5 / 5,759 | 2,177,892 / 422,688.5 / 13,096 |
| StructToHTML1000 | 1,878,311.5 / 716,526.5 / 7,764.5 | 1,386,296.5 / 717,049 / 7,480.5 | 2,497,800 / 545,003.5 / 15,873 |
| Fragment | 136,759 / 87,338.5 / 642 | 147,114.5 / 85,602 / 606 | 163,989.5 / 53,649 / 973 |
| Region | 32,197.5 / 28,243 / 176 | 77,911.5 / 27,115 / 151 | 20,949 / 14,169 / 137 |

## Warm writer results

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| PlainText | 2,161 / 1,728 / 17 | 1,200.5 / 1,552 / 13 | 113.2 / 128 / 2 |
| Interpolation | 4,119.5 / 2,552 / 26 | 2,618 / 2,440 / 22 | 2,427 / 536 / 20 |
| Conditionals | 6,141 / 3,705 / 28 | 4,246.5 / 3,528 / 26 | 3,128 / 632 / 26 |
| Loop1000 | 1,624,289.5 / 673,004.5 / 5,667 | 1,142,825 / 671,754 / 5,661 | 2,341,450.5 / 375,369.5 / 17,739 |
| Includes1000 | 3,553,880.5 / 1,158,930.5 / 15,670 | 1,752,982.5 / 938,669 / 9,663.5 | 2,591,373 / 503,629.5 / 19,739 |
| Layout | 9,605.5 / 6,339 / 66 | 7,445 / 6,097.5 / 61 | 3,142.5 / 920 / 26 |
| Components1000 | 10,852,411 / 4,185,907 / 48,424 | 10,114,407 / 3,867,568.5 / 40,414.5 | 4,981,622.5 / 745,487 / 29,740 |
| ComponentsNamedSlots1000 | 9,791,427.5 / 4,921,045.5 / 39,441 | 7,411,825.5 / 4,822,456.5 / 33,431 | 3,977,585 / 909,047 / 30,740 |
| CollectionPipeline1000 | 2,771,671.5 / 1,601,508 / 5,640 | 2,355,331 / 1,599,184.5 / 5,631 | 2,063,975.5 / 306,892.5 / 12,909 |
| StructToHTML1000 | 1,844,475 / 700,637 / 7,667 | 1,293,475 / 698,470 / 7,405 | 2,272,160 / 336,646 / 15,739 |
| Fragment | 100,198.5 / 69,602 / 532 | 96,111 / 69,429 / 529 | 123,989.5 / 20,531 / 816 |

## Multi-engine Go comparison

An isolated benchmark module at [`tools/_benchcmp/`](../tools/_benchcmp) compares
Goblade (interpreter and compiled) against `html/template`,
`github.com/flosch/pongo2/v6` (`v6.0.0`), and `github.com/CloudyKit/jet/v6`
(`v6.3.1`) on the seven shared HTML-escaping workloads. Keeping the third-party
engines in their own `go.mod` leaves Goblade's root dependency graph untouched.
Every engine is checked for normalized HTML output equality before timing.

```sh
cd tools/_benchcmp
GOMAXPROCS=2 nice -n 10 go test -run='^$' -bench='^BenchmarkMultiEngine/' \
  -benchmem -benchtime=100ms -count=6 .
```

Cells are 6-sample warm-string medians (**ns/op / allocs/op**):

| Workload | Goblade interpreter | Goblade compiled | html/template | pongo2 v6 | Jet v6 |
| --- | ---: | ---: | ---: | ---: | ---: |
| PlainText | 2,321.5 / 17 | 1,299.0 / 13 | 256.3 / 5 | 417.2 / 7 | 230.4 / 4 |
| Interpolation | 3,933.5 / 26 | 2,862.0 / 22 | 2,682.0 / 23 | 2,645.0 / 18 | 565.5 / 4 |
| Conditionals | 5,383.0 / 28 | 4,059.0 / 26 | 3,396.5 / 30 | 2,969.0 / 20 | 913.9 / 5 |
| Loop1000 | 1,600,245.5 / 5,667 | 1,137,895.0 / 5,661 | 2,448,528.5 / 17,752 | 1,009,916.0 / 12,933 | 952,367.5 / 4,763 |
| Includes1000 | 3,497,106.5 / 15,670 | 1,810,146.0 / 9,664 | 2,684,741.0 / 19,752 | 3,202,175.5 / 19,935 | 1,305,127.5 / 9,763 |
| Layout | 10,724.0 / 66 | 7,788.5 / 61 | 3,794.5 / 31 | 3,294.5 / 26 | 1,036.0 / 6 |
| StructToHTML1000 | 1,831,113.0 / 7,667 | 1,365,146.5 / 7,405 | 2,356,681.0 / 15,752 | 1,028,377.5 / 10,933 | 738,272.0 / 762 |

Goblade enforces per-render resource budgets (default finite `DefaultMaxWork`,
expansion, output, depth, and context cancellation) on every operation, which
adds a fixed ~1 µs setup floor on tiny templates (`PlainText`, `Layout`). On
1,000-row templates, compiled Goblade beats `html/template` across loops,
includes, and structs, beats `pongo2` on `Includes1000` (1.77× faster with half
the allocations), and uses fewer allocations than `pongo2` on all three
1,000-row workloads and fewer than `Jet` on `Includes1000`.

## How to read the Oxblade reference

The reference column uses the WP20b **final** warm medians published with
[Oxblade v0.3.4](https://github.com/bowerbird-si/oxblade/blob/ad46dcaa2a8332fe9e7b77ad0421348d7fe59fdb/design/PERFORMANCE.md#wp20b-paired-render-measurements)
at `ad46dcaa2a8332fe9e7b77ad0421348d7fe59fdb`. It consistently uses the table
for all ten workloads, not the later guard spot checks published for just
four. Goblade's conformance fixture pin is Oxblade v0.5.1 at
`a415f2af624fd31c5b90bd683b0bbecad69c29b9`.

Oxblade used Rust 1.100.0 and three Criterion invocations with 20 samples
each. Its numbers are medians of the three median estimates. Goblade used
six Go `testing.B` samples and `benchstat` medians. The sources model the
same workloads, but not identical cross-language HTML or input values.
For example, the Go loop renders table rows, the Go layout includes an
asset stack, and the Go anonymous component also merges an attribute bag.
Oxblade's struct case explicitly pays for Rust struct to JSON conversion.
Goblade's starts with an existing Go struct slice. The timed runs are
historical comparisons from separate runs with different load, not a paired
speed test or an allocation comparison.
