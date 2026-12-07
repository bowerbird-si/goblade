package lexer

import (
	"bytes"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/span"
)

// StripComments removes closed Blade comments outside raw @verbatim, @php, and
// @code blocks before tags, directives, and echoes are scanned, matching
// Laravel's compileComments phase order. When no comments are removed,
// origStart and origEnd are nil and stripped equals source.
func StripComments(file span.FileID, source string, mode Mode, maxBytes int) (stripped string, origStart, origEnd []int, diagnostics []ast.Diagnostic) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxSourceBytes
	}
	if len(source) > maxBytes {
		return "", nil, nil, []ast.Diagnostic{{Span: span.Span{File: file}, Message: "template source limit exceeded", Limit: true}}
	}
	if !strings.Contains(source, "{{--") {
		return source, nil, nil, nil
	}

	l := scan{file: file, source: source, mask: []byte(source), mode: mode}
	l.raw("verbatim", Verbatim)
	l.raw("php", PHP)
	if mode == TemplateMode {
		l.raw("code", Code)
	}

	type spanRange struct{ start, end int }
	var removed []spanRange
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
		removed = append(removed, spanRange{start, end})
		i = end
	}
	if len(removed) == 0 {
		return source, nil, nil, diagnostics
	}

	totalRemoved := 0
	for _, r := range removed {
		totalRemoved += r.end - r.start
	}
	keepLen := len(source) - totalRemoved
	buf := make([]byte, 0, keepLen)
	origStart = make([]int, keepLen+1)
	origEnd = make([]int, keepLen+1)

	cursor := 0
	for _, r := range removed {
		for src := cursor; src < r.start; src++ {
			dst := len(buf)
			buf = append(buf, source[src])
			origStart[dst] = src
			origEnd[dst+1] = src + 1
		}
		cursor = r.end
	}
	for src := cursor; src < len(source); src++ {
		dst := len(buf)
		buf = append(buf, source[src])
		origStart[dst] = src
		origEnd[dst+1] = src + 1
	}
	origStart[len(buf)] = len(source)
	if len(buf) == 0 {
		origEnd[0] = 0
	}
	return string(buf), origStart, origEnd, diagnostics
}
