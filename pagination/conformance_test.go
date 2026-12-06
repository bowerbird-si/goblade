package pagination

import (
	"bufio"
	"encoding/json"
	"iter"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/testfixture"
)

type fixtureWire struct {
	Items           []map[string]any `json:"data"`
	Total           *int             `json:"total"`
	Page            *int             `json:"current_page"`
	PerPage         int              `json:"per_page"`
	FirstPageURL    string           `json:"first_page_url"`
	NextPageURL     string           `json:"next_page_url"`
	PreviousPageURL string           `json:"prev_page_url"`
}

type fixture struct {
	Name     string
	View     string
	Wire     fixtureWire
	Side     *int
	Data     json.RawMessage
	HTML     string
	Expected map[string]any
}

type fixtureView interface {
	Items() []any
	All() iter.Seq[any]
	Count() int
	PerPage() int
	HasPages() bool
	HasMorePages() bool
	OnFirstPage() bool
	OnLastPage() bool
	PreviousPageURL() string
	NextPageURL() string
	Links(*goblade.Environment, ...RenderOption) (goblade.HTML, error)
}

type fixtureNumbered interface {
	URL(int) string
	GetURLRange(int, int) PageRange
	FirstItem() *int
	LastItem() *int
	CurrentPage() int
}

func (f fixture) paginator(t *testing.T) fixtureView {
	t.Helper()
	w := f.Wire
	if w.Page == nil {
		return NewCursor(w.Items, w.PerPage, w.PreviousPageURL, w.NextPageURL)
	}
	// The PHP wire carries the query and page name inside first_page_url.
	raw, fragment, hasFragment := strings.Cut(w.FirstPageURL, "#")
	if hasFragment {
		fragment = "#" + fragment
	}
	i := strings.LastIndexByte(raw, '=')
	if i < 0 {
		t.Fatal("wire has no page parameter")
	}
	url := func(page int) string { return raw[:i+1] + strconv.Itoa(max(page, 1)) + fragment }
	s := configure(nil)
	if f.Side != nil {
		s.side = *f.Side
	}
	if w.Total != nil {
		return newLengthAware(w.Items, *w.Total, w.PerPage, *w.Page, url, s)
	}
	return newSimple(w.Items, w.PerPage, *w.Page, w.NextPageURL != "", url, s)
}

func TestConformance(t *testing.T) {
	stock := goblade.New(Register())
	for _, suite := range []struct {
		file  string
		count int
	}{{"html.jsonl", 46}, {"methods.jsonl", 332}, {"render.jsonl", 135}} {
		t.Run(suite.file, func(t *testing.T) {
			file := testfixture.Path(t, "../../oxblade/conformance", "pagination", suite.file)
			in, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			scan := bufio.NewScanner(in)
			scan.Buffer(make([]byte, 4096), 1<<20)
			n := 0
			for scan.Scan() {
				n++
				var f fixture
				if err := json.Unmarshal(scan.Bytes(), &f); err != nil {
					t.Fatal(err)
				}
				t.Run(f.Name, func(t *testing.T) {
					p := f.paginator(t)
					if f.Expected != nil {
						assertMethods(t, p, f.Expected)
						return
					}
					env := stock
					if strings.HasPrefix(f.Name, "override/") {
						env = goblade.New(Register(overrideFixture(t, filepath.Dir(file))))
					}
					data := map[string]any{
						"aria_current": func(active bool) goblade.HTML {
							if active {
								return goblade.TrustedHTML(` aria-current="page" `)
							}
							return goblade.HTML{}
						},
					}
					if len(f.Data) > 0 && f.Data[0] == '{' {
						if err := json.Unmarshal(f.Data, &data); err != nil {
							t.Fatal(err)
						}
					}
					got, err := p.Links(env, Template(f.View), Data(data))
					if err != nil {
						t.Fatal(err)
					}
					assertHTML(t, got.String(), f.HTML)
				})
			}
			if err := scan.Err(); err != nil {
				t.Fatal(err)
			}
			if n != suite.count {
				t.Fatalf("replayed %d cases, want %d", n, suite.count)
			}
		})
	}
}

