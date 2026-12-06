# Release replay

Before tagging a release, run the replay against the previous tag:

```sh
./scripts/diff-release --base v0.1.0
```

Without `--base`, the tool selects the highest version-sorted local `v*`
tag. Candidate code comes from committed `HEAD`. Each revision supplies its
own conformance host so the baseline does not need APIs introduced in the
candidate. Uncommitted changes do not enter either runner. If both refs resolve to one
commit, the smoke test still builds it twice and reports that fact.

The tool exports the oracle commit in `HEAD:conformance/pin.toml` from the
local Oxblade checkout. Use `--conformance DIR` or
`GOBLADE_CONFORMANCE_DIR` to point to a different checkout containing the
same pin. Both binaries replay the same fixtures, Go overlays, and synthetic
probes. A revision skips only cases its own manifest defers. Newly enabled
cases run only on HEAD and are counted separately from byte comparisons.
New deferrals and unexplained changes to the compared case set fail the
replay. Cases that intentionally differ from Laravel are still compared
between Goblade revisions.

For intentional Goblade behavior changes, pass `--allow FILE` with one exact
case ID per line. Blank lines and `#` comments are ignored. Both unlisted
differences and unused entries fail the run.

Each revision is built in a separate archive with its own Go build cache,
scratch directory, and binary. The Go module *download* cache may be shared.
The tool verifies each runner's independently stamped identity and compares
raw output bytes and error classes.
