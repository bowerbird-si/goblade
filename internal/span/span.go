// Package span locates original template bytes in diagnostics.
package span

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// FileID identifies a file within one SourceMap.
type FileID int

// Span is a half-open UTF-8 byte range in File.
type Span struct {
	// File is the source identifier.
	File FileID
	// Start and End are the inclusive start and exclusive end byte offsets.
	Start, End int
}

// Slice returns the original spelling, or an empty string for an invalid range.
func (s Span) Slice(source string) string {
	if s.Start < 0 || s.End < s.Start || s.End > len(source) {
		return ""
	}
	return source[s.Start:s.End]
}

// Location is the resolved start of a span.
type Location struct {
	// File is the source's diagnostic name.
	File string
	// Line and Col are one-based. Col counts Unicode scalar values.
	Line, Col int
	// Snippet shows the source line and a caret.
	Snippet string
}

type file struct {
	name, source string
	starts       []int
}

// SourceMap indexes immutable source strings. Its zero value is empty.
type SourceMap struct{ files []file }

// Add registers a source and returns its identifier.
func (m *SourceMap) Add(name, source string) FileID {
	f := file{name: name, source: source, starts: []int{0}}
	for i := 0; i < len(source); i++ {
		switch source[i] {
		case '\r':
			if i+1 < len(source) && source[i+1] == '\n' {
				i++
			}
			fallthrough
		case '\n':
			f.starts = append(f.starts, i+1)
		}
	}
	m.files = append(m.files, f)
	return FileID(len(m.files))
}

// Resolve resolves the span start. An invalid file or offset returns the zero Location.
func (m *SourceMap) Resolve(s Span) Location {
	if s.File <= 0 || int(s.File) > len(m.files) {
		return Location{}
	}
	f := m.files[s.File-1]
	if s.Start < 0 || s.Start > len(f.source) {
		return Location{}
	}
	i := sort.SearchInts(f.starts, s.Start+1) - 1
	line := f.source[f.starts[i]:]
	if j := strings.IndexAny(line, "\r\n"); j >= 0 {
		line = line[:j]
	}
	prefix := f.source[f.starts[i]:s.Start]
	pad := strings.Map(func(r rune) rune {
		if r == '\t' {
			return r
		}
		return ' '
	}, prefix)
	return Location{File: f.name, Line: i + 1, Col: utf8.RuneCountInString(prefix) + 1, Snippet: line + "\n" + pad + "^"}
}
