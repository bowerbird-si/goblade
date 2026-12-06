package pagination

import (
	"iter"
	"math"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

// PageRange holds an inclusive, lazily generated range of page links. Iterate
// with for page, url := range pages.All(), or with Goblade's @foreach.
type PageRange struct {
	first, last int
	url         func(int) string
}

// Len returns the number of links, capped at the largest int.
func (r PageRange) Len() int {
	if r.url == nil {
		return 0
	}
	n := uint(max(r.first, r.last)) - uint(min(r.first, r.last))
	return int(min(n, math.MaxInt-1)) + 1
}

func (r PageRange) page(i int) int {
	if r.first <= r.last {
		return r.first + i
	}
	return r.first - i
}

// All iterates over an inclusive page range in the requested direction.
func (r PageRange) All() iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		for i := range r.Len() {
			page := r.page(i)
			if !yield(page, r.url(page)) {
				return
			}
		}
	}
}

// At implements ordered template iteration for the link at position i.
func (r PageRange) At(i int) (value.Value, value.Value) {
	page := r.page(i)
	return value.Wrap(page), value.Wrap(r.url(page))
}

// Lookup implements template indexing by page number.
func (r PageRange) Lookup(key value.Value, b *budget.Budget) (value.Value, bool, error) {
	if err := b.ChargeWork(1); err != nil {
		return value.Value{}, false, err
	}
	page, ok := key.Unwrap().(int)
	if !ok || r.url == nil || page < min(r.first, r.last) || page > max(r.first, r.last) {
		return value.Value{}, false, nil
	}
	return value.Wrap(r.url(page)), true, nil
}

// Element is an ellipsis or a contiguous named window of page links.
type Element struct {
	pages PageRange
	gap   bool
}

// IsGap reports whether to display an ellipsis instead of links.
func (e Element) IsGap() bool { return e.gap }

// Pages returns the links for an element, empty for an ellipsis.
func (e Element) Pages() PageRange { return e.pages }

// Elements returns the Laravel URL windows under their original numeric keys.
// The keys represent the start, gap, middle, gap, and end, in that order.
func (p LengthAwareView) Elements() map[int]Element {
	block := func(first, last int) Element { return Element{pages: p.GetURLRange(first, last)} }
	gap := Element{gap: true}
	current, last, side := p.page, p.last, p.side
	if last < 2*side+8 {
		return map[int]Element{0: block(1, last)}
	}
	window := side + 4
	switch {
	case current <= window:
		return map[int]Element{0: block(1, window+side), 3: gap, 4: block(last-1, last)}
	case current > last-window:
		return map[int]Element{0: block(1, 2), 3: gap, 4: block(last-(window+side-1), last)}
	default:
		return map[int]Element{0: block(1, 2), 1: gap, 2: block(current-side, current+side), 3: gap, 4: block(last-1, last)}
	}
}
