package pagination_test

import (
	"fmt"
	"math"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/pagination"
	"github.com/bowerbird-si/goblade/translate"
	lp "go.laravel.com/pagination"
)

func TestLaravelAdapters(t *testing.T) {
	env := goblade.New(pagination.Register())
	base := &url.URL{Path: "/cities", RawQuery: "q=green+tea", Fragment: "matches"}
	page := lp.Page{Number: 2, Size: 2, URL: base, Name: "results"}
	numbered := lp.New([]int{3, 4}, 9, page).WithQueryString()
	length := pagination.FromPaginator(numbered)
	simple := lp.NewSimple([]int{3, 4, 5}, page).WithQueryString()
	small := pagination.FromSimplePaginator(simple)
	cursor := lp.NewCursor([]int{3, 4}, lp.Page{Size: 2, URL: base},
		lp.Cursor{Values: map[string]any{"id": 3}, Before: true},
		lp.Cursor{Values: map[string]any{"id": 4}}).WithQueryString()
	opaque := pagination.FromCursorPaginator(cursor)

	for _, tt := range []struct {
		name, prev, next string
		view             interface {
			Links(*goblade.Environment, ...pagination.RenderOption) (goblade.HTML, error)
		}
	}{
		{"length", numbered.PreviousPageURL(), numbered.NextPageURL(), length},
		{"simple", simple.PreviousPageURL(), simple.NextPageURL(), small},
		{"cursor", cursor.PreviousPageURL(), cursor.NextPageURL(), opaque},
	} {
		t.Run(tt.name, func(t *testing.T) {
			html, err := tt.view.Links(env)
			if err != nil {
				t.Fatal(err)
			}
			for _, link := range []string{tt.prev, tt.next} {
				if link == "" || !strings.Contains(html.String(), `href="`+strings.ReplaceAll(link, "&", "&amp;")+`"`) {
					t.Fatalf("missing link %q in %s", link, html)
				}
			}
			numbered := strings.Contains(html.String(), `aria-current="page"`)
			if numbered != (tt.name == "length") {
				t.Fatalf("numbered navigation exposed on %s: %v", tt.name, numbered)
			}
		})
	}
	if length.Total() != 9 || length.LastPage() != 5 || *length.FirstItem() != 3 || *length.LastItem() != 4 || small.Count() != 2 {
		t.Fatal("adapter lost result data")
	}
	for _, view := range []any{small, opaque} {
		for _, method := range []string{"Total", "LastPage", "Elements", "OnEachSide"} {
			if _, ok := reflect.TypeOf(view).MethodByName(method); ok {
				t.Errorf("%T unexpectedly exposes %s", view, method)
			}
		}
	}
	for _, method := range []string{"CurrentPage", "FirstItem", "LastItem", "URL", "GetURLRange"} {
		if _, ok := reflect.TypeOf(opaque).MethodByName(method); ok {
			t.Errorf("cursor unexpectedly exposes %s", method)
		}
	}
}

func TestVendorOverrides(t *testing.T) {
	files := fstest.MapFS{
		"vendor/pagination/tailwind.blade.html":        {Data: []byte(`<nav>{{ paginator.Total() }} {{ label }}</nav>`)},
		"vendor/pagination/simple-tailwind.blade.html": {Data: []byte(`<nav>{{ elements }}</nav>`)},
	}
	env := goblade.New(pagination.Register(goblade.FSLoader(files)))
	data := pagination.Data(map[string]any{"label": "<all>", "paginator": "ignored", "elements": "kept"})
	length, err := pagination.NewLengthAware([]int{1}, 5, 1, 1).Links(env, data)
	if err != nil || length.String() != `<nav>5 &lt;all&gt;</nav>` {
		t.Fatalf("length: %s (%v)", length, err)
	}
	simple, err := pagination.NewSimple([]int{1, 2}, 1, 1).Links(env, data)
	if err != nil || simple.String() != `<nav>kept</nav>` {
		t.Fatalf("simple: %s (%v)", simple, err)
	}
}

func ExampleFromPaginator() {
	env := goblade.New(pagination.Register())
	p := lp.New([]string{"Rome", "Bern"}, 9, lp.Page{Size: 2})
	links, err := pagination.FromPaginator(p, pagination.WithSide(1)).
		Links(env, pagination.Template("bootstrap-5"))
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(links.String(), `aria-current="page"`))
	// Output: true
}

func TestStandaloneURLs(t *testing.T) {
	page := pagination.NewLengthAware([]int{1}, 5, 1, 1,
		pagination.WithPath("/search?lang=en#list"), pagination.WithPageName("city_page[]"),
		pagination.WithQuery(pagination.Query{Key: "tags[]", Value: "ski, tea"}, pagination.Query{Key: "q", Value: "café & 雪"}))
	if got, want := page.URL(2), "/search?lang=en&tags%5B%5D=ski%2C%20tea&q=caf%C3%A9%20%26%20%E9%9B%AA&city_page%5B%5D=2#list"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	copy := page.OnEachSide(0)
	if copy == page {
		t.Fatal("OnEachSide mutated the original page")
	}
}

