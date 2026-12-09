package lexer

import (
	"bytes"
	"sort"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/span"
)

// CommentRange is one half-open byte range [Start, End) of a stripped comment
// in the original template source.
type CommentRange struct {
	Start, End int
}

// CommentMap maps byte offsets between comment-stripped source and the original
// template source using O(#comments) memory and O(log #comments) lookup.
type CommentMap struct {
	removed []CommentRange
	cum     []int
	origLen int
}

// Ranges returns the stripped comment byte ranges in the original source.
func (m *CommentMap) Ranges() []CommentRange {
	if m == nil {
		return nil
	}
	return m.removed
}

// OrigStart maps a stripped byte offset to the original byte where that byte
// begins (or origLen at EOF).
func (m *CommentMap) OrigStart(dst int) int {
	if m == nil {
		return dst
	}
	strippedLen := m.origLen - m.cum[len(m.removed)]
	if dst <= 0 {
		if len(m.removed) > 0 && m.removed[0].Start == 0 {
			return m.OrigStartClamped(0)
		}
		return 0
	}
	if dst >= strippedLen {
		return m.origLen
	}
	return m.OrigStartClamped(dst)
}

// OrigStartClamped assumes 0 <= dst < strippedLen.
func (m *CommentMap) OrigStartClamped(dst int) int {
	i := sort.Search(len(m.removed), func(i int) bool {
		return m.removed[i].Start-m.cum[i] > dst
	})
	return dst + m.cum[i]
}

// OrigEnd maps the exclusive end offset of a non-empty stripped span back to
// the original source (one byte past the last kept byte in the span).
func (m *CommentMap) OrigEnd(dst int) int {
	if m == nil {
		return dst
	}
	if dst <= 0 {
		return 0
	}
	strippedLen := m.origLen - m.cum[len(m.removed)]
	if dst > strippedLen {
		return m.origLen
	}
	return m.OrigStartClamped(dst-1) + 1
}

// Remap converts a span in the comment-stripped source back to original source
// byte offsets.
func (m *CommentMap) Remap(s span.Span) span.Span {
	if m == nil {
		return s
	}
	strippedLen := m.origLen - m.cum[len(m.removed)]
	st := min(max(s.Start, 0), strippedLen)
	en := min(max(s.End, 0), strippedLen)
	os := m.OrigStart(st)
	oe := os
	if en > st {
		oe = m.OrigEnd(en)
	}
	return span.Span{File: s.File, Start: os, End: oe}
}

// ToStripped maps an original source offset into the comment-stripped source.
func (m *CommentMap) ToStripped(orig int) int {
	if m == nil {
		return orig
	}
	if orig <= 0 {
		return 0
	}
	if orig >= m.origLen {
		return m.origLen - m.cum[len(m.removed)]
	}
	i := sort.Search(len(m.removed), func(i int) bool {
		return m.removed[i].End > orig
	})
	if i < len(m.removed) && orig >= m.removed[i].Start {
		return m.removed[i].Start - m.cum[i]
	}
	return orig - m.cum[i]
}

// StripSlice returns src[start:end] with any stripped comment ranges omitted.
func (m *CommentMap) StripSlice(src string, start, end int) string {
	start = min(max(start, 0), len(src))
	end = min(max(end, start), len(src))
	if m == nil || start == end {
		return src[start:end]
	}
	i := sort.Search(len(m.removed), func(i int) bool {
		return m.removed[i].End > start
	})
	if i >= len(m.removed) || m.removed[i].Start >= end {
		return src[start:end]
	}
	var out strings.Builder
	cur := start
	for ; i < len(m.removed) && m.removed[i].Start < end; i++ {
		if m.removed[i].Start > cur {
			out.WriteString(src[cur:m.removed[i].Start])
		}
		if m.removed[i].End > cur {
			cur = m.removed[i].End
		}
	}
	if cur < end {
		out.WriteString(src[cur:end])
	}
	return out.String()
}

// StripComments removes closed Blade comments outside raw @verbatim, @php, and
// @code blocks before tags, directives, and echoes are scanned, matching
// Laravel's compileComments phase order. When no comments are removed,
// cmap is nil and stripped equals source.
func StripComments(file span.FileID, source string, mode Mode, maxBytes int) (stripped string, cmap *CommentMap, diagnostics []ast.Diagnostic) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxSourceBytes
	}
	if len(source) > maxBytes {
		return "", nil, []ast.Diagnostic{{Span: span.Span{File: file}, Message: "template source limit exceeded", Limit: true}}
	}
	if !strings.Contains(source, "{{--") {
		return source, nil, nil
	}

	l := scan{file: file, source: source, mask: []byte(source), mode: mode}
	l.raw("verbatim", Verbatim)
	l.raw("php", PHP)
	if mode == TemplateMode {
		l.raw("code", Code)
	}

	var removed []CommentRange
	for i := 0; i < len(l.mask); {
		n := bytes.Index(l.mask[i:], []byte("{{--"))
		if n < 0 {
			break
		}
		start := i + n
		end := BladeCommentEnd(l.mask, start)
		if end < 0 {
			diagnostics = append(diagnostics, ast.Diagnostic{
				Span:    span.Span{File: file, Start: start, End: start + 4},
				Message: "unclosed Blade comment",
			})
			break
		}
		removed = append(removed, CommentRange{Start: start, End: end})
		i = end
	}
	if len(removed) == 0 {
		return source, nil, diagnostics
	}

	cum := make([]int, len(removed)+1)
	for i, r := range removed {
		cum[i+1] = cum[i] + (r.End - r.Start)
	}
	keepLen := len(source) - cum[len(removed)]
	var buf strings.Builder
	buf.Grow(keepLen)
	cursor := 0
	for _, r := range removed {
		buf.WriteString(source[cursor:r.Start])
		cursor = r.End
	}
	buf.WriteString(source[cursor:])

	return buf.String(), &CommentMap{removed: removed, cum: cum, origLen: len(source)}, diagnostics
}
