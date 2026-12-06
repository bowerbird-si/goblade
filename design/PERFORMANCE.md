# Interpreter performance

Measured on Linux/amd64 with an AMD Ryzen 5 3600 and Go 1.27.4. These are interpreter baselines, not release gates.
Go code generation is planned for v0.5 and is not measured here.

```sh
GOMAXPROCS=2 nice -n 10 go test -bench=. -benchmem -count=3 -run=^$ .
```

[The benchmarks](../bench_test.go) check byte equality before timing. Parsing
and the first execution are outside the timer. Built-in Goblade loader lookup
and compiled-source cache validation still run on each render. The string
tests return a result string. The writer tests reuse a reset buffer.
Goblade's `RenderTo` buffers internally before writing, whereas
`html/template` writes to the supplied buffer during execution.

- **Echo** renders escaped HTML text. **Table100** iterates 100 rows.
- **Layout** uses inheritance, sections and a stack. The stdlib equivalent
  calls named content and asset templates from a shared layout.
- **Components** renders nested components with named and default slots and
  merges class defaults through `AttributeBag`. The stdlib equivalent uses
  named templates and composes known attributes directly in markup.
- **Fragment** executes a page with the 100-row table and returns the heading
  fragment. The stdlib executes the full page and truncates its buffer at
  the table boundary because it has no fragment capture.
- **Region** enters a pinned region and completes before its 100-row table.
  The stdlib executes just the named heading template. This is a short-path
  baseline, not an implementation of regions or completion callbacks.

Measurements are in run order. Each cell lists all three samples.

| Workload | API | ns/op | B/op | allocs/op |
| --- | --- | ---: | ---: | ---: |
| Echo | Goblade string | 41,293 / 40,833 / 37,879 | 46,742 / 46,742 / 46,741 | 345 / 345 / 345 |
| Echo | html/template string | 1,448 / 1,929 / 1,573 | 440 / 440 / 440 | 13 / 13 / 13 |
| Echo | Goblade writer | 53,651 / 57,469 / 91,086 | 46,742 / 46,742 / 46,742 | 345 / 345 / 345 |
| Echo | html/template writer | 1,339 / 1,262 / 1,194 | 296 / 296 / 296 | 10 / 10 / 10 |
| Table100 | Goblade string | 166,364 / 173,457 / 186,027 | 119,243 / 119,269 / 119,228 | 1,345 / 1,345 / 1,345 |
| Table100 | html/template string | 117,129 / 119,777 / 104,632 | 41,429 / 41,429 / 41,429 | 815 / 815 / 815 |
| Table100 | Goblade writer | 164,825 / 179,344 / 184,700 | 119,250 / 119,263 / 119,237 | 1,345 / 1,345 / 1,345 |
| Table100 | html/template writer | 110,666 / 100,093 / 103,095 | 20,195 / 20,196 / 20,195 | 805 / 805 / 805 |
| Layout | Goblade string | 64,298 / 56,213 / 59,555 | 49,095 / 49,096 / 49,096 | 386 / 386 / 386 |
| Layout | html/template string | 2,076 / 2,577 / 2,148 | 888 / 888 / 888 | 18 / 18 / 18 |
| Layout | Goblade writer | 62,490 / 67,605 / 81,915 | 49,095 / 49,095 / 49,094 | 386 / 386 / 386 |
| Layout | html/template writer | 1,676 / 1,951 / 1,866 | 552 / 552 / 552 | 14 / 14 / 14 |
| Components | Goblade string | 78,417 / 109,227 / 69,872 | 54,315 / 54,315 / 54,316 | 486 / 486 / 486 |
| Components | html/template string | 5,889 / 12,168 / 8,525 | 1,800 / 1,800 / 1,800 | 44 / 44 / 44 |
| Components | Goblade writer | 78,726 / 85,668 / 70,712 | 54,316 / 54,316 / 54,316 | 486 / 486 / 486 |
| Components | html/template writer | 5,657 / 5,444 / 5,354 | 1,160 / 1,160 / 1,160 | 39 / 39 / 39 |
| Fragment | Goblade string | 203,288 / 182,325 / 208,164 | 120,189 / 120,253 / 120,277 | 1,356 / 1,356 / 1,356 |
| Fragment | html/template string | 120,210 / 108,400 / 124,943 | 36,892 / 36,892 / 36,892 | 825 / 825 / 825 |
| Fragment | Goblade writer | 236,295 / 204,699 / 215,495 | 120,213 / 120,221 / 120,215 | 1,356 / 1,356 / 1,356 |
| Fragment | html/template writer | 120,756 / 109,300 / 148,717 | 20,492 / 20,492 / 20,492 | 815 / 815 / 815 |
| Region | Goblade string | 57,652 / 90,733 / 63,599 | 47,878 / 47,876 / 47,878 | 367 / 367 / 367 |
| Region | html/template string | 1,775 / 1,500 / 1,403 | 440 / 440 / 440 | 13 / 13 / 13 |

Across these runs, the interpreter used more time and allocated more than the
stdlib equivalents. Fragment selection still does the full page's work.
Independent region entry and early completion avoid the table work in this
example, but do not remove per-render preparation costs. These measurements
do not establish a general comparison for other templates or machines.
