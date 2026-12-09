# Static checking

Run `goblade check` to check view names, template expressions and unsafe HTML output before rendering a view.

From a Goblade checkout, build the command with `go build ./cmd/goblade`. Run the resulting binary from your application's Go module:

```sh
goblade check
goblade check --policy strict --format json
```

The checker reads `.blade.html` files under `resources/blade` by default. It loads Go types from the current module and looks for Goblade render calls and the Laravel adapter's `View` and `Render` calls. It does not run handlers, render views or call registered functions. The package pattern follows Go's build selection, including its build tags and target platform.

For example, when a handler passes `map[string]any{"user": user}` directly to a render call with a constant view name, the checker uses the Go type of `user` to check `{{ user.Name }}`. A `map[string]any` variable does not reveal the types of its entries. A `map[string]T` gives the checker the element type but cannot prove a particular key is present. For checks inside this repository, `internal/check.Config` also accepts explicit per-view `ViewTypes` and `Bindings` without Go call sites. `ViewTypes` can describe a struct, a pointer to a struct, or a string-keyed map.

## Outcomes and CI

| Outcome | Meaning |
| --- | --- |
| `valid` | The site is consistent with the types and sources available to the checker. For example, an exported Go method accepts the supplied arguments. |
| `invalid` | The checker found a syntax or type error, a missing static target, or an unsafe output pattern. For example, `{{ "a" + 1 }}` cannot be evaluated. |
| `dynamic` | The checker needs runtime information. Examples include an untyped model, `@include(target)`, and a registered directive with an opaque callback. |

Use `warn` to report dynamic sites without failing, `strict` to fail on them, or `ignore` to hide them. Invalid sites always fail. Exit status `0` means the selected policy passed, `1` means it failed, and `2` means the command could not run, such as when a flag is invalid or a Go package cannot be loaded.

| Flag | Default | Purpose |
| --- | --- | --- |
| `--views` | `resources/blade` | Directory to scan. Use one directory containing your views and any `vendor/<namespace>/` overrides. |
| `--prepend` | *(none)* | Prepended view directory (repeatable; last flag wins), matching `goblade.WithPrependedLoader` and `goblade build --prepend`. |
| `--pkg` | `./...` | Go package pattern. Use `--pkg=` to check templates without loading Go code. |
| `--policy` | `warn` | Treatment of dynamic sites (`warn`, `strict`, or `ignore`). |
| `--format` | `text` | Output format (`text` or `json`). |
| `--max-source-bytes` | `4194304` | Maximum bytes read per source, excluding the byte used to detect an oversized file. |
| `--max-parse-depth` | `256` | Maximum parse nesting per source. |

Text mode reports findings as `file:line:column: outcome [code]: message` and may print a suggested fix. JSON includes `outcome`, `failed` and a `diagnostics` array. Each diagnostic has an outcome, code, message, file, line, column, and half-open byte offsets `start` and `end`. The logical `view` and suggested `help` are present when available. JSON also includes valid sites. Under `ignore`, the overall outcome can still be `dynamic` even though those diagnostics are omitted.

## Worked examples

Given a Go handler passing a typed view struct and a shared helper:

```go
type Account struct {
	Name  string
	Total int
}

func (a Account) Label(prefix string) string {
	return prefix + ": " + a.Name
}

engine := goblade.New(
	goblade.WithLoader(goblade.DirLoader("resources/blade", false)),
	goblade.WithShare("money", func(cents int) string { return fmt.Sprintf("$%.2f", float64(cents)/100) }),
)
_, err := engine.Render("account", map[string]any{"account": Account{Name: "Maya", Total: 2500}})
```

`goblade check` validates field names, method signatures, shared function calls, and HTML contexts:

```blade
{{-- Invalid: unquoted attribute echo, wrong field case, non-bool condition --}}
<a href={{ url }}>{{ account.name }}</a>
@if(account.Total)
    {!! account.Label('Account') !!}
@endif
```

Fixed template that passes `goblade check --policy strict`:

```blade
<a href="/accounts/{{ account.Name }}">{{ account.Label('Account') }}</a>
@if(account.Total > 0)
    <span>{{ money(account.Total) }}</span>
@endif
```

## HTML and host calls

Quote interpolated attribute values. Change `<a href={{ url }}>` to `<a href="{{ url }}">`. Use escaped echoes for data. The checker rejects raw echoes of values not known to be `goblade.HTML` and rejects raw echoes inside attributes even when the value is trusted HTML. Pass plain strings into quoted attributes. Trusted markup bypasses normal escaping even in an ordinary echo.

HTML escaping does not make a URL safe. The checker rejects statically unsafe schemes such as `javascript:` and `vbscript:` (even when split by Blade comments such as `java{{-- x --}}script:`), and reports interpolated URL schemes it cannot establish as dynamic. Validate and allow-list schemes in Go. See [Security and limits](security.md) for what the runtime does and does not escape.

Template-facing Go methods must be exported. A pointer-receiver method needs a pointer or a genuinely addressable receiver. Map elements and copied struct values do not qualify. A method can take an optional leading `context.Context`, which the renderer supplies, and must return `T` or `(T, error)`. Channel and unsafe-pointer parameters and results are unsupported. The checker does not prove that a method is read-only or that a call will succeed with every runtime value.

A valid result is not a render test. It does not prove that a map key exists, an index is in bounds for runtime data, a pointer is non-nil, or a custom loader, hook or precompiler will produce the expected result. The checker also compares both ternary arms, even though the renderer evaluates only the selected arm. Use render tests alongside static checks.

## Checking untrusted templates (`--restricted`)

To validate standalone template files against `goblade.RestrictedPolicyV1()` without loading Go packages, pass `--restricted` and explicit file paths:

```sh
goblade check --restricted templates/email-body.blade.html
goblade check --restricted --format json templates/*.blade.html
```

Each file is read with a 64 KiB cap and validated with `goblade.NewRestricted(goblade.RestrictedPolicyV1()).CheckString`. Passing proves the template is admitted by the v1 restricted policy; it does not check runtime JSON types or per-render data budgets. Exit status `0` means all files passed, `1` means at least one file was rejected, and `2` indicates invalid arguments or I/O errors.

## Next steps

- [Ahead-of-time view generation](codegen.md) — generate Go code with `goblade build` and verify in CI with `--check`.
- [Migration CLI](migration.md) — convert PHP Blade views and run `goblade check` over the output.
- [Security and limits](security.md) — runtime escaping rules, `TrustedHTML`, and resource budgets.
- [Troubleshooting](troubleshooting.md) — error sentinels and common template fixes.
