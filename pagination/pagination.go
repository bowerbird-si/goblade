// Package pagination renders Laravel-style pagination links in Goblade.
package pagination

import (
	"iter"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	lp "go.laravel.com/pagination"
)

// Query is one ordered query argument, for example Query{"filter", "new"}.
type Query struct{ Key, Value string }

type settings struct {
	path, pageName, view string
	query                []Query
	side                 int
}

// Option configures a paginator view, for example WithView("bootstrap-5").
type Option func(*settings)

// WithPath sets the URL path, for example WithPath("/search?lang=en#results").
// This option applies to the standalone numbered constructors.
func WithPath(path string) Option { return func(s *settings) { s.path = path } }

// WithPageName sets the standalone page query key, for example WithPageName("city_page").
func WithPageName(name string) Option { return func(s *settings) { s.pageName = name } }

// WithQuery appends ordered standalone URL arguments, for example WithQuery(Query{"q", "green tea"}).
func WithQuery(args ...Query) Option {
	args = slices.Clone(args)
	return func(s *settings) { s.query = append(s.query, args...) }
}

// WithView sets the default template, for example WithView("simple-bootstrap-5").
func WithView(view string) Option { return func(s *settings) { s.view = view } }

// WithSide sets the number of neighboring pages, for example WithSide(1).
// Only length-aware views use this option.
func WithSide(side int) Option { return func(s *settings) { s.side = clampSide(side) } }

func configure(opts []Option) settings {
	s := settings{path: "/", pageName: "page", side: 3}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

func (s settings) numberedURL() func(int) string {
	path, fragment, hasFragment := strings.Cut(s.path, "#")
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	var prefix strings.Builder
	prefix.WriteString(path)
	prefix.WriteString(separator)
	for _, arg := range s.query {
		if arg.Key != s.pageName {
			prefix.WriteString(escapeQuery(arg.Key) + "=" + escapeQuery(arg.Value) + "&")
		}
	}
	prefix.WriteString(escapeQuery(s.pageName) + "=")
	suffix := ""
	if hasFragment {
		suffix = "#" + fragment
	}
	base := prefix.String()
	return func(page int) string { return base + strconv.Itoa(max(page, 1)) + suffix }
}

func escapeQuery(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

type pageItems struct {
	items   []any
	perPage int
	view    string
}

func collect[T any](items []T) []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item
	}
	return out
}

// Items returns a copy of the page's items, for example p.Items().
func (p pageItems) Items() []any { return slices.Clone(p.items) }

// All iterates over the page's items without copying, for example
// for item := range p.All() { use(item) }.
func (p pageItems) All() iter.Seq[any] { return slices.Values(p.items) }

// Count returns the number of items on this page, for example p.Count().
func (p pageItems) Count() int { return len(p.items) }

// PerPage returns the requested page size, for example p.PerPage().
func (p pageItems) PerPage() int { return p.perPage }

type numbered struct {
	pageItems
	page int
	url  func(int) string
	more bool
}

// CurrentPage returns the requested page, for example p.CurrentPage().
func (p numbered) CurrentPage() int { return p.page }

// OnFirstPage reports whether the page number is one, for example p.OnFirstPage().
func (p numbered) OnFirstPage() bool { return p.page == 1 }

// HasMorePages reports whether another page exists, for example p.HasMorePages().
func (p numbered) HasMorePages() bool { return p.more }

// HasPages reports whether another or a previous page exists, for example p.HasPages().
func (p numbered) HasPages() bool { return !p.OnFirstPage() || p.more }

// OnLastPage reports whether there is no next page, for example p.OnLastPage().
func (p numbered) OnLastPage() bool { return !p.more }

// URL builds a link to a page, for example p.URL(2). Numbers below one link to page one.
func (p numbered) URL(page int) string { return p.url(max(page, 1)) }

// PreviousPageURL returns the previous link, or the empty string if none.
func (p numbered) PreviousPageURL() string {
	if p.OnFirstPage() {
		return ""
	}
	return p.URL(p.page - 1)
}

// NextPageURL returns the next link, or the empty string if none.
func (p numbered) NextPageURL() string {
	if !p.more || p.page == math.MaxInt {
		return ""
	}
	return p.URL(p.page + 1)
}

// FirstItem returns the first item's one-based offset, or nil on an empty page.
func (p numbered) FirstItem() *int {
	if p.Count() == 0 {
		return nil
	}
	offset := math.MaxInt
	if p.page-1 <= (math.MaxInt-1)/p.perPage {
		offset = (p.page-1)*p.perPage + 1
	}
	return &offset
}

// LastItem returns the last item's one-based offset, or nil on an empty page.
func (p numbered) LastItem() *int {
	first := p.FirstItem()
	if first == nil {
		return nil
	}
	last := *first + min(math.MaxInt-*first, p.Count()-1)
	return &last
}