func TestStockLabelsUseTranslator(t *testing.T) {
	t.Parallel()
	dict, err := translate.New("en", "en", translate.MemoryLoader{
		"nl.json": map[string]any{
			"Pagination Navigation": `Pagina"s`,
			"Showing":               "Toont", "to": "tot", "of": "van", "results": "resultaten",
			"Go to page :page": "Naar pagina :page",
		},
		"nl/pagination.json": map[string]any{"previous": "< Vorige &", "next": "Volgende >"},
	})
	if err != nil {
		t.Fatal(err)
	}
	env := goblade.New(pagination.Register(), goblade.WithTranslator(dict))
	page := pagination.NewLengthAware([]int{3, 4}, 12, 2, 2)
	nl := translate.WithLocale(t.Context(), "nl")
	got, err := page.Render(nl, env)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`aria-label="Pagina&quot;s"`, "Toont", "tot", "van", "resultaten",
		`aria-label="&lt; Vorige &amp;"`, `aria-label="Volgende &gt;"`,
		`aria-label="Naar pagina 3"`,
	} {
		if !strings.Contains(got.String(), want) {
			t.Errorf("localized view missing %q", want)
		}
	}
	plain, err := page.Render(t.Context(), env)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`aria-label="Pagination Navigation"`, "&laquo; Previous", `aria-label="&amp;laquo; Previous"`, "Next &raquo;"} {
		if !strings.Contains(plain.String(), want) {
			t.Errorf("English view missing %q", want)
		}
	}
}

func TestStockNavigationValidatesURLsAndPreservesCursors(t *testing.T) {
	type links interface {
		Links(*goblade.Environment, ...pagination.RenderOption) (goblade.HTML, error)
	}
	for _, env := range []*goblade.Environment{
		goblade.New(pagination.Register()),
		goblade.New(pagination.Register(), goblade.WithoutDoubleEncoding()),
	} {
		for _, raw := range []string{"javascript:", "VBScript:", "data:", "javascript&colon;", "java&Tab;script:", "//example.test/path", "\x00javascript:", "vbscript&#58;"} {
			views := []links{pagination.NewCursor([]int{1}, 1, raw, raw)}
			// Numbered URLs insert their page query before a literal #.
			// Only the cursor can preserve an entire numeric HTML entity.
			if !strings.Contains(raw, "&#") {
				views = append(views,
					pagination.NewLengthAware([]int{1}, 4, 1, 2, pagination.WithPath(raw)),
					pagination.NewSimple([]int{1, 2}, 1, 2, pagination.WithPath(raw)),
				)
			}
			for _, p := range views {
				got, err := p.Links(env)
				if err != nil {
					t.Fatal(err)
				}
				for _, field := range strings.Split(got.String(), `href="`)[1:] {
					if !strings.HasPrefix(field, `"`) {
						href, _, _ := strings.Cut(field, `"`)
						t.Errorf("%T: URL %q was not blanked: %q", p, raw, href)
					}
				}
				if !strings.Contains(got.String(), `href=""`) {
					t.Errorf("%T: expected blank navigation links for %q", p, raw)
				}
			}
		}
		for _, raw := range []string{
			"/cities?cursor=%2f+%2B&amp;x=%3D#results",
			"cities/list?cursor=abc%2Fdef+%25", "?cursor=abc%3d", "#page:2",
			"https://example.test/cities?cursor=%2f+%2B&x=%3D", "http://example.test/?cursor=%2f",
		} {
			p := pagination.NewCursor([]int{1}, 1, raw, raw)
			got, err := p.Links(env)
			escaped := strings.ReplaceAll(raw, "&", "&amp;")
			if err != nil || p.NextPageURL() != raw || strings.Count(got.String(), `href="`+escaped+`"`) != 2 {
				t.Errorf("cursor %q not preserved in both links: %s (%v)", raw, got, err)
			}
		}
	}
}

func TestSimpleMaxIntHasNoNextPage(t *testing.T) {
	p := pagination.NewSimple([]int{1, 2}, 1, math.MaxInt)
	if p.HasMorePages() || !p.OnLastPage() || p.NextPageURL() != "" {
		t.Fatalf("has more %t, last %t, next %q", p.HasMorePages(), p.OnLastPage(), p.NextPageURL())
	}
	out, err := p.Links(goblade.New(pagination.Register()), pagination.Template("simple-default"))
	if err != nil || strings.Contains(out.String(), `rel="next"`) ||
		!strings.Contains(out.String(), `aria-disabled="true"><span>Next &raquo;</span>`) {
		t.Fatalf("next must render as disabled at MaxInt: %s (%v)", out, err)
	}
}
