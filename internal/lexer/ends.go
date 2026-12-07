package lexer

import (
	"bytes"
	"github.com/bowerbird-si/goblade/internal/span"
)

func quote(b byte) bool { return b == '\'' || b == '"' || b == '`' }

// QuoteEnd finds a closing quote, respecting escapes except in Go raw strings.
func QuoteEnd(s []byte, i int, php bool) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch {
		case s[j] == q:
			return j
		case s[j] == '\\' && (q != '`' || php):
			j++
		case !php && q != '`' && (s[j] == '\n' || s[j] == '\r'):
			return -1
		}
	}
	return -1
}

// BladeCommentEnd returns the byte after a Blade comment, or -1 if unclosed.
func BladeCommentEnd(s []byte, start int) int {
	if j := bytes.Index(s[start+4:], []byte("--}}")); j >= 0 {
		return start + 8 + j
	}
	return -1
}

func commentEnd(s []byte, i int, php bool) int {
	if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
		if j := bytes.Index(s[i+2:], []byte("*/")); j >= 0 {
			return i + j + 4
		}
		return len(s)
	}
	if php && s[i] == '#' && at(s, i+1) != '[' || s[i] == '/' && at(s, i+1) == '/' {
		if j := bytes.IndexAny(s[i:], "\r\n"); j >= 0 {
			return i + j
		}
		return len(s)
	}
	return i
}

func quoteIndex(b byte) int {
	switch b {
	case '\'':
		return 0
	case '"':
		return 1
	case '`':
		return 2
	default:
		return -1
	}
}

func codeEnd(s []byte, body int, close string) int {
	var unclosed [3]bool
	for i := body; i < len(s); i++ {
		if s[i] == '\n' || s[i] == '\r' {
			// Single- and double-quoted literals in @code cannot cross lines,
			// so an unclosed quote on an earlier line only applies to that line.
			unclosed[0], unclosed[1] = false, false
			continue
		}
		if s[i] == '@' && asciiEqual(s[i:], close) &&
			!word(at(s, i-1)) && at(s, i-1) != '@' && !word(at(s, i+len(close))) {
			return i
		}
		if qi := quoteIndex(s[i]); qi >= 0 {
			if unclosed[qi] {
				continue
			}
			if j := QuoteEnd(s, i, false); j >= 0 {
				if (unclosed[0] || unclosed[1]) && bytes.IndexAny(s[i:j+1], "\r\n") >= 0 {
					unclosed[0], unclosed[1] = false, false
				}
				i = j
			} else {
				unclosed[qi] = true
			}
		} else if bytes.HasPrefix(s[i:], []byte("{{--")) {
			if j := BladeCommentEnd(s, i); j >= 0 {
				if (unclosed[0] || unclosed[1]) && bytes.IndexAny(s[i:j], "\r\n") >= 0 {
					unclosed[0], unclosed[1] = false, false
				}
				i = j - 1
			} else {
				return -1
			}
		} else if j := commentEnd(s, i, false); j > i {
			if (unclosed[0] || unclosed[1]) && bytes.IndexAny(s[i:j], "\r\n") >= 0 {
				unclosed[0], unclosed[1] = false, false
			}
			i = j - 1
		}
	}
	return -1
}

func phpEnd(s []byte, body int) int {
	var unclosed [3]bool
	for i := body; i < len(s); i++ {
		if s[i] == '?' && at(s, i+1) == '>' {
			return i
		}
		if qi := quoteIndex(s[i]); qi >= 0 {
			if unclosed[qi] {
				continue
			}
			if j := QuoteEnd(s, i, true); j >= 0 {
				i = j
			} else {
				unclosed[qi] = true
			}
		} else if bytes.HasPrefix(s[i:], []byte("/*")) {
			i = commentEnd(s, i, true) - 1
		}
	}
	return -1
}

func closer(b byte) byte {
	switch b {
	case '(':
		return ')'
	case '[':
		return ']'
	case '{':
		return '}'
	}
	return 0
}

type tailResult struct {
	end   int
	close byte
}

type groupFrame struct {
	open  int
	jumps []int
}

