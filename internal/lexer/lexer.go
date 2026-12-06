// Package lexer tokenizes Blade in compiler phase order without discarding source bytes.
package lexer

import (
	"bytes"
	"sort"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/span"
)

// DefaultMaxSourceBytes is the default per-source ingress limit.
const DefaultMaxSourceBytes = 4 << 20

// Mode selects Go-aware template syntax or opaque PHP migration input.
type Mode uint8

const (
	// TemplateMode recognizes Go-first echo delimiters and @code.
	TemplateMode Mode = iota
	// LosslessMode uses Laravel's first echo delimiter for PHP input.
	LosslessMode
)

// Kind identifies a Blade token's payload.
type Kind string

const (
	// Text is unrecognized markup or literal text.
	Text Kind = "text"
	// Comment is a Blade comment.
	Comment Kind = "comment"
	// Directive is a known directive with optional parenthesized arguments.
	Directive Kind = "directive"
	// Echo is an escaped, triple-brace, or raw interpolation.
	Echo Kind = "echo"
	// Escaped is literal Blade spelling with one leading @ removed.
	Escaped Kind = "escaped"
	// Tag is a component or named slot tag.
	Tag Kind = "tag"
	// Verbatim is an opaque printable region.
	Verbatim Kind = "verbatim"
	// PHP is a raw PHP block.
	PHP Kind = "php"
	// Code is a raw Go-first statement region.
	Code Kind = "code"
)

// Token preserves the original byte extent and any static whitespace metadata.
type Token struct {
	// Span covers the original token spelling.
	Span span.Span
	// Kind selects the token's payload.
	Kind Kind
	// Name is the lowercased directive, resolved tag, or echo style.
	Name string
	// TagKey pairs opening and closing tags without namespace alias collisions.
	TagKey string
	// Body locates arguments, tag attributes, echo operands or a raw block.
	Body *span.Span
	// Closing marks a closing component or slot tag.
	Closing bool
	// SelfClosing marks a self-closing component or slot tag.
	SelfClosing bool
	// StripNewline marks W2, W5, or a W3 lone CR. The following Text token retains the bytes.
	StripNewline bool
}

// IsSlot identifies the built-in slot spellings.
func (t Token) IsSlot() bool {
	return t.Kind == Tag && (t.TagKey == "x:slot" || strings.HasPrefix(t.TagKey, "x:slot:"))
}

// Result holds tokens that partition the input and diagnostics in source order.
type Result struct {
	// Tokens are ordered, non-overlapping source ranges.
	Tokens []Token
	// Diagnostics records recoverable lexing failures.
	Diagnostics []ast.Diagnostic
}

// Lex tokenizes source. A nonpositive maxBytes uses DefaultMaxSourceBytes.
func Lex(file span.FileID, source string, table *Table, mode Mode, maxBytes int) Result {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxSourceBytes
	}
	if len(source) > maxBytes {
		return Result{Diagnostics: []ast.Diagnostic{{Span: span.Span{File: file}, Message: "template source limit exceeded", Limit: true}}}
	}
	l := scan{file: file, source: source, mask: []byte(source), table: table, mode: mode}
	l.raw("verbatim", Verbatim)
	l.raw("php", PHP)
	if mode == TemplateMode {
		l.raw("code", Code)
	}
	l.comments()
	l.tags()
	l.statements()
	return l.finish()
}

type scan struct {
	file           span.FileID
	source         string
	mask           []byte
	table          *Table
	mode           Mode
	tokens         []Token
	diagnostics    []ast.Diagnostic
	commentsBefore map[int]int
}

func (l *scan) loc(start, end int) span.Span   { return span.Span{File: l.file, Start: start, End: end} }
func (l *scan) body(start, end int) *span.Span { s := l.loc(start, end); return &s }
func (l *scan) error(start, end int, message string) {
	l.diagnostics = append(l.diagnostics, ast.Diagnostic{Span: l.loc(start, end), Message: message})
}
func (l *scan) add(start, end int, t Token) {
	t.Span = l.loc(start, end)
	l.tokens = append(l.tokens, t)
	for i := start; i < end; i++ {
		l.mask[i] = ' '
	}
}

func word(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}
func tagByte(b byte) bool    { return word(b) || b == '-' || b == '.' || b == ':' }
func space(b byte) bool      { return b == ' ' || b >= '\t' && b <= '\r' }
func horizontal(b byte) bool { return b == ' ' || b == '\t' }
func at(s []byte, i int) byte {
	if i < 0 || i >= len(s) {
		return 0
	}
	return s[i]
}
func take(s []byte, i int, pred func(byte) bool) int {
	for i < len(s) && pred(s[i]) {
		i++
	}
	return i
}
func asciiEqual(s []byte, name string) bool {
	if len(s) < len(name) {
		return false
	}
	for i := range len(name) {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if b != name[i] {
			return false
		}
	}
	return true
}
func findAt(s []byte, i int, name string) int {
	for i < len(s) {
		n := bytes.IndexByte(s[i:], '@')
		if n < 0 {
			break
		}
		i += n
		if asciiEqual(s[i:], name) {
			return i
		}
		i++
	}
	return -1
}

