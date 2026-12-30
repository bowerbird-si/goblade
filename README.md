# goblade

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/goblade/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/goblade/actions/workflows/ci.yml) [![status: alpha](https://img.shields.io/badge/status-alpha-orange?style=flat)](#status-and-licence) [![Go reference](https://img.shields.io/badge/pkg.go.dev-reference-blue?style=flat&logo=go)](https://pkg.go.dev/github.com/bowerbird-si/goblade) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://oss.bowerbird.si/goblade/) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE) [![Discord](https://img.shields.io/badge/community-Discord-5865F2?style=flat&logo=discord)](https://bowerbird.si/community)
<!-- /kit:badges -->

Blade templates for Laravel for Go: Blade's markup and directives, Laravel's helpers, Go-first expressions. Community package, not affiliated with Laravel.

**Status:** alpha (`v0.10.0`).

## Quick start

```sh
go get github.com/bowerbird-si/goblade@v0.10.0
```

```go
package goblade_test

import (
	"fmt"

	"github.com/bowerbird-si/goblade"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	views := goblade.MemoryLoader(map[string]string{
		"welcome": "<p>Hello {{ name }}</p>",
	})
	engine := goblade.New(goblade.WithLoader(views))
	output, err := engine.Render("welcome", map[string]any{"name": "Reader & Guest"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <p>Hello Reader &amp; Guest</p>
}
```

The same code is in [`example_test.go`](example_test.go); CI compiles it, and runs it when it has an `// Output:` line.

## Installation and configuration

See the [guide](docs/index.md).

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/goblade` | `go.laravel.com` v0.7.0 | v0.7.0 | v0.7.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
445 tests · 13 fuzz targets (counted by `kit readme`)
<!-- /kit:counts -->

The [conformance suite](conformance/README.md) compares Go-first Blade renders
against the shared Laravel 13.39.0 byte oracle.

<!-- kit:related -->
## Related packages

- [`oxblade`](https://github.com/bowerbird-si/oxblade) ([docs](https://oss.bowerbird.si/oxblade/)): the Rust version of this package.
- [`laravel-go-format`](https://github.com/bowerbird-si/laravel-go-format) ([docs](https://oss.bowerbird.si/go-format/)): laravel Str, Number and Carbon formatting helpers for Go views.
<!-- /kit:related -->

## Contributing

Issues and pull requests are welcome, of any size: bug reports, failing test cases, docs fixes, new
features. Contributions written with AI coding agents are welcome too; please say what you checked. Run
`scripts/kit ci` before opening a pull request, and see [CONTRIBUTING.md](CONTRIBUTING.md). If you aren't
sure, open an issue first.

## Credits

Based on [Laravel Blade](https://github.com/laravel/framework/tree/v13.39.0/src/Illuminate/View) (Illuminate View): Blade's markup, directives and rendered HTML, with Laravel 13.39.0 as the conformance reference. Fixtures come from [oxblade](https://github.com/bowerbird-si/oxblade)'s pinned conformance suite. See [NOTICE](NOTICE).

## Status and licence

Maintenance status: active. MIT licensed, see [LICENSE](LICENSE).