// Cache each inner group and post-jump suffix scan (including failed groups)
// so distinct groups jumping to the same comment/quote boundary never rescan
// an unclosed suffix in quadratic time.
func (r *EchoReader) groupEnd(start int, php bool) int {
	idx := 0
	if php {
		idx = 1
	}
	if r.groups[idx] == nil {
		r.groups[idx] = make(map[int]int)
		r.groupTails[idx] = make(map[int]tailResult)
	}
	s, cache, tails := r.source, r.groups[idx], r.groupTails[idx]
	if end, ok := cache[start]; ok {
		return end
	}
	fail := func(stack []groupFrame) int {
		for _, f := range stack {
			cache[f.open] = -1
			for _, jp := range f.jumps {
				tails[jp] = tailResult{end: -1}
			}
		}
		return -1
	}
	stack := []groupFrame{{open: start}}
	for i := start + 1; i < len(s); {
		if len(tails) > 0 {
			if res, ok := tails[i]; ok {
				if res.end < 0 {
					return fail(stack)
				}
				top := &stack[len(stack)-1]
				for _, jp := range top.jumps {
					tails[jp] = res
				}
				if closer(s[top.open]) != res.close {
					cache[top.open] = -1
					return fail(stack[:len(stack)-1])
				}
				cache[top.open] = res.end
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					return res.end
				}
				i = res.end + 1
				stack[len(stack)-1].jumps = append(stack[len(stack)-1].jumps, i)
				continue
			}
		}
		b := s[i]
		if quote(b) {
			j := r.quoteEnd(i, php)
			if j < 0 {
				return fail(stack)
			}
			i = j + 1
			stack[len(stack)-1].jumps = append(stack[len(stack)-1].jumps, i)
			continue
		}
		if j := r.commentEnd(i, php); j > i {
			i = j
			stack[len(stack)-1].jumps = append(stack[len(stack)-1].jumps, i)
			continue
		}
		if closer(b) != 0 {
			if end, ok := cache[i]; ok {
				if end < 0 {
					return fail(stack)
				}
				i = end + 1
				stack[len(stack)-1].jumps = append(stack[len(stack)-1].jumps, i)
				continue
			}
			stack = append(stack, groupFrame{open: i})
			i++
			continue
		}
		if b == ')' || b == ']' || b == '}' {
			res := tailResult{end: i, close: b}
			top := &stack[len(stack)-1]
			for _, jp := range top.jumps {
				tails[jp] = res
			}
			if closer(s[top.open]) != b {
				cache[top.open] = -1
				return fail(stack[:len(stack)-1])
			}
			cache[top.open] = i
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return i
			}
			i++
			stack[len(stack)-1].jumps = append(stack[len(stack)-1].jumps, i)
			continue
		}
		i++
	}
	return fail(stack)
}

func (r *EchoReader) echoEnd(body int, close string) int {
	s := r.source
	memo := r.suffix[close]
	var jumps []int
	end := -1
	for i := body; i < len(s); {
		if len(memo) > 0 {
			if cached, ok := memo[i]; ok {
				end = cached
				break
			}
		}
		if asciiEqual(s[i:], close) {
			end = i
			break
		}
		j := i
		if quote(s[i]) {
			j = r.quoteEnd(i, false)
			if j < 0 {
				break
			}
			j++
		} else if comment := r.commentEnd(i, false); comment > i {
			j = comment
		} else if n, _, _ := echoDelim(s[i:]); n > 0 {
			break
		} else if closer(s[i]) != 0 {
			j = r.groupEnd(i, false)
			if j < 0 {
				break
			}
			j++
		}
		if j > i {
			// A later candidate can reach this same tail after skipping
			// a different group, quote or comment. Ordinary text cannot
			// hide another opener, so only memoize the jump boundaries.
			jumps = append(jumps, j)
			i = j
		} else {
			i++
		}
	}
	if len(jumps) > 0 {
		memo = r.suffix[close]
		if memo == nil {
			memo = make(map[int]int)
			r.suffix[close] = memo
		}
		for _, j := range jumps {
			memo[j] = end
		}
	}
	return end
}

type delimiterEnds struct {
	from, next, last int
	init             bool
}