func (l *scan) raw(name string, kind Kind) {
	open, close := "@"+name, "@end"+name
	for i := 0; i < len(l.mask); {
		start := findAt(l.mask, i, open)
		if start < 0 {
			return
		}
		body := start + len(open)
		i = body
		prev, next := at(l.mask, start-1), at(l.mask, body)
		if prev == '@' || (kind == Code && word(prev)) || word(next) || next == ':' ||
			(kind != Verbatim && at(l.mask, take(l.mask, body, horizontal)) == '(') {
			continue
		}
		var end int
		if kind == Code {
			end = codeEnd(l.mask, body, close)
		} else {
			end = findAt(l.mask, body, close)
		}
		// Laravel takes the first raw PHP/verbatim closer. Go code only recognizes complete markers.
		if end < 0 {
			l.error(start, body, "unclosed "+open+" block")
			return
		}
		i = end + len(close)
		l.add(start, i, Token{Kind: kind, Body: l.body(body, end), StripNewline: kind != Verbatim})
	}
}

func (l *scan) comments() {
	for i := 0; i < len(l.mask); {
		n := bytes.Index(l.mask[i:], []byte("{{--"))
		if n < 0 {
			return
		}
		start := i + n
		i = BladeCommentEnd(l.mask, start)
		if i < 0 {
			l.error(start, start+4, "unclosed Blade comment")
			// Preserve the opener as text and let later directives recover.
			l.add(start, start+4, Token{Kind: Text})
			return
		}
		if l.commentsBefore == nil {
			l.commentsBefore = make(map[int]int)
		}
		before := start
		if prior, ok := l.commentsBefore[start]; ok {
			before = prior
		}
		l.commentsBefore[i] = before
		l.add(start, i, Token{Kind: Comment})
	}
}

func (l *scan) tags() {
	delims := NewEchoReader(l.mask, l.mode)
	for i := 0; i < len(l.mask); {
		n := bytes.IndexByte(l.mask[i:], '<')
		if n < 0 {
			return
		}
		start := i + n
		i = start + 1
		nameAt := i
		closing := at(l.mask, nameAt) == '/'
		if closing {
			nameAt++
		}
		prefix, ns, local := "", "x", nameAt
		s := l.mask[nameAt:]
		if bytes.HasPrefix(s, []byte("x-")) || bytes.HasPrefix(s, []byte("x:")) {
			local += 2
		} else {
			if l.table == nil || len(l.table.namespaces) == 0 {
				continue
			}
			end := take(l.mask, nameAt, func(b byte) bool { return word(b) || b == '-' || b == '.' })
			if at(l.mask, end) != ':' {
				continue
			}
			ns = l.source[nameAt:end]
			var ok bool
			prefix, ok = l.table.namespaces[ns]
			if !ok {
				continue
			}
			local = end + 1
		}
		endName := take(l.mask, local, tagByte)
		attr := take(l.mask, endName, space)
		if at(l.mask, attr) == '?' {
			continue
		}
		next := at(l.mask, endName)
		if endName == local || next != '>' && next != '/' && !space(next) {
			continue
		}
		end := delims.tagEnd(endName)
		if end < 0 {
			// A string or text snippet can contain an incomplete component
			// spelling. Without a closing delimiter it is not a tag.
			continue
		}
		self := !closing && l.mask[end-1] == '/'
		attrEnd := end
		if self {
			attrEnd--
		}
		name := l.source[local:endName]
		key := ns + ":" + name
		if prefix != "" {
			name = prefix + "-" + name
		}
		t := Token{Kind: Tag, Name: name, TagKey: key, Closing: closing, SelfClosing: self, Body: l.body(endName, attrEnd)}
		t.StripNewline = closing || self && !t.IsSlot()
		i = end + 1
		l.add(start, i, t)
	}
}

func echoDelim(s []byte) (open int, close, style string) {
	if len(s) < 2 || s[0] != '{' {
		return 0, "", ""
	}
	if s[1] == '{' {
		if len(s) >= 3 && s[2] == '{' {
			return 3, "}}}", "triple"
		}
		return 2, "}}", "escaped"
	}
	if len(s) >= 3 && s[1] == '!' && s[2] == '!' {
		return 3, "!!}", "raw"
	}
	return 0, "", ""
}

