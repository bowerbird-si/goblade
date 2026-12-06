# Real-world Blade corpus

This opt-in suite exercises Goblade's migration CLI and renderer on 7,003 Blade views from
63 Laravel apps, packages, and starter kits. The [manifest](projects.toml) pins the same
repositories, commits, and view counts as Oxblade's corpus. Git fetches only the pinned
commits and checks out the selected view paths under the ignored `.build/corpus/` directory.
The suite never installs or boots the upstream apps. Do not commit any third-party views.

## Run locally

Use Linux with Git, Python 3.11+, Go 1.27, and `prlimit`. Build both commands from the Goblade
repository root.

```sh
mkdir -p .build
go build -o .build/goblade ./cmd/goblade
go build -o .build/corpusworker ./tools/corpusworker
scripts/corpus fetch
scripts/corpus test --go-only
```

Go-only mode migrates the views, compiles the generated files, and attempts a bounded render
to measure work. It checks the Go counts in `baseline.json` without using PHP or bubblewrap.
Both commands accept `--jobs N` to change the number of projects processed at once (default four).
Every CLI invocation has a 10-second wall limit, an 8 MiB file limit, and core dumps disabled.
Go workers use `GOMEMLIMIT=512MiB` as a soft heap target instead of a virtual-address limit.
The worker caps template source at 4 MiB, parser depth at 256, and each render at 8 MiB
of output and 64 Mi work units.

Full mode is the default. It also needs PHP 8.4, bubblewrap with unprivileged user namespaces,
and the Oxblade conformance oracle at the commit in [the workflow](../.github/workflows/corpus.yml).
Install the oracle's dependencies from its own Composer lockfile. Only the oracle is
installed, not the projects in the corpus.

```sh
composer install --working-dir=../oxblade/conformance/php --no-interaction --no-plugins --no-scripts
scripts/corpus test
```

Use `--oracle-dir PATH` or `GOBLADE_CONFORMANCE_DIR` if that checkout is elsewhere. The path
must contain `php/render.php` and `php/vendor/autoload.php`. `CORPUS_PHP` and `CORPUS_BWRAP`
can select different executable paths.

All upstream PHP runs in bubblewrap with separate namespaces, a read-only root, no network,
and no access to the host home or workspace. The sandbox mounts only the system runtime,
the oracle, and the project's selected views. Its only writable storage is a 32 MiB `/tmp`.
PHP has a 128 MiB memory limit and a 768 MiB address-space limit. The runner checks sandbox
isolation, scratch storage, and component rendering before processing the corpus.

There is no app data, route table, or application-specific registration. Views that the
oracle cannot render in this setting are recorded as skips. Anonymous components that resolve
by tag are invoked with an empty tag so they receive default props, attributes, and a slot.
The runner compares exact output bytes only when both engines render successfully.

## Read and update the ratchet

`.build/corpus-results/observed.json` records per-project counts. The per-project JSON Lines
files hold stage diagnostics and bounded excerpts around byte mismatches. A clean view
migrated without pending markers and compiled. A pending view has at least one migration
marker and is still compiled and measured when possible.

The schema-1 `corpus/baseline.json` ratchet rejects changes to the project set, commit pins,
or file counts. It also rejects rises in failures, pending markers or skips, and drops in
clean, compared, or matched counts. Go-only mode checks only its Go counters and cannot
replace the full baseline. To record the first baseline or accept an intentional change,
run `scripts/corpus test --update-baseline` in full mode and review the diff before committing
it. A baseline records observed coverage, not support for every view.

## Calibrate the work budget

`.build/corpus-results/work-calibration.json` records one row per upstream view and reports
p50, p95, p99, and max for each available metric. Original source size covers the entire
corpus. The compile sample reports migrated source bytes, Go parse and IR compile time,
and the source-byte work charge the engine applies on compile entry. That charge does not
count parser operations or correspond to wall time.

Render timing covers one bounded attempt. For a successful render the worker replays it
with fresh budgets and reports the smallest positive `MaxWork` that produces the same
bytes. This includes view loading charges, source-byte compile charges, and all interpreter
work, including transitive includes and components. Measurements use a fixed clock and may
use warmed process-wide runtime descriptors. Missing data, failures, or time limits can
leave a view without a render work sample. Check sample counts and status distributions
when using the percentiles to calibrate the [work cost table](../design/work-cost-table.md).
The timings and work samples are diagnostic, not ratchet thresholds.

Run the harness tests with `python3 -B -m unittest discover -s corpus` and
`go test ./tools/corpusworker/...`.
