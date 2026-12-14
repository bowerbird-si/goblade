# Render work accounting

`MaxWork` is a source-level allowance that defaults to `DefaultMaxWork` (`1 << 30`, opt out with `UnlimitedMaxWork()` or `MaxWork(0)`). One render has one `*budget.Budget`
for all its work. A child view, component, slot, closure, or code region must
reuse it. Neither entering nor leaving a call refunds work. The budget is
render-local, not concurrent. Independent renders use independent budgets.

Work counts operations and bytes, not machine instructions, heap bytes, or
wall time. A charge is allowed when it exactly exhausts its ceiling. A failed
charge leaves that counter unchanged, but earlier successful charges are not
refunded. Arithmetic used for reservation is checked before addition or
multiplication. With work off, `ChargeWork` returns before touching a counter.
Output, iterations, expansion, and both depth limits still apply.

## Implemented primitives

Charges in a row are additive. Input bytes means byte length, not Unicode
scalar count. For comparisons, the shorter length is an upper bound on the
bytes compared, even if a comparison returns early.

| Operation | Work charged | Point of charge and other limits |
| --- | --- | --- |
| Display scalar, text, trusted HTML, or bytes | Displayed bytes. Scalar number formatting uses a bounded-size conversion. | Charge a byte slice's entire length and check output headroom before converting it to text. Plain text does not gain trust. |
| Raw or trusted echo | Displayed bytes, from display above. | Reserve the exact output length before handing the borrowed string or completed attribute text to the renderer. |
| Escaped echo | Displayed bytes, plus each measured escaped byte, plus the same total before emitting. | Check remaining output during measurement and reserve the exact count before growing the output buffer. This also covers malformed UTF-8 substitutions. |
| Attribute bag display | One per attribute, one per prepended wrapper, all source text bytes before trim or escape, and attribute punctuation, names, and output fragments. An escape pass counts bytes measured and produced. | Each escaped attribute fragment is measured and checked before allocation or append. The final echo reserves actual output exactly once. Trimming a large string to one byte still charges for the original bytes. |
| JSON/JS projection | One per visited value, pointer or interface step, one per reserved entry slot, bytes of text/byte slices/property names, and map sorting work below. | Check traversal depth and active pointer/map/slice identities. Precheck entry capacity and a lower bound on output, where known, before building the projected tree. Shared DAG nodes may be revisited and each revisit is charged. |
| JSON/JS emission | Each byte from the measurement pass, then its total again for emission. This includes quotes, escapes, indentation, and the outer JS wrapper. | Reserve the measured output size before allocating. For an intermediate such as `toJson()`, check size but do not spend output until emitted. |
| Arithmetic, comparison | One per dispatch, plus both input lengths before string concatenation or the shorter string length before comparison. Recursive Go equality adds one per visited field, element or interface hop and string comparison costs. | Concat checks the sum before allocating. Go numeric operations retain their declared type and do not coerce strings. |
| Selection, index, slice | One per dispatch, one per pointer, interface or promoted field step, string names/key bytes before hashing, and one per traversed element of a composite Go map key plus string bytes. | Check traversal depth before each step. Slices and strings borrow storage. On a descriptor cache miss, also charge one per candidate method, and one plus the path length and field name/tag bytes per considered struct field. Cache hits do not repeat descriptor construction. |
| Iteration snapshot | One per source entry prior to allocating the snapshot. Go map iteration additionally charges one per key to collect keys, metered stable-sorting costs, and string key bytes before lookup. | Reserve all iteration steps before allocating the snapshot. Reflected maps accept deterministic string, signed or unsigned order. |
| Stable sorting | One per scratch slot, one per scratch copy at each merge, then the comparator's charge for each comparison. Collection sorting also charges for the row and extracted selector slots before allocation. | Stop on a comparison error without finishing the sort. |
| Collection loops and lookups | An iteration for each item or inner candidate inspected, work for charged suboperations. Path lookup charges inspected path/name bytes and data depth. | Uses the same iteration meter as view loops. A size or emptiness check does not scan. |
| Collection storage and copies | One per preallocated slot, then one per write plus string key bytes before hashing. New keys consume one expansion. | Check expansion headroom before preallocating. Replacement preserves insertion order without another expansion. Nested group/zip/window results charge for both the outer and inner collections. |
| Collection generators | Known capacity from the checked cardinality of `range`, `times`, `multiply`, `pad`, `zip`, and `crossJoin`, plus entry writes. | Check work, iterations and expansion before allocating generated buffers. Check signed limits and multiplication before computing capacities. |
| Collection path, join, JSON-source and query transforms | Charge the path bytes before copying, join part slots and input text, and the full joined byte count before growing its output buffer. JSON source charges the complete input before decoding. Query encoding charges inspected bytes and each emitted fragment. | Check intermediate string headroom without consuming output. An eventual echo spends those bytes once. |
| Formatting namespaces | Argument slots, inspected input bytes and projected data, then result text bytes and generated entries. Replacement passes also charge the input and intermediate output on each pass. | Helpers with limit-aware APIs receive the lower of remaining output and work headroom, plus the lower of remaining expansion and work headroom. Otherwise check the helper's exact or conservative growth bound before dispatch. Intermediate strings check output but spend it only when emitted. |
| Host/collection callback | One for dispatch. Go reflect calls also charge argument slots before allocating the argument vector. | Enter a render frame and defer leaving it. Work does not measure native application code or make blocking host calls interruptible. |