func (l *scan) statements() {
	delims := NewEchoReader(l.mask, l.mode)
	statementEnd := 0
	for i := 0; i < len(l.mask); {
		s := l.mask[i:]
		if bytes.HasPrefix(s, []byte("<?=")) || asciiEqual(s, "<?php") &&
			(len(s) == 5 || space(at(s, 5))) {
			body := i + 3
			if s[2] != '=' {
				body = i + 5
			}
			end := phpEnd(l.mask, body)
			stop := len(l.mask)
			if end >= 0 {
				stop = end + 2
			} else {
				end = stop
			}
			l.add(i, stop, Token{Kind: PHP, Body: l.body(body, end), StripNewline: end != stop})
			i = stop
			continue
		}
		escaped := s[0] == '@' && len(s) > 1
		echoAt := i
		if escaped {
			echoAt++
		}
		if open, close, style := echoDelim(l.mask[echoAt:]); open > 0 {
			body := echoAt + open
			mode := l.mode
			if escaped {
				mode = LosslessMode
			}
			end := delims.find(body, close, mode)
			if end < 0 {
				l.error(i, body, "unclosed echo")
				i = body
			} else {
				stop := end + len(close)
				t := Token{Kind: Echo, Name: style, Body: l.body(body, end)}
				if escaped {
					t = Token{Kind: Escaped, Body: l.body(echoAt, stop)}
				}
				l.add(i, stop, t)
				i = stop
			}
			continue
		}
		if s[0] != '@' || i < statementEnd || l.followsWord(i) {
			i++
			continue
		}
		nameAt := i + 1
		double := at(l.mask, nameAt) == '@'
		if double {
			nameAt++
		}
		nameEnd := take(l.mask, nameAt, word)
		if nameEnd == nameAt {
			i = nameAt
			continue
		}
		if bytes.HasPrefix(l.mask[nameEnd:], []byte("::")) && word(at(l.mask, nameEnd+2)) {
			nameEnd = take(l.mask, nameEnd+2, word)
		}
		name := strings.ToLower(l.source[nameAt:nameEnd])
		spec, known := l.table.Lookup(name)
		end := nameEnd
		var body *span.Span
		arg := take(l.mask, nameEnd, horizontal)
		if at(l.mask, arg) == '(' {
			if j := delims.ArgumentEnd(arg); j >= 0 {
				body = l.body(arg+1, j)
				end = j + 1
			} else if !double && known {
				l.error(arg, arg+1, "unclosed directive arguments")
			}
		}
		statementEnd = end
		if !double && !known {
			// The statement pass skips a complete unknown statement, but the
			// subsequent echo pass can still see interpolations in its arguments.
			i = nameEnd
			continue
		}
		if double {
			if body != nil && l.mode == TemplateMode {
				end = arg
			}
			spellingEnd := end
			if body != nil && l.mode == TemplateMode {
				spellingEnd = nameEnd
			}
			l.add(i, end, Token{Kind: Escaped, Body: l.body(nameAt-1, spellingEnd)})
		} else {
			l.add(i, end, Token{Kind: Directive, Name: name, Body: body, StripNewline: spec.WholeTag && (name != "php" || body != nil)})
		}
		i = end
	}
}

func (l *scan) followsWord(i int) bool {
	if before, ok := l.commentsBefore[i]; ok {
		i = before
	}
	return i > 0 && word(l.source[i-1])
}

func (l *scan) finish() Result {
	sort.SliceStable(l.tokens, func(i, j int) bool {
		a, b := l.tokens[i].Span, l.tokens[j].Span
		if a.Start == b.Start {
			return a.End > b.End
		}
		return a.Start < b.Start
	})
	tokens := make([]Token, 0, len(l.tokens)+1)
	cursor := 0
	for _, t := range l.tokens {
		if t.Span.Start < cursor {
			continue
		}
		if cursor < t.Span.Start {
			tokens = append(tokens, Token{Kind: Text, Span: l.loc(cursor, t.Span.Start)})
		}
		tokens = append(tokens, t)
		cursor = t.Span.End
	}
	if cursor < len(l.source) {
		tokens = append(tokens, Token{Kind: Text, Span: l.loc(cursor, len(l.source))})
	}
	newline, loneCR, startsLF := 0, false, false
	for i := len(tokens) - 1; i >= 0; i-- {
		t := &tokens[i]
		if t.Kind == Comment {
			continue
		}
		// Blade duplicates LF and CRLF after an echo, but not a lone CR.
		t.StripNewline = t.StripNewline && newline != 0 || t.Kind == Echo && loneCR
		splitCRLF := startsLF
		newline, loneCR, startsLF = 0, false, false
		if t.Kind == Text {
			text := t.Span.Slice(l.source)
			newline = NewlineLen(text)
			loneCR = newline == 1 && text[0] == '\r' && !(len(text) == 1 && splitCRLF)
			startsLF = strings.HasPrefix(text, "\n")
		}
	}
	sort.SliceStable(l.diagnostics, func(i, j int) bool { return l.diagnostics[i].Span.Start < l.diagnostics[j].Span.Start })
	return Result{Tokens: tokens, Diagnostics: l.diagnostics}
}

// NewlineLen reports the byte width of a leading CRLF, LF, or lone CR.
func NewlineLen(source string) int {
	if strings.HasPrefix(source, "\r\n") {
		return 2
	}
	if strings.HasPrefix(source, "\r") || strings.HasPrefix(source, "\n") {
		return 1
	}
	return 0
}
