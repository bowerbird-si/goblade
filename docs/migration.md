# Migrate Laravel Blade views

Convert Laravel Blade templates and PHP language files to Goblade with `goblade migrate`, `goblade lang`, and `goblade report` without running PHP, then review flagged constructs in a JSON report. For a side-by-side manual syntax and semantic guide, see [Migrating from PHP](migrating-from-php.md).

```sh
goblade migrate resources/views --out resources/blade --report migration.json
goblade report migration.json
goblade check --views resources/blade --pkg ''
```

The migrator reads each `*.blade.php` view and writes a corresponding
`*.blade.html` view. It keeps unaffected markup, comments, escaped Blade,
and verbatim regions. For example, with `user.name = "string"` in the
type hints below:

```blade
<p>{{ $user->name }}</p>
```

becomes:

```blade
<p>{{ user.name }}</p>
```

Template property lookup keeps PHP's spelling. Use matching `blade` tags
on Go struct fields. When a view reads application data, the migrator
can create a companion `*_blade_model.go` starter in package `views`.
It groups observed property paths under nested structs and applies known
scalar type hints. Unknown fields use `any`. Review the model and bind
it in your Go application. The migrator leaves an existing model alone.

## Configure the conversion

Place `goblade-migrate.toml` in the source directory, or pass
`--config path/to/file.toml`:

```toml
[types]
"user.name" = "string"
labels = "map"

[shared]
site = "string"

[helpers]
menu_label = "menuLabel"

[classes]
"App\\Support\\Labels" = "labels"

[extensions]
badge = ""
panel = "endpanel"

[renames.directives]
badge = "statusBadge"

[renames.tags]
ui = "app"

[renames.attributes]
"ui:key" = "app:key"
```

| Section | Meaning |
| --- | --- |
| `types` | Types of view bindings or dotted property paths. |
| `shared` | Types of bindings supplied by the app instead of the generated view model. |
| `helpers` | PHP function name to Go template binding or helper namespace member. |
| `classes` | PHP class name to Go template helper namespace for static calls. |
| `extensions` | PHP custom directive names, with an empty value for inline directives or the closing directive for blocks. |
| `renames.directives` | Directive names without the leading `@`. Rename a custom closing directive too if it changes. |
| `renames.tags` | Component tag namespaces, without the colon. |
| `renames.attributes` | Component attribute names. |

Type names are `any`, `attributes`, `bool`, `collection`, `date`,
`float`, `html`, `int`, `list`, `map`, and `string`. Configuration
does not register anything at runtime. Register the target helpers,
namespaces and directives in your application before rendering.

Use `--preset livewire` to rewrite `@livewire` and its asset directives
to their Gowire spellings and `<livewire:…>` to `<gowire:…>`. Client
`wire:*` attributes stay in place unless you configure an attribute rename.
You still need to register the destination component namespace.

## Review pending work

A marker such as `{{-- todo("expression", "unknown PHP function lookup") --}}`
is an inert Blade comment. The JSON report records the full original
construct, file, line, column, kind and reason. A marker can replace a
whole block or remove a bound attribute. Do not treat the output of a view
with pending markers as equivalent to the original.

Keep a `--report` file outside both the source and output directories. For
single-file migration, the input file's parent is the source directory.
Use `--report -` for JSON on stdout. Without `--report`, the command prints
the Markdown summary. The JSON includes aggregate counts and a `files`
array with each source, target, pending count and marker list. A normal
conversion exits zero if it can write its outputs, including when the report
contains pending markers. Read the report for the work still to do.

Move model queries, mutations, arbitrary PHP methods and framework service
lookups into Go. Declare raw application markup with an `html` type hint
and supply `goblade.HTML` at runtime. Bare component `slot` and `attributes`
are recognized without a hint. Arbitrary properties with those names are
not trusted. A Laravel adapter is still needed for features such
as route lookup, authorization, session data and CSRF.

## Replay a Git range

```sh
goblade migrate resources/views --out resources/blade --diff OLD..NEW --report replay.json
```

