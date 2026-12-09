# Goblade M9 performance

Measured on Linux/amd64 with an AMD Ryzen 5 3600 and Go 1.27.4 on
2026-12-07. These are measurements of the supplied workloads on a shared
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
| PlainText | 1,897.5 / 1,648 / 16 | 1,064.5 / 1,472 / 12 | 221.3 / 336 / 5 | -43.90% / 1.78× | +381.02% / 0.21× | 0.202 |
| Interpolation | 3,666.5 / 2,472 / 25 | 2,767 / 2,360 / 21 | 2,634.5 / 712 / 23 | -24.53% / 1.33× | ~ / 0.95× | 0.845 |
| Conditionals | 4,681.5 / 3,625 / 27 | 3,776.5 / 3,448 / 25 | 3,605.5 / 968 / 30 | -19.33% / 1.24× | ~ / 0.95× | 0.958 |
| Loop1000 | 1,561,669.5 / 672,901 / 5,666 | 1,121,988 / 672,105 / 5,660 | 2,737,472.5 / 569,531 / 17,752 | -28.15% / 1.39× | -59.01% / 2.44× | 268.618 |
| Includes1000 | 4,593,472.5 / 1,153,906.5 / 15,669 | 1,704,276 / 941,744.5 / 9,663 | 2,965,418.5 / 697,550 / 19,752 | -62.90% / 2.70× | -42.53% / 1.74× | 655.615 |
| Layout | 10,131 / 6,259 / 65 | 7,839.5 / 6,017 / 60 | 3,332 / 1,560 / 31 | -22.62% / 1.29× | +135.28% / 0.43× | 1.650 |
| Components1000 | 9,431,369.5 / 4,202,935 / 48,425 | 8,789,383.5 / 3,882,029.5 / 40,415 | 4,478,890 / 937,589 / 29,753 | ~ / 1.07× | +96.24% / 0.51× | 633.943 |
| ComponentsNamedSlots1000 | 9,504,783.5 / 4,905,621 / 39,442 | 7,296,382.5 / 4,808,467 / 33,430.5 | 3,912,190 / 1,253,288.5 / 30,754 | -23.23% / 1.30× | +86.50% / 0.54× | 2,957.488 |
| CollectionPipeline1000 | 2,482,781 / 1,599,931 / 5,639 | 2,163,534 / 1,598,991 / 5,630 | 2,088,834 / 404,135 / 12,921 | -12.86% / 1.15× | ~ / 0.97× | 916.004 |
| StructToHTML1000 | 2,759,870 / 703,247 / 7,666 | 1,165,593.5 / 697,734 / 7,404 | 4,041,715.5 / 530,748.5 / 15,752 | -57.77% / 2.37× | -71.16% / 3.47× | 653.900 |

The benchstat geometric means below cover only these ten warm string
workloads. Deltas are relative to the named baseline.

| Compiled relative to | Time delta | Baseline time / compiled time | B/op delta | allocs/op delta |
| --- | ---: | ---: | ---: | ---: |
| Interpreter | -32.88% | 1.49× | -5.46% | -13.81% |
| html/template | +12.36% | 0.89× | +176.65% | -16.40% |

Compared to the M7 baseline, compiled Goblade reduced warm allocations across
the ten-workload suite from +50.12% to **-16.40% relative to `html/template`**,
and narrowed the overall time gap from +55.74% to +12.36%:

- **Loop1000**, **Includes1000**, and **StructToHTML1000** are 1.74×–3.47×
  faster than `html/template` with 51%–68% fewer allocations.
- **CollectionPipeline1000** dropped from 31,094 to 5,630 allocs/op (-81.9%)
  and reached statistical parity with the native Go `html/template` pipeline
  while using 56% fewer allocations.
- **Components1000** dropped from 113,422 to 40,415 allocs/op (-64.4%) and
  from 7.54 MB to 3.88 MB per render (-48.5%).
- **ComponentsNamedSlots1000** dropped from 72,436 to 33,430.5 allocs/op
  (-53.8%).

## Warm fragment and region

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| Fragment | 105,087.5 / 69,502 / 531 | 81,924.5 / 69,415 / 528 | 104,045.5 / 36,918 / 826 |
| Region | 4,761.5 / 4,097 / 36 | 3,798 / 3,728 / 32 | 1,639 / 464 / 14 |

## Cold string results

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| PlainText | 5,483.5 / 4,257 / 42 | 9,727.5 / 5,533.5 / 47 | 11,166.5 / 10,736 / 65 |
| Interpolation | 12,168.5 / 10,682 / 84 | 29,772 / 11,297 / 73 | 17,244.5 / 12,785 / 115 |
| Conditionals | 27,449.5 / 26,510 / 152 | 93,042 / 25,025.5 / 124 | 28,751 / 15,098 / 178 |
| Loop1000 | 1,599,449.5 / 688,805.5 / 5,763 | 1,268,343 / 689,740.5 / 5,733.5 | 2,499,966.5 / 583,792 / 17,873 |
| Includes1000 | 3,475,753 / 1,178,132 / 15,804 | 1,858,645.5 / 960,754 / 9,762 | 2,572,935.5 / 714,052 / 19,895 |
| Layout | 39,974.5 / 37,472.5 / 267 | 93,776 / 31,528.5 / 180 | 48,593.5 / 27,108 / 236 |
| Components1000 | 10,360,887 / 4,235,166 / 48,658 | 8,596,693.5 / 3,895,727.5 / 40,570 | 4,488,919 / 955,398.5 / 29,934 |
| ComponentsNamedSlots1000 | 8,571,136.5 / 4,940,115 / 39,663 | 7,687,047 / 4,844,560 / 33,600 | 4,191,361 / 1,275,079.5 / 30,962 |
| CollectionPipeline1000 | 2,520,886 / 1,628,496 / 5,839 | 2,212,139.5 / 1,626,918.5 / 5,757 | 3,710,193 / 422,686.5 / 13,096 |
| StructToHTML1000 | 1,752,788 / 715,878 / 7,764 | 1,359,367.5 / 717,716.5 / 7,479.5 | 2,745,513.5 / 545,007 / 15,873 |
| Fragment | 190,364.5 / 86,950 / 641 | 247,517 / 85,135.5 / 605 | 223,017.5 / 53,648.5 / 973 |
| Region | 33,231 / 27,571 / 174 | 77,802.5 / 26,440.5 / 149 | 17,995.5 / 14,170 / 137 |