func overrideFixture(t *testing.T, dir string) goblade.Loader {
	t.Helper()
	out := map[string]string{}
	for _, name := range []string{"tailwind", "simple-tailwind"} {
		b, err := os.ReadFile(filepath.Join(dir, "views", "vendor", "pagination", name+".blade.html"))
		if err != nil {
			t.Fatal(err)
		}
		// Lower differences in the fixture engine's expression dialect.
		text := strings.NewReplacer(
			"paginator.has_more_pages()", "paginator.HasMorePages()",
			"paginator.next_page_url()", "paginator.NextPageURL()",
			"paginator.current_page()", "paginator.CurrentPage()",
			"element.is_gap()", "element.IsGap()", "element.pages()", "element.Pages()",
			"(index, element)", "index, element", "(page, url)", "page, url",
			`@if (page == paginator.current_page()) aria-current="page" @endif`,
			`{!! aria_current(page == paginator.CurrentPage()) !!}`,
		).Replace(string(b))
		out["pagination::"+name] = text
	}
	return goblade.MemoryLoader(out)
}

func assertHTML(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		i := 0
		for i < min(len(got), len(want)) && got[i] == want[i] {
			i++
		}
		t.Fatalf("byte %d\n got: %q\nwant: %q", i, got[max(0, i-25):min(len(got), i+95)], want[max(0, i-25):min(len(want), i+95)])
	}
}

func assertMethods(t *testing.T, p fixtureView, want map[string]any) {
	t.Helper()
	nilURL := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	got := map[string]any{
		"items": p.Items(), "iterated": append([]any{}, slices.Collect(p.All())...), "count": p.Count(), "per_page": p.PerPage(),
		"has_pages": p.HasPages(), "has_more_pages": p.HasMorePages(),
		"on_first_page": p.OnFirstPage(), "on_last_page": p.OnLastPage(),
		"previous_page_url": nilURL(p.PreviousPageURL()), "next_page_url": nilURL(p.NextPageURL()),
		"total": nil, "last_page": nil, "current_page": nil, "first_item": nil, "last_item": nil,
		"urls": make([]any, 4), "ranges": make([]any, 3), "elements": []any{},
	}
	toMap := func(links PageRange) any {
		out := map[int]string{}
		for page, link := range links.All() {
			out[page] = link
		}
		if len(out) == 1 && links.first == 0 {
			return []string{out[0]}
		}
		return out
	}
	if n, ok := p.(fixtureNumbered); ok {
		got["current_page"], got["first_item"], got["last_item"] = n.CurrentPage(), n.FirstItem(), n.LastItem()
		got["urls"] = []string{n.URL(-2), n.URL(0), n.URL(1), n.URL(23)}
		got["ranges"] = []any{toMap(n.GetURLRange(1, 3)), toMap(n.GetURLRange(3, 1)), toMap(n.GetURLRange(0, 0))}
		var order []int
		for page := range n.GetURLRange(3, 1).All() {
			order = append(order, page)
		}
		if !reflect.DeepEqual(order, []int{3, 2, 1}) {
			t.Fatalf("descending range order: %v", order)
		}
	}
	if n, ok := p.(*LengthAwareView); ok {
		got["total"], got["last_page"] = n.Total(), n.LastPage()
		el := map[int]any{}
		for k, e := range n.Elements() {
			if e.IsGap() {
				el[k] = "..."
			} else {
				el[k] = toMap(e.Pages())
			}
		}
		got["elements"] = el
		if len(el) == 1 || len(el) == 5 {
			list := make([]any, len(el))
			for i := range list {
				list[i] = el[i]
			}
			got["elements"] = list
		}
	}
	for key, val := range want {
		a, err := json.Marshal(got[key])
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(val)
		if err != nil {
			t.Fatal(err)
		}
		if string(a) != string(b) {
			t.Errorf("%s:\n got %s\nwant %s", key, a, b)
		}
	}
}
