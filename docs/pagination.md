# Pagination views

Render Laravel-style page navigation from Laravel for Go paginators or standalone page data, with stock templates and application overrides.

## Render links

```go
import (
    "github.com/bowerbird-si/goblade"
    "github.com/bowerbird-si/goblade/pagination"
    lpage "go.laravel.com/pagination"
)

env := goblade.New(pagination.Register())
page := lpage.New([]string{"Rome", "Bern"}, 9, lpage.Page{Size: 2})
links, err := pagination.FromPaginator(page, pagination.WithSide(1)).
    Links(env, pagination.Template("bootstrap-5"))
```

Pass `links` as a template binding and echo it with `{{ links }}`. It is a
`goblade.HTML` value, so Goblade preserves the rendered markup. Check `err` before using it.
Use `Render(ctx, env, ...)` in a request handler to pass its context to Goblade.

| Laravel for Go type | Adapter | Navigation |
| --- | --- | --- |
| `Paginator[T]` | `FromPaginator` | Previous and next, numbered windows, current and last pages, total |
| `SimplePaginator[T]` | `FromSimplePaginator` | Previous and next, current page and item offsets, no windows or total |
| `CursorPaginator[T]` | `FromCursorPaginator` | Opaque previous and next links, no page numbers or total |

Adapters retain the framework paginator's URLs. Set `WithSide(1)` or call
`page.OnEachSide(1)` on a length-aware view to use one neighbor on either side
of the current page. `OnEachSide` returns a copy. The default is three and
the maximum is 1,000 per side. Empty pages have no first or last item offset.
A page past the end is not clamped to the last page.

Without a framework paginator, use `NewLengthAware(items, total, perPage, currentPage)`,
`NewSimple(fetched, perPage, currentPage)`, or `NewCursor(items, perPage, previousURL, nextURL)`.
For `NewSimple`, fetch one extra item to signal a next page. It will not be returned
by `Items()`. For standalone numbered URLs, use `WithPath`, `WithPageName`, and `WithQuery`.

Stock views accept HTTP and HTTPS URLs with a host, and relative targets such
as `/cities`, `cities/list`, `?cursor=abc`, and `#results`. Relative targets
cannot contain a scheme before the first `/`, `?`, or `#`. Stock views render
an empty `href` for other schemes, network-path references (`//host`), backslashes
in the path, or control characters, including when HTML entities disguise an
unsafe target. Accepted cursor links are HTML-escaped without decoding entities
or rewriting the cursor bytes.

## Choose or override a view

Length-aware pages default to `pagination::tailwind`. Other numbered views are
`bootstrap-5`, `bootstrap-4`, `default` (Bootstrap 3), and `semantic-ui`.
Simple and cursor pages default to `simple-tailwind`. They can also use
`simple-bootstrap-5`, `simple-bootstrap-4`, and `simple-default` (Bootstrap 3).
`bootstrap-3` and `simple-bootstrap-3` are aliases for the embedded Bootstrap 3 views.

To override a stock view, create `resources/blade/vendor/pagination/tailwind.blade.html`
and configure `pagination.Register(goblade.DirLoader("resources/blade", false))`.
This searches your application first. If you already configure a chain loader,
mount `pagination.Views()` as the `pagination` namespace fallback.

```blade
<nav aria-label="Pagination">
@if (paginator.HasMorePages())
    <a rel="next" href="{{ pagination_href(paginator.NextPageURL()) }}">More</a>
@endif
</nav>
```

Use Go method names in custom templates. Length-aware views also receive
`elements`, an ordered-by-key set of numbered windows and ellipses. Test
`element.IsGap()` before iterating `@foreach(page, url in element.Pages())`.
The original window indexes can be sparse. URL methods return the original
targets. In a custom view rendered by `Links` or `Render`, call
`{{ pagination_href(paginator.NextPageURL()) }}` inside a quoted `href` to apply
the same check and escaping as the stock views. Use `pagination.Data(...)` to
pass your own bindings. `paginator` is reserved for all three adapters and
`elements` is reserved only for length-aware views.

Stock labels use your configured translator and the same locale as the
rest of the render. Add `pagination.previous` and `pagination.next` to
the locale's `pagination.json` group, and literal keys such as
`Go to page :page` to the locale's top-level JSON dictionary.
Untranslated directions use the stock English labels.

The stock templates are adapted from Illuminate Pagination. See the upstream
MIT notice in [NOTICE](../NOTICE).