## Warm writer results

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| PlainText | 2,116.5 / 1,648 / 16 | 1,285 / 1,472 / 12 | 108 / 128 / 2 |
| Interpolation | 3,896 / 2,472 / 25 | 2,836.5 / 2,360 / 21 | 2,486 / 536 / 20 |
| Conditionals | 5,465.5 / 3,625 / 27 | 3,465 / 3,448 / 25 | 3,090 / 632 / 26 |
| Loop1000 | 1,426,540 / 673,431.5 / 5,666 | 980,760.5 / 672,028 / 5,660 | 2,480,441.5 / 375,373.5 / 17,739 |
| Includes1000 | 3,755,383 / 1,161,178.5 / 15,670 | 1,651,564.5 / 941,671 / 9,662.5 | 2,515,144 / 503,536 / 19,739 |
| Layout | 9,133.5 / 6,259 / 65 | 7,986.5 / 6,018 / 60 | 2,958.5 / 920 / 26 |
| Components1000 | 10,543,796.5 / 4,209,520 / 48,426 | 8,790,961 / 3,861,900 / 40,413.5 | 4,390,673.5 / 745,329 / 29,740 |
| ComponentsNamedSlots1000 | 9,592,122 / 4,913,081 / 39,441 | 7,250,573.5 / 4,814,028 / 33,429.5 | 3,810,489.5 / 909,188.5 / 30,740 |
| CollectionPipeline1000 | 2,396,676 / 1,601,228 / 5,639 | 2,053,626 / 1,600,141 / 5,630 | 2,035,712 / 306,843.5 / 12,909 |
| StructToHTML1000 | 1,809,382.5 / 702,183 / 7,666 | 1,250,810 / 697,080 / 7,404 | 2,242,988 / 336,414.5 / 15,739 |
| Fragment | 90,671 / 69,487.5 / 531 | 82,365 / 69,384 / 528 | 176,203.5 / 20,537.5 / 816 |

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
| PlainText | 1,975.5 / 16 | 1,002.3 / 12 | 240.8 / 5 | 464.0 / 7 | 240.9 / 4 |
| Interpolation | 4,021.0 / 25 | 2,822.5 / 21 | 2,837.0 / 23 | 2,697.0 / 18 | 549.7 / 4 |
| Conditionals | 5,398.0 / 27 | 3,701.0 / 25 | 3,436.0 / 30 | 3,127.5 / 20 | 945.4 / 5 |
| Loop1000 | 1,631,116.5 / 5,666 | 1,228,981.0 / 5,660 | 2,578,882.0 / 17,752 | 1,115,984.0 / 12,933 | 954,187.0 / 4,763 |
| Includes1000 | 3,837,360.5 / 15,669.5 | 1,548,364.0 / 9,663 | 2,695,577.5 / 19,752 | 2,727,474.5 / 19,935 | 1,296,550.0 / 9,763 |
| Layout | 8,746.0 / 65 | 7,456.0 / 60 | 3,468.5 / 31 | 3,328.5 / 26 | 949.3 / 6 |
| StructToHTML1000 | 1,711,485.5 / 7,666 | 1,392,678.0 / 7,404 | 2,590,855.5 / 15,752 | 921,453.5 / 10,933 | 818,428.5 / 762 |

Goblade enforces per-render resource budgets (work, expansion, output, depth,
and context cancellation) on every operation, which adds a fixed ~1 µs setup
floor on tiny templates (`PlainText`, `Layout`). On 1,000-row templates,
compiled Goblade beats `html/template` across loops, includes, and structs,
beats `pongo2` on `Includes1000` (1.76× faster with half the allocations), and
uses fewer allocations than `pongo2` on all three 1,000-row workloads and fewer
than `Jet` on `Includes1000`.

## How to read the Oxblade reference

The reference column uses the WP20b **final** warm medians published with
[Oxblade v0.3.4](https://github.com/bowerbird-si/oxblade/blob/ad46dcaa2a8332fe9e7b77ad0421348d7fe59fdb/design/PERFORMANCE.md#wp20b-paired-render-measurements)
at `ad46dcaa2a8332fe9e7b77ad0421348d7fe59fdb`. It consistently uses the table
for all ten workloads, not the later guard spot checks published for just
four. Goblade's conformance fixture pin is Oxblade v0.3.6 at
`63f0c685dc8cd1e8a85809ac4cef222444691b3b`.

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
