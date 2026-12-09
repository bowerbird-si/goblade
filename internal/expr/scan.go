package expr

import (
	"bytes"
	"go/scanner"
	"go/token"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/span"
)

type lexeme struct {
	kind string
	text string
	span span.Span
}

func tokenizeBounded(source string, region span.Span, maxTokens int) ([]lexeme, int, []ast.Diagnostic) {
	var ts []lexeme
	var ds []ast.Diagnostic
	s := []byte(region.Slice(source))
	loc := func(i, j int) span.Span {
		return span.Span{File: region.File, Start: region.Start + i, End: region.Start + j}
	}
	limitHit := false
	add := func(kind string, i, j int) bool {
		if maxTokens > 0 && len(ts) >= maxTokens {
			if !limitHit {
				ds = append(ds, ast.Diagnostic{Span: loc(i, j), Message: "expression token limit exceeded", Limit: true})
				limitHit = true
			}
			return false
		}
		ts = append(ts, lexeme{kind: kind, text: string(s[i:j]), span: loc(i, j)})
		return true
	}
	diag := func(i, j int, msg string) { ds = append(ds, ast.Diagnostic{Span: loc(i, j), Message: msg}) }
	line := func(i int) bool {
		if len(ts) == 0 {
			return true
		}
		switch ts[len(ts)-1].kind {
		case "ident", "literal", "return", "break", "continue", ")", "]", "}", "++", "--":
			return add(";", i, i)
		}
		return true
	}
	for i := 0; i < len(s) && !limitHit; {
		if bytes.HasPrefix(s[i:], []byte("{{--")) {
			end := lexer.BladeCommentEnd(s, i)
			if end < 0 {
				diag(i, i+4, "unclosed Blade comment")
				break
			}
			i = end
			continue
		}
		start := i
		b := s[i]
		i++
		switch b {
		case '\n', '\r':
			line(start)
			continue
		case ' ', '\t', '\f', '\v':
			continue
		case '/', '\'', '"', '`':
			if b == '/' && i < len(s) && s[i] == '/' {
				for i < len(s) && s[i] != '\n' && s[i] != '\r' {
					i++
				}
				continue
			}
			if b == '/' && i < len(s) && s[i] == '*' {
				j := bytes.Index(s[i+1:], []byte("*/"))
				if j < 0 {
					diag(start, len(s), "unclosed block comment")
					i = len(s)
					continue
				}
				if n := bytes.IndexAny(s[i+1:i+1+j], "\r\n"); n >= 0 {
					line(i + 1 + n)
				}
				i += j + 3
				continue
			}
			if b != '/' {
				end := lexer.QuoteEnd(s, start, false)
				if end < 0 {
					for i < len(s) && s[i] != '\r' && s[i] != '\n' {
						i++
					}
					diag(start, i, "unclosed string literal")
				} else {
					i = end + 1
					text := stripBladeComments(s[start:i])
					if !validString(text) {
						diag(start, i, "invalid string escape")
					}
					if add("literal", start, i) {
						ts[len(ts)-1].text = text
					}
					continue
				}
				add("literal", start, i)
				continue
			}
		}
		r, n := utf8.DecodeRune(s[start:])
		if b == '$' || r == '_' || unicode.IsLetter(r) {
			i = start + n
			for i < len(s) {
				r, n = utf8.DecodeRune(s[i:])
				if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					break
				}
				i += n
			}
			if b == '$' {
				add("php-var", start, i)
				continue
			}
			name := string(s[start:i])
			switch name {
			case "true", "false", "nil":
				add("literal", start, i)
			case "func", "if", "else", "for", "range", "switch", "case", "default", "break", "continue", "return":
				add(name, start, i)
			default:
				add("ident", start, i)
			}
			continue
		}
		digit := func(b byte) bool { return b >= '0' && b <= '9' }
		if digit(b) || b == '.' && i < len(s) && digit(s[i]) {
			hex := b == '0' && i < len(s) && (s[i] == 'x' || s[i] == 'X')
			for i < len(s) {
				c := s[i]
				if c == '.' && i+1 < len(s) && s[i+1] == '.' {
					break
				}
				if digit(c) || c == '.' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
					i++
					continue
				}
				prev := s[i-1]
				if (c == '+' || c == '-') && (hex && (prev == 'p' || prev == 'P') || !hex && (prev == 'e' || prev == 'E')) {
					i++
					continue
				}
				break
			}
			if !validNumber(s[start:i]) {
				diag(start, i, "invalid numeric literal")
			}
			add("literal", start, i)
			continue
		}
		if i < len(s) {
			switch string(s[start : i+1]) {
			case "->", "::", "?.", "??", "||", "&&", "==", "!=", "<=", ">=", "=>", ":=", "+=", "-=", "*=", "/=", "%=", "++", "--", "..":
				i++
				add(string(s[start:i]), start, i)
				continue
			}
		}
		if strings.ContainsRune("!?<>+-*/%=.,:;()[]{}", r) {
			add(string(b), start, i)
		} else {
			i = start + n
			diag(start, i, "unexpected character in Go-first expression")
			add("invalid", start, i)
		}
	}
	if !limitHit {
		line(len(s))
	}
	var consumed int
	if !limitHit {
		if add("eof", len(s), len(s)) {
			consumed = len(ts)
		} else {
			// Ensure the parser always has a sentinel eof token without undercounting the overflow.
			consumed = len(ts) + 1
			ts = append(ts, lexeme{kind: "eof", span: loc(len(s), len(s))})
		}
	} else {
		consumed = len(ts) + 1
		ts = append(ts, lexeme{kind: "eof", span: loc(len(s), len(s))})
	}
	return ts, consumed, ds
}

func validNumber(s []byte) bool {
	var sc scanner.Scanner
	f := token.NewFileSet().AddFile("", -1, len(s))
	sc.Init(f, s, func(token.Position, string) {}, 0)
	_, t, lit := sc.Scan()
	return (t == token.INT || t == token.FLOAT) && len(lit) == len(s) && sc.ErrorCount == 0
}

func validString(s string) bool {
	if s[0] != '\'' {
		_, err := strconv.Unquote(s)
		return err == nil
	}
	// Unlike Go rune literals, single-quoted strings may contain any number of scalars.
	for body := s[1 : len(s)-1]; body != ""; {
		_, _, tail, err := strconv.UnquoteChar(body, '\'')
		if err != nil {
			return false
		}
		body = tail
	}
	return true
}

// Blade strips comments before interpreting echo expressions, even when the
// comment is in a literal. Do not lose the original source span of the token.
func stripBladeComments(s []byte) string {
	var out strings.Builder
	for i := 0; i < len(s); {
		n := bytes.Index(s[i:], []byte("{{--"))
		if n < 0 {
			out.Write(s[i:])
			break
		}
		at := i + n
		end := lexer.BladeCommentEnd(s, at)
		if end < 0 {
			out.Write(s[i:])
			break
		}
		out.Write(s[i:at])
		i = end
	}
	return out.String()
}