// EchoReader reuses delimiter lookahead for a single source. Read and
// AttributeQuoteEnd should be called in source order for literal echoes.
type EchoReader struct {
	source     []byte
	mode       Mode
	groups     [2]map[int]int
	groupTails [2]map[int]tailResult
	suffix     map[string]map[int]int
	closers    map[string]delimiterEnds
	quotes     map[byte]map[int]int
	comments   map[int]int
	attrDead   [3][]bool
}

// NewEchoReader prepares a reusable scanner for attribute or template echoes.
func NewEchoReader(source []byte, mode Mode) *EchoReader {
	return &EchoReader{source: source, mode: mode,
		suffix: make(map[string]map[int]int), closers: make(map[string]delimiterEnds)}
}

func (r *EchoReader) quoteEnd(start int, php bool) int {
	if php {
		return QuoteEnd(r.source, start, true)
	}
	s := r.source
	q := s[start]
	ends := r.quotes[q]
	if ends == nil {
		ends = make(map[int]int)
		// Read backward so an escaped quote has the correct end even
		// when recovery restarts inside a previously scanned string.
		next, afterNext := -1, -1
		for i := len(s) - 1; i >= 0; i-- {
			end := next
			switch {
			case s[i] == q:
				ends[i] = next
				end = i
			case q != '`' && s[i] == '\\':
				end = afterNext
			case q != '`' && (s[i] == '\n' || s[i] == '\r'):
				end = -1
			}
			afterNext, next = next, end
		}
		if r.quotes == nil {
			r.quotes = make(map[byte]map[int]int)
		}
		r.quotes[q] = ends
	}
	return ends[start]
}

// commentEnd returns start for ordinary text and len(source) for an unclosed
// comment. Index all comment starts once, including starts inside comments.
func (r *EchoReader) commentEnd(start int, php bool) int {
	s := r.source
	if php {
		return commentEnd(s, start, true)
	}
	if start+1 >= len(s) {
		return start
	}
	b0, b1 := s[start], s[start+1]
	isComment := (b0 == '/' && (b1 == '/' || b1 == '*')) ||
		(b0 == '{' && start+3 < len(s) && b1 == '{' && s[start+2] == '-' && s[start+3] == '-')
	if !isComment {
		return start
	}
	if r.comments == nil {
		r.comments = make(map[int]int)
		blade, block, line := len(s), len(s), len(s)
		for i := len(s) - 1; i >= 0; i-- {
			// Closers start after the entire opener, not within it.
			if i+8 <= len(s) && s[i+4] == '-' && s[i+5] == '-' && s[i+6] == '}' && s[i+7] == '}' {
				blade = i + 8
			}
			if i+4 <= len(s) && s[i+2] == '*' && s[i+3] == '/' {
				block = i + 4
			}
			switch s[i] {
			case '{':
				if i+3 < len(s) && s[i+1] == '{' && s[i+2] == '-' && s[i+3] == '-' {
					r.comments[i] = blade
				}
			case '/':
				if i+1 < len(s) {
					if s[i+1] == '*' {
						r.comments[i] = block
					} else if s[i+1] == '/' {
						r.comments[i] = line
					}
				}
			case '\n', '\r':
				line = i
			}
		}
	}
	return r.comments[start]
}

// tagEnd locates the closing > of a component tag.
func (r *EchoReader) tagEnd(at int) int {
	s := r.source
	for i := at; i < len(s); i++ {
		if s[i] == '>' {
			return i
		}
		if s[i] == '<' {
			return -1
		}
		if quote(s[i]) {
			j := r.AttributeQuoteEnd(i)
			if j < 0 {
				return -1
			}
			i = j
			continue
		}
		if n, close, _ := echoDelim(s[i:]); n > 0 {
			j := r.find(i+n, close, r.mode)
			if j < 0 {
				return -1
			}
			i = j + len(close) - 1
		} else if s[i] == '(' {
			j := r.groupEnd(i, r.mode == LosslessMode)
			if j < 0 {
				return -1
			}
			i = j
		}
	}
	return -1
}

