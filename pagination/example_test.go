package pagination_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/pagination"
	lp "go.laravel.com/pagination"
)

func ExampleRegister() {
	engine := goblade.New(pagination.Register())
	page := pagination.NewSimple([]string{"Pen", "Paper"}, 1, 1, pagination.WithPath("/items"))
	links, err := page.Links(engine)
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(links.String(), `href="/items?page=2"`))
	// Output: true
}

func ExampleViews() {
	views := pagination.Views()
	fmt.Println(views.Exists("tailwind"), views.Exists("simple-bootstrap-5"))
	// Output: true true
}

func ExampleNewLengthAware() {
	page := pagination.NewLengthAware([]string{"Tea", "Coffee"}, 12, 2, 2,
		pagination.WithPath("/products"),
		pagination.WithPageName("p"),
		pagination.WithQuery(pagination.Query{Key: "section", Value: "drinks"}),
		pagination.WithSide(1),
		pagination.WithView("compact"),
	)
	engine := goblade.New(pagination.Register(goblade.MemoryLoader(map[string]string{
		"pagination::compact": `<nav>{{ paginator.CurrentPage() }}/{{ paginator.LastPage() }}</nav>`,
		"pagination::detail":  `<nav aria-label="{{ label }}"><a href="{{ paginator.NextPageURL() }}">{{ next }}</a></nav>`,
	})))
	defaultLinks, err := page.Links(engine)
	if err != nil {
		panic(err)
	}
	detailLinks, err := page.Render(context.Background(), engine,
		pagination.Template("detail"),
		pagination.Data(map[string]any{"label": "Products"}),
		pagination.BladeOptions(goblade.WithRenderShare("next", "Next page")),
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(defaultLinks)
	fmt.Println(detailLinks)
	// Output:
	// <nav>2/6</nav>
	// <nav aria-label="Products"><a href="/products?section=drinks&amp;p=3">Next page</a></nav>
}

func ExampleFromSimplePaginator() {
	query := &url.URL{Path: "/products", RawQuery: "q=tea"}
	source := lp.NewSimple([]int{3, 4, 5}, lp.Page{Number: 2, Size: 2, URL: query}).WithQueryString()
	page := pagination.FromSimplePaginator(source)
	fmt.Println(page.Items(), page.HasMorePages())
	fmt.Println(page.NextPageURL())
	// Output:
	// [3 4] true
	// /products?q=tea&page=3
}

func ExampleNewSimple() {
	page := pagination.NewSimple([]string{"Pen", "Paper", "Ink"}, 2, 1, pagination.WithPath("/supplies"))
	fmt.Println(page.Items(), page.HasMorePages())
	fmt.Println(page.NextPageURL())
	// Output:
	// [Pen Paper] true
	// /supplies?page=2
}

func ExampleFromCursorPaginator() {
	source := lp.NewCursor([]int{3, 4}, lp.Page{Size: 2, URL: &url.URL{Path: "/products"}},
		lp.Cursor{}, lp.Cursor{Values: map[string]any{"id": 4}})
	page := pagination.FromCursorPaginator(source)
	fmt.Println(page.Items(), page.OnFirstPage(), page.HasMorePages())
	fmt.Println(page.NextPageURL() == source.NextPageURL())
	// Output:
	// [3 4] true true
	// true
}

func ExampleNewCursor() {
	page := pagination.NewCursor([]string{"Pen", "Paper"}, 2, "", "/products?cursor=next")
	fmt.Println(page.Items(), page.OnFirstPage(), page.HasMorePages())
	fmt.Println(page.NextPageURL())
	// Output:
	// [Pen Paper] true true
	// /products?cursor=next
}