## Renderer integration points

M1a supplies the primitives. The evaluator in the next integration slice
must charge one work unit when it dispatches each expression, statement, and
render node, including each repeated condition and each closure body. Charge
literal/raw bytes before writing, and use the metered echo and JSON/JS paths
instead of escaping into an unmetered temporary. Each foreach/for/while,
forelse, or code-loop body step consumes a shared iteration. An eager data
snapshot already reserves its traversal; any additional template-body step
is separate interpreter work. Includes, view/component/slot expansion, and
extension-generated entries charge expansion before creating frames or results.
Check the render context at entry, recurring loop boundaries and host calls.

`MaxDepth` counts active render/callback frames. `MaxDataDepth` applies
to a single data traversal, including promotion and pointer dereferences.
The checker/evaluator owns source expression nesting, static comparability,
constant fit, and chained expression evaluation. Recursive data walkers
also respect the encoder's 1,024-level hard ceiling.

## Large input with minimal output

The value and collection regression tests construct input **outside** the
measurement window. Four executions with 32 or 64 work units must fail with
the typed work limit and allocate less than 512 KiB total. This threshold
detects a single mistakenly allocated multi-megabyte buffer as well as an
eager 10,000–200,000-entry snapshot. They run in the race suite.

| Probe | Large intermediate the small allowance must prevent | Eventual use that need not emit it |
| --- | --- | --- |
| Concat, byte display, and HTML echo | Clone or escape 2 MiB of text. | Take one byte or discard the value. |
| Whitespace-heavy attribute | Scan and normalize 2 MiB of padding. | One content byte remains after trim. |
| JSON numeric flag, JS wrapper | Project or inspect a 2 MiB string, or generate its JS wrapper. | The JSON numeric value is `1`, or a later step uses only the result length. |
| Slice projection and iteration | Reserve a 200,000-entry encoder or iteration table. | Keep one result or use only a count. |
| Pad, times, range, multiply, Cartesian product | Generate up to 90,000 entries before returning. | Take one element, or emit no element at all. |
| Sort, join, fromJson | Allocate sort rows, copy large input/separators into a joined string, or decode a 2 MiB JSON source. | Use only the first entry or result length. |

Independent boundary tests cover exact output reservation, overflow at
`MaxInt`, disabled work, cancellation, depth release, unsupported reflection
and callbacks, active cycles, and shared acyclic data. The Laravel oracle
checks ordered output bytes, with work enabled, for all 290 collection probes.

## Corpus calibration

Measured across the pinned 63-project / 7,003-view real-world Blade corpus
(`scripts/corpus test`, 7,003 compiled views, 3,788 standalone renders without
application data):

| Metric | Samples | p50 | p95 | p99 | Max |
| --- | ---: | ---: | ---: | ---: | ---: |
| Original `.blade.php` bytes | 7,003 | 1,048 | 14,755 | 36,022 | 276,957 |
| Migrated `.blade.html` bytes | 7,003 | 691 | 10,970 | 29,085 | 256,064 |
| Compile work units | 7,003 | 691 | 10,970 | 29,085 | 256,064 |
| Render work units | 3,788 | 1,453 | 25,415 | 78,518 | 1,070,630 |
| Rendered output bytes | 3,794 | 132 | 2,950 | 10,995 | 69,554 |

`MaxWork` defaults to `DefaultMaxWork` (`1 << 30`, with `UnlimitedMaxWork()` or `MaxWork(0)` disabling work metering while leaving output, iteration, expansion, and depth limits active). For tighter untrusted-data ceilings, based on this distribution:

- **`250_000` work units** covered 3,782 of the 3,788 measured standalone
  renders (99.84%). These are renders without application data from the
  7,003-view corpus. The ceiling is more than 3× the measured p99 (`78,518`).
- **`2_000_000` work units** covered all 3,788 measured renders. It is
  about 1.9× the measured maximum (`1,070,630`) and still bounds
  pathological intermediates before allocation.