// AttributeQuoteEnd finds the enclosing quote of a component attribute, skipping inner echoes.
func (r *EchoReader) AttributeQuoteEnd(start int) int {
	s := r.source
	q := s[start]
	qi := quoteIndex(q)
	if qi >= 0 && r.attrDead[qi] != nil && r.attrDead[qi][start] {
		return -1
	}
	for i := start + 1; i < len(s); i++ {
		if s[i] == q {
			return i
		}
		if qi >= 0 && r.attrDead[qi] != nil && r.attrDead[qi][i] {
			break
		}
		if s[i] == '\\' {
			i++
			continue
		}
		if j := r.BladeCommentEnd(i); j >= 0 {
			i = j - 1
			continue
		}
		// In template mode the Go-aware lookahead helps distinguish a
		// string inside an echo from the outer HTML quote. Resolve @
		// escapes as literal echoes only after the value span is known.
		if n, close, _ := echoDelim(s[i:]); n > 0 {
			if j := r.find(i+n, close, r.mode); j >= 0 {
				i = j + len(close) - 1
			}
		}
	}
	// Memoize long failed scans so repeated unclosed quotes stay O(N) total.
	if qi >= 0 && len(s)-start > 256 {
		if r.attrDead[qi] == nil {
			r.attrDead[qi] = make([]bool, len(s))
		}
		dead := r.attrDead[qi]
		dead[start] = true
		for i := start + 1; i < len(s); i++ {
			if dead[i] {
				break
			}
			dead[i] = true
			if s[i] == '\\' {
				i++
				continue
			}
			if j := r.BladeCommentEnd(i); j >= 0 {
				i = j - 1
				continue
			}
			if n, close, _ := echoDelim(s[i:]); n > 0 {
				if j := r.find(i+n, close, r.mode); j >= 0 {
					i = j + len(close) - 1
				}
			}
		}
	}
	return -1
}

// BladeCommentEnd recognizes a complete Blade comment at start.
func (r *EchoReader) BladeCommentEnd(start int) int {
	if bytes.HasPrefix(r.source[start:], []byte("{{--")) {
		// Use a close search that distinguishes end-of-input from a
		// missing terminator, unlike the Go comment skipping path.
		if end := r.find(start+4, "--}}", LosslessMode); end >= 0 {
			return end + 4
		}
	}
	return -1
}

func (r *EchoReader) find(body int, close string, mode Mode) int {
	known := r.closers[close]
	if !known.init {
		known.last = bytes.LastIndex(r.source, []byte(close))
		known.next = -1
		known.init = true
		r.closers[close] = known
	}
	if body > known.last {
		return -1
	}
	if mode != LosslessMode {
		return r.echoEnd(body, close)
	}
	if body < known.from || known.next < body {
		quick := bytes.Index(r.source[body:], []byte(close))
		if quick < 0 {
			return -1
		}
		known.from = body
		known.next = body + quick
		r.closers[close] = known
	}
	return known.next
}

// ArgumentEnd finds the closing parenthesis of a directive or attribute directive.
func (r *EchoReader) ArgumentEnd(open int) int {
	return r.groupEnd(open, r.mode == LosslessMode)
}

// Read recognizes one echo at start using cached delimiter lookahead.
func (r *EchoReader) Read(file span.FileID, start int) (Token, bool) {
	s := r.source
	if start < 0 || start >= len(s) {
		return Token{}, false
	}
	echoAt := start
	if s[start] == '@' {
		echoAt++
	}
	n, close, style := echoDelim(s[echoAt:])
	if n == 0 || bytes.HasPrefix(s[echoAt:], []byte("{{--")) {
		return Token{}, false
	}
	body := echoAt + n
	mode := r.mode
	if echoAt != start {
		mode = LosslessMode
	}
	end := r.find(body, close, mode)
	if end < 0 {
		return Token{}, false
	}
	stop := end + len(close)
	raw := span.Span{File: file, Start: body, End: end}
	t := Token{Span: span.Span{File: file, Start: start, End: stop}, Kind: Echo, Name: style, Body: &raw}
	if start != echoAt {
		t.Kind = Escaped
		raw.Start, raw.End = echoAt, stop
	}
	return t, true
}
