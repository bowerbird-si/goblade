# Goblade M7 performance

Measured on Linux/amd64 with an AMD Ryzen 5 3600 and Go 1.27.4 on
2026-12-06. These are measurements of the supplied workloads on a shared
machine, not release gates.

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

results=.build/m7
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
  GOMAXPROCS=2 nice -n 10 go run "$tool" -format csv \
    "$results/$base.txt" "$results/GobladeCompiled.txt" > "$results/benchstat-$base.csv"
done
```

The timed run used six samples per cell, a 100 ms benchmark target, and
`GOMAXPROCS=2` at nice level 10. The kit's `bench` subcommand requires a
package-specific `[bench]` configuration, which Goblade does not have.
The commands above use Go's benchmark runner directly.

The measured one-, five-, and fifteen-minute loads at the start were
11.52, 18.02, and 51.31. Cases run sequentially in benchmark order, not
in randomized pairs. One example of run-to-run noise is the compiled
component workload, whose six warm samples ranged from 22.61 to 52.43 ms.
Its lower cold median does not show that reconstructing the engine makes
it faster.

## Warm string results

Each renderer's cell is the median **ns/op / B/op / allocs/op**. Time
columns show the benchstat delta from the named baseline to compiled and
the baseline time divided by compiled time. A ratio above 1 favors compiled.
A tilde means benchstat did not detect a time difference at its default
5% significance level. Those ratios are descriptive only. Oxblade's column
is in **µs/render** and is not part of benchstat.

| Workload | Goblade interpreter | Goblade compiled | html/template | Time vs interpreter | Time vs html/template | Oxblade (µs) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| PlainText | 2,505 / 1,433 / 19 | 1,374 / 1,257 / 15 | 267.2 / 336 / 5 | -45.15% / 1.82× | +414.22% / 0.19× | 0.202 |
| Interpolation | 4,036 / 1,953 / 28 | 2,673 / 1,841 / 24 | 2,647 / 712 / 23 | -33.77% / 1.51× | ~ / 0.99× | 0.845 |
| Conditionals | 5,025 / 2,497 / 30 | 3,812.5 / 2,321 / 28 | 3,579 / 968 / 30 | -24.13% / 1.32× | ~ / 0.94× | 0.958 |
| Loop1000 | 2,495,704 / 753,620 / 12,670 | 1,354,934 / 799,803 / 9,663 | 2,475,290 / 569,526 / 17,752 | -45.71% / 1.84× | -45.26% / 1.83× | 268.618 |
| Includes1000 | 4,634,169 / 1,392,242 / 26,674 | 2,187,513 / 1,212,090 / 16,667 | 2,986,746 / 697,552 / 19,752 | -52.80% / 2.12× | -26.76% / 1.37× | 655.615 |
| Layout | 16,614 / 5,076 / 78 | 10,823.5 / 4,835 / 73 | 5,097.5 / 1,560 / 31 | -34.85% / 1.53× | +112.33% / 0.47× | 1.650 |
| Components1000 | 27,868,191 / 7,742,115 / 120,438 | 32,500,554 / 7,539,428 / 113,422 | 7,154,114 / 937,596 / 29,753 | ~ / 0.86× | +354.29% / 0.22× | 633.943 |
| ComponentsNamedSlots1000 | 16,479,830 / 5,408,922 / 81,448 | 13,025,548 / 5,359,722 / 72,436 | 4,995,942 / 1,253,288 / 30,754 | -20.96% / 1.27× | +160.72% / 0.38× | 2,957.488 |
| CollectionPipeline1000 | 5,843,434 / 2,210,252 / 33,343.5 | 6,827,856 / 2,246,084 / 31,094 | 2,924,890 / 404,140 / 12,921 | ~ / 0.86× | +133.44% / 0.43× | 916.004 |
| StructToHTML1000 | 2,378,320 / 717,598 / 10,669 | 2,167,431 / 921,978 / 13,407 | 3,360,605 / 530,747 / 15,752 | ~ / 1.10× | -35.50% / 1.55× | 653.900 |

The benchstat geometric means below cover only these ten warm string
workloads. Deltas are relative to the named baseline.

| Compiled relative to | Time delta | Baseline time / compiled time | B/op delta | allocs/op delta |
| --- | ---: | ---: | ---: | ---: |
| Interpreter | -26.64% | 1.36× | -1.59% | -12.06% |
| html/template | +55.74% | 0.64× | +199.59% | +50.12% |

Compilation was faster than interpretation in seven warm workloads.
Benchstat did not detect a time difference for anonymous components,
the collection pipeline, or the typed struct. The compiled loop and
typed struct allocated more bytes than their interpreter equivalents
(+6.13% and +28.48%), even though the loop made fewer allocations.

Against `html/template`, compiled Goblade was faster in the loop, includes,
and typed struct cases. The stdlib was faster in plain text, layout,
both component workloads, and the collection pipeline. Interpolation and
conditionals had no detected time difference.

## Warm fragment and region

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| Fragment | 138,022 / 70,329.5 / 835 | 126,936 / 81,356.5 / 932 | 126,650 / 36,917.5 / 826 |
| Region | 5,879 / 3,045 / 45 | 4,421.5 / 2,676 / 41 | 1,862.5 / 464 / 14 |

## Cold string results

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| PlainText | 5,799 / 4,017 / 45 | 10,157.5 / 5,292.5 / 50 | 12,755 / 10,736 / 65 |
| Interpolation | 11,775.5 / 10,138 / 87 | 32,496.5 / 10,755.5 / 76 | 20,408 / 12,785 / 115 |
| Conditionals | 24,787 / 25,359 / 155 | 82,110.5 / 23,874.5 / 127 | 27,350 / 15,098 / 178 |
| Loop1000 | 2,334,342 / 769,597 / 12,767 | 1,532,586 / 817,550 / 9,739 | 2,694,702 / 583,794 / 17,873 |
| Includes1000 | 4,601,816 / 1,411,669 / 26,808 | 3,018,450 / 1,228,814 / 16,766 | 4,131,517 / 714,053 / 19,895.5 |
| Layout | 71,120.5 / 36,272.5 / 280 | 163,820 / 30,315 / 193 | 69,877 / 27,108 / 236 |
| Components1000 | 24,831,140 / 7,783,746 / 120,673 | 17,129,025 / 7,595,452 / 113,583 | 6,500,459 / 955,409 / 29,934 |
| ComponentsNamedSlots1000 | 18,789,916 / 5,443,346 / 81,669.5 | 14,802,418 / 5,395,866 / 72,606.5 | 5,253,392 / 1,275,081 / 30,962 |
| CollectionPipeline1000 | 5,263,270 / 2,236,330 / 33,543 | 5,178,070 / 2,273,144 / 31,223 | 2,451,662 / 422,686 / 13,096 |
| StructToHTML1000 | 2,490,438 / 730,473 / 10,766 | 1,959,133 / 938,735 / 13,486 | 2,788,346 / 545,006 / 15,873 |
| Fragment | 176,938 / 87,703.5 / 945 | 232,680 / 97,139.5 / 1,009 | 175,560 / 53,648.5 / 973 |
| Region | 50,674 / 26,491 / 183 | 98,579.5 / 25,365 / 158 | 25,863.5 / 14,170 / 137 |

## Warm writer results

Cells are median **ns/op / B/op / allocs/op**.

| Workload | Goblade interpreter | Goblade compiled | html/template |
| --- | ---: | ---: | ---: |
| PlainText | 2,217.5 / 1,433 / 19 | 1,241 / 1,257 / 15 | 106.95 / 128 / 2 |
| Interpolation | 3,892.5 / 1,953 / 28 | 2,729.5 / 1,841 / 24 | 2,548.5 / 536 / 20 |
| Conditionals | 5,493.5 / 2,497 / 30 | 3,817.5 / 2,321 / 28 | 3,076 / 632 / 26 |
| Loop1000 | 2,212,998 / 754,008 / 12,670 | 1,431,672 / 799,058 / 9,663 | 2,349,920 / 375,552 / 17,739 |
| Includes1000 | 4,295,429 / 1,394,888 / 26,673.5 | 2,253,478 / 1,211,296 / 16,667 | 2,744,539 / 503,830 / 19,739 |
| Layout | 14,494 / 5,076 / 78 | 12,126.5 / 4,835 / 73 | 4,983 / 920 / 26 |
| Components1000 | 30,091,815 / 7,747,758 / 120,438 | 23,825,601 / 7,551,623 / 113,424 | 5,502,572 / 746,930 / 29,740 |
| ComponentsNamedSlots1000 | 16,016,002 / 5,420,198 / 81,448 | 11,741,148 / 5,364,790 / 72,435.5 | 4,404,242 / 909,726 / 30,740 |
| CollectionPipeline1000 | 6,103,991 / 2,211,850 / 33,343.5 | 4,729,940 / 2,248,646 / 31,094 | 2,326,372 / 306,901 / 12,909 |
| StructToHTML1000 | 2,966,766 / 718,374 / 10,669 | 1,856,486 / 922,456 / 13,407.5 | 2,769,445 / 336,889 / 15,739 |
| Fragment | 139,153 / 70,327.5 / 835 | 140,458 / 81,397.5 / 932 | 116,514 / 20,531 / 816 |

## How to read the Oxblade reference

The reference column uses the WP20b **final** warm medians published with
[Oxblade v0.3.4](https://github.com/bowerbird-si/oxblade/blob/ad46dcaa2a8332fe9e7b77ad0421348d7fe59fdb/design/PERFORMANCE.md#wp20b-paired-render-measurements)
at `ad46dcaa2a8332fe9e7b77ad0421348d7fe59fdb`. It consistently uses the table
for all ten workloads, not the later guard spot checks published for just
four. Goblade's conformance fixture pin is a separate reference, Oxblade
v0.3.3 at `9a1c18519b398754409f199de63856d7021b5cef`.

Oxblade used Rust 1.100.0 and three Criterion invocations with 20 samples
each. Its numbers are medians of the three median estimates. Goblade used
six Go `testing.B` samples and `benchstat` medians. The sources model the
same workloads, but not identical cross-language HTML or input values.
For example, the Go loop renders table rows, the Go layout includes an
asset stack, and the Go anonymous component also merges an attribute bag.
Oxblade's struct case explicitly pays for Rust struct to JSON conversion.
Goblade's starts with an existing Go struct slice. The timed runs are
historical comparisons from separate runs with different load, not a paired
speed test or an allocation comparison. Oxblade's reference median was
lower than both Go Blade medians in all ten scenarios.

## Profiles

CPU percentages below are cumulative sampled shares, so nested functions
can overlap. Allocation percentages are flat shares of sampled allocated
bytes (`alloc_space`), not live heap. Each profile is a separate warm
string run of one engine and workload. The CPU profiles retained 2.77–3.08
seconds of aggregate CPU samples across the process.

| Workload | Interpreter CPU | Compiled CPU | Interpreter allocated bytes | Compiled allocated bytes |
| --- | --- | --- | --- | --- |
| Interpolation | `prepareRender` 14.80%, `escapeTo` 11.91% | `EchoOp` 24.83%, `prepareRender` 18.12%, `escapeTo` 11.41% | Map snapshot 17.48%, `NewScope` 16.08%, session 9.66% | Map snapshot 18.29%, `NewScope` 15.81%, session 11.76% |
| Loop1000 | `selectExpr` 27.21%, `escapeTo` 14.13% | `EchoOp` 48.65%, `escapeTo` 18.92% | `Scope.Bind` 41.45%, `Scope.Child` 14.59%, `value.Iter` 13.63% | `Scope.Bind` 39.64%, `Scope.Child` 14.32%, `runGenerated` 14.15%, `value.Iter` 13.22% |
| Components1000 | `renderComponentCandidates` 78.50%, `Scope.object` 9.22% | `renderComponentCandidates` 73.75%, `Scope.object` 13.29% | Component dispatch 12.73%, `Scope.object` 11.12%, attribute map writes 9.00% | Component dispatch 13.44%, `Scope.object` 12.28%, attribute map writes 10.44% |
| StructToHTML1000 | `selectExpr` 24.75%, `escapeTo` 12.37% | `EchoOp` 44.48%, `escapeTo` 12.99%, `value.Iter` 5.84% | `Scope.Bind` 43.40%, `Scope.Child` 16.50%, `value.Iter` 14.59% | `Scope.Bind` 35.46%, `runGenerated` 11.81%, `value.Iter` 11.21%, `reflect.unsafe_New` 10.12% |

Generated selectors avoid reflective field lookup, but the typed case is
not reflection-free end to end. The shared slice iterator still boxes
elements, and descriptor accounting uses the field's type. The short
workloads still set up a session, scope, and budget for each render.
Static component dispatch does not remove prop evaluation, slot scopes,
or attribute-bag merge and escaping. The allocator and GC also show
up in CPU samples.

No runtime hot path was changed in this benchmark pass. The leading
allocation sites are shared scope and iterator machinery, plus generated
block dispatch. Removing those costs would require proving equivalence
for dynamic bindings and callbacks. The escape path still checks the
expanded size and charges the existing work and output budgets before
materializing escaped text. A direct-to-buffer alternative would need
to preserve that ordering and diagnostics.

```sh
results=.build/m7
mkdir -p "$results"
GOMAXPROCS=4 nice -n 10 go test -c -o "$results/goblade.test" .
for scenario in Interpolation Loop1000 Components1000 StructToHTML1000; do
  for engine in GobladeInterpreter GobladeCompiled; do
    stem="$results/${scenario}-${engine}"
    GOMAXPROCS=2 nice -n 10 "$results/goblade.test" -test.run='^$' \
      -test.bench="^BenchmarkM7$/^${scenario}$/^WarmString$/^${engine}$" \
      -test.benchtime=2s -test.cpuprofile="$stem.cpu" -test.memprofile="$stem.mem"
    go tool pprof -top -nodecount=15 "$results/goblade.test" "$stem.cpu"
    go tool pprof -top -cum -nodecount=50 "$results/goblade.test" "$stem.cpu"
    go tool pprof -top -alloc_space -nodecount=15 "$results/goblade.test" "$stem.mem"
  done
done
```