The source directory must be inside the Git worktree. Goblade migrates
both revisions independently and compares them with the current destination
files. Non-overlapping changes merge with your edits. When both sides
change the same lines, or an upstream deletion would remove your edits,
Goblade records a conflict and leaves that destination untouched. It applies
unrelated clean changes and exits with status 1 when there are conflicts.
Generated model files are not changed during replay. Review the report
and resolve conflicted files before choosing a new replay base.

## Export language files

```sh
goblade lang lang --out resources/lang-json
```

Already-JSON locale dictionaries are validated and copied unchanged.
Static PHP groups such as `en/messages.php` become
`en/messages.json`, with the same structure under
`vendor/<namespace>/<locale>/`. The top level must be a static PHP array.
Literal strings (including heredoc and nowdoc), concatenation of static
strings, signed numbers, booleans, null and nested arrays are supported.
Dynamic values such as variable interpolation, calls and includes fail
with a file and line diagnostic.

Migration and language export use different source and output directories.
If output is under the source, it is skipped on subsequent runs. The tools
reject source symlinks, cap each input
at 4 MiB and limit PHP nesting to 96. Check and render representative
views before replacing the original templates.

## Real-world corpus results

Goblade ships an opt-in corpus suite that runs `goblade migrate`, compiles every
generated view, and compares bounded renders against a sandboxed Laravel 13.39.0
PHP oracle across **7,003 Blade views from 63 real-world Laravel apps, packages,
and starter kits** (pinned to the same commits as Oxblade's corpus).

| Metric | Observed baseline (`v0.4.0`) | What it means |
| --- | --- | --- |
| Corpus size | 63 projects / 7,003 `.blade.php` views | Pinned third-party apps, packages, and starter kits. |
| Migration errors & compile failures | 0 errors, 0 compile failures, 0 panics | Every migrated `.blade.html` file parses and compiles cleanly. |
| Timeouts & output-limit hits | 0 timeouts, 0 output limits | Bounded worker limits hold across the full tree. |
| Clean views (no markers) | 2,917 views (41.7%) | Migrated and compiled with zero `todo(...)` markers. |
| Pending views | 4,086 views (18,032 `todo(...)` markers) | Compiled with inert markers flagging PHP services, models, or helpers to port to Go. |
| Oracle skipped (needs app state) | 5,484 views | Sandboxed PHP oracle has no routes, database, or app bindings. |
| Go render failures | 53 views | Views the PHP oracle rendered that failed Go evaluation without app bindings. |
| Byte-compared renders | 1,466 views -> **1,331 matched (90.8%)**, 135 mismatches | Exact byte comparison where both engines rendered without app state. |

Treat these counts as observed migration coverage rather than guaranteed parity
for every application template: views with `todo(...)` markers still need manual
porting of PHP business logic and service calls into Go, and views skipped by
the stateless oracle still need testing against your real application data. See
[corpus/README.md](https://github.com/bowerbird-si/goblade/blob/main/corpus/README.md)
and [corpus/baseline.json](https://github.com/bowerbird-si/goblade/blob/main/corpus/baseline.json)
in the repository for instructions on running the suite locally.

## Parser scope

The migrator uses a bounded PHP lexer and expression parser written in Go with
an explicit rejection path for unhandled syntax rather than linking an external
PHP parser or executing PHP. Constructs outside that subset — including PHP 8.4
property hooks, asymmetric visibility, unparenthesized `new` chaining, and
dynamic variables — become `todo(...)` markers in the output and entries in the
JSON report. No PHP parser module is linked into the runtime renderer.

## Next steps

- [Migrating from PHP](migrating-from-php.md) — expression mapping table and semantic differences from PHP Blade.
- [Static checking](checker.md) — run `goblade check` against your Go view models and CI policies.
- [Translations](translations.md) — load the JSON dictionaries exported by `goblade lang`.
- [Laravel for Go](laravel.md) — wire request-scoped directives (`@csrf`, `@error`, `@auth`, `@can`, `@vite`).
- [Troubleshooting](troubleshooting.md) — fix common migration CLI, type, and error issues.