// GetURLRange returns the inclusive ordered page range, for example p.GetURLRange(3, 1).
// Passing the larger value first yields descending order.
func (p numbered) GetURLRange(first, last int) PageRange {
	return PageRange{first: first, last: last, url: p.URL}
}

// LengthAwareView exposes numbered pages and their total.
type LengthAwareView struct {
	numbered
	total, last, side int
}

// NewLengthAware wraps an already sliced numbered page, for example NewLengthAware([]int{1}, 10, 1, 1).
func NewLengthAware[T any](items []T, total, perPage, currentPage int, opts ...Option) *LengthAwareView {
	s := configure(opts)
	return newLengthAware(items, total, perPage, currentPage, s.numberedURL(), s)
}

func newLengthAware[T any](items []T, total, perPage, page int, url func(int) string, s settings) *LengthAwareView {
	total, perPage, page = max(0, total), max(1, perPage), max(1, page)
	last := 1
	if total > 0 {
		last = 1 + (total-1)/perPage
	}
	return &LengthAwareView{numbered{pageItems{collect(items), perPage, s.view}, page, url, page < last}, total, last, s.side}
}

// FromPaginator adapts a Laravel for Go length-aware page, retaining its URLs.
func FromPaginator[T any](p *lp.Paginator[T], opts ...Option) *LengthAwareView {
	if p == nil {
		return NewLengthAware([]T(nil), 0, 1, 1, opts...)
	}
	return newLengthAware(p.Items(), p.Total(), p.PerPage(), p.CurrentPage(), p.URL, configure(opts))
}

// Total returns the number of results across all pages, for example p.Total().
func (p LengthAwareView) Total() int { return p.total }

// LastPage returns the number of the final page, for example p.LastPage().
func (p LengthAwareView) LastPage() int { return p.last }

// OnEachSide returns a copy with the given window size, for example p.OnEachSide(1).
func (p LengthAwareView) OnEachSide(side int) *LengthAwareView {
	p.side = clampSide(side)
	return &p
}

func clampSide(side int) int { return min(max(0, side), 1_000) }

// SimpleView exposes previous and next links without total or numbered windows.
type SimpleView struct{ numbered }

// NewSimple accepts a fetched page with up to one lookahead item, for example NewSimple([]int{1, 2, 3}, 2, 1).
// The lookahead item is not exposed as a result.
func NewSimple[T any](fetched []T, perPage, currentPage int, opts ...Option) *SimpleView {
	s := configure(opts)
	perPage = max(1, perPage)
	return newSimple(fetched[:min(len(fetched), perPage)], perPage, currentPage, len(fetched) > perPage, s.numberedURL(), s)
}

func newSimple[T any](items []T, perPage, page int, more bool, url func(int) string, s settings) *SimpleView {
	return &SimpleView{numbered{pageItems{collect(items), max(perPage, 1), s.view}, max(page, 1), url, more && page < math.MaxInt}}
}

// FromSimplePaginator adapts a Laravel for Go simple page without inventing a total.
func FromSimplePaginator[T any](p *lp.SimplePaginator[T], opts ...Option) *SimpleView {
	if p == nil {
		return NewSimple([]T(nil), 1, 1, opts...)
	}
	return newSimple(p.Items(), p.PerPage(), p.CurrentPage(), p.HasMorePages(), p.URL, configure(opts))
}

// CursorView exposes cursor links without page numbers.
type CursorView struct {
	pageItems
	previous, next string
}

// NewCursor wraps a page and its opaque links, for example NewCursor([]int{1}, 1, "", "/?cursor=abc").
func NewCursor[T any](items []T, perPage int, previous, next string, opts ...Option) *CursorView {
	return &CursorView{pageItems{collect(items), max(perPage, 1), configure(opts).view}, previous, next}
}

// FromCursorPaginator adapts a Laravel for Go cursor page without decoding or rewriting URLs.
func FromCursorPaginator[T any](p *lp.CursorPaginator[T], opts ...Option) *CursorView {
	if p == nil {
		return NewCursor([]T(nil), 1, "", "", opts...)
	}
	return NewCursor(p.Items(), p.PerPage(), p.PreviousPageURL(), p.NextPageURL(), opts...)
}

// PreviousPageURL returns the previous cursor link, or the empty string if none.
func (p CursorView) PreviousPageURL() string { return p.previous }

// NextPageURL returns the next cursor link, or the empty string if none.
func (p CursorView) NextPageURL() string { return p.next }

// OnFirstPage reports whether there is no previous cursor.
func (p CursorView) OnFirstPage() bool { return p.previous == "" }

// OnLastPage reports whether there is no next cursor.
func (p CursorView) OnLastPage() bool { return p.next == "" }

// HasMorePages reports whether the next cursor is present.
func (p CursorView) HasMorePages() bool { return !p.OnLastPage() }

// HasPages reports whether a previous or next cursor is present.
func (p CursorView) HasPages() bool { return !p.OnFirstPage() || p.HasMorePages() }
