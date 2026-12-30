# Laravel Blade conformance

The byte oracle is Laravel 13.39.0. [The pin](pin.toml) identifies the Oxblade
checkout that owns the fixtures. Goblade does not copy, regenerate, or modify
the oracle. The default is `../oxblade/conformance`, relative to Goblade's
repository root. To use a different checkout, set `GOBLADE_CONFORMANCE_DIR` to
the absolute path of its `conformance/` directory.

From Goblade's repository root:

```sh
GOBLADE_REQUIRE_CONFORMANCE=1 go test -v ./conformance -run '^TestConformance$'
GOBLADE_REQUIRE_CONFORMANCE=1 go test -v ./conformance -run '^TestConformance$/^compiler-whitespace$/^for-crlf$'
```

Automatic discovery checks the neighboring checkout against the pinned commit.
A missing or mismatched checkout skips the replay unless
`GOBLADE_REQUIRE_CONFORMANCE=1`, which makes it fail. An explicit
`GOBLADE_CONFORMANCE_DIR` bypasses the revision check for exported fixtures. A
present but invalid corpus fails. The suite enumerates every `cases/<group>/<case>/`
directory. The summary distinguishes exact HTML matches, matched error classes,
and the two kinds of exceptions. Only subtests selected by `-run` contribute to
execution and outcome counts.

The runner uses the corpus's paired `.blade.html` source by default. When that
source uses Rust-specific syntax or explicit PHP compatibility helpers, a
Go-first overlay at `overlays/<group>/<case>/<relative-source-path>` can replace
it. Preserve template structure and meaningful whitespace. Fixture inputs,
expected bytes, and exception classes always come from the oracle. The fixture
host registers the oracle's test components, view hooks and custom directives
through Goblade's public API. Laravel integration fixtures replay through a real Laravel for Go request and
the public Blade adapter. The test host provides request facts and app-specific
dependencies, including per-case translation dictionaries and paginator data.

List intentionally different cases in [divergences.toml](divergences.toml).
Use a `[[case]]` table with the exact `id`, a `status` of `diverged`, and a
specific `reason`. Keep values in double-quoted, JSON-compatible TOML strings.
Do not list failing implementations as divergences.
