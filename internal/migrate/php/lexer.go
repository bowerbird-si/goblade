// Package php recognizes a bounded subset of PHP without executing it.
package php

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxDepth bounds both parsing and the depth of the resulting syntax tree.
const MaxDepth = 96
const maxTokens = 65536

type token struct {
	kind, text string
	at         int
}

// Error identifies an unsupported or malformed construct at a source byte.
type Error struct {
	Offset int
	Detail string
}

func (e *Error) Error() string { return e.Detail }

func problem(at int, format string, args ...any) error {
	return &Error{at, fmt.Sprintf(format, args...)}
}

func letter(b byte) bool                      { return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }
func digit(b byte) bool                       { return b >= '0' && b <= '9' }
func word(b byte) bool                        { return letter(b) || digit(b) }
func space(b byte) bool                       { return strings.ContainsRune(" \r\n\t\v\f", rune(b)) }
func has(s string, i int, prefix string) bool { return i <= len(s) && strings.HasPrefix(s[i:], prefix) }

// Identifier reports whether a name can be spelled as a simple ASCII identifier.
func Identifier(s string) bool {
	if s == "" || !letter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !word(s[i]) {
			return false
		}
	}
	return true
}

func scan(source string) ([]token, error) {
	return scanTokens(source, false)
}

func scanTokens(source string, allowDynamicDollar bool) ([]token, error) {
	var out []token
	for i := 0; i < len(source); {
		if len(out) >= maxTokens {
			return nil, problem(i, "PHP token limit exceeded")
		}
		start := i
		b := source[i]
		switch {
		case space(b):
			i++
			continue
		case has(source, i, "//") || b == '#' && !has(source, i, "#["):
			j := strings.IndexByte(source[i:], '\n')
			if j < 0 {
				i = len(source)
			} else {
				i += j + 1
			}
			continue
		case has(source, i, "/*"):
			j := strings.Index(source[i+2:], "*/")
			if j < 0 {
				return nil, problem(i, "unclosed PHP comment")
			}
			i += j + 4
			continue
		case b == '\'' || b == '"':
			i++
			for i < len(source) && source[i] != b {
				if source[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(source) {
				return nil, problem(start, "unclosed PHP string")
			}
			i++
			out = append(out, token{"string", source[start:i], start})
		case has(source, i, "<<<"):
			raw, end, err := here(source, i)
			if err != nil {
				return nil, err
			}
			out = append(out, token{"here", raw, start})
			i = end
		case b == '$':
			i++
			if i >= len(source) || !letter(source[i]) {
				if allowDynamicDollar {
					out = append(out, token{"op", "$", start})
					continue
				}
				return nil, problem(start, "dynamic PHP variable")
			}
			for i < len(source) && word(source[i]) {
				i++
			}
			out = append(out, token{"var", source[start+1 : i], start})
		case letter(b) || b == '\\':
			i++
			for i < len(source) && (word(source[i]) || source[i] == '\\') {
				i++
			}
			out = append(out, token{"name", source[start:i], start})
		case digit(b) || b == '.' && i+1 < len(source) && digit(source[i+1]):
			i++
			for i < len(source) {
				c := source[i]
				if word(c) || c == '.' || (c == '+' || c == '-') && (source[i-1] == 'e' || source[i-1] == 'E') {
					i++
					continue
				}
				break
			}
			out = append(out, token{"number", source[start:i], start})
		default:
			i++
			for _, op := range []string{"?->", "===", "!==", "<=>", "??=", "**=", "<<=", ">>=", "...", "->", "::", "=>", "??", "==", "!=", "<>", "<=", ">=", "&&", "||", "++", "--", "+=", "-=", "*=", "/=", ".=", "%=", "<<", ">>", "**"} {
				if has(source, start, op) {
					i = start + len(op)
					break
				}
			}
			out = append(out, token{"op", source[start:i], start})
		}
	}
	return append(out, token{"eof", "", len(source)}), nil
}

// here encodes the quote style as the first byte of the token.
func here(s string, start int) (string, int, error) {
	fail := func() (string, int, error) { return "", 0, problem(start, "invalid or unclosed PHP heredoc/nowdoc") }
	n := strings.IndexByte(s[start:], '\n')
	if n < 0 {
		return fail()
	}
	pos := start + n + 1
	label := strings.TrimSpace(s[start+3 : pos])
	mode := byte('"')
	if len(label) > 2 && (label[0] == '\'' || label[0] == '"') && label[len(label)-1] == label[0] {
		mode = label[0]
		label = label[1 : len(label)-1]
	}
	if !Identifier(label) {
		return fail()
	}
	for end := pos; end < len(s); {
		lead := end
		for lead < len(s) && (s[lead] == ' ' || s[lead] == '\t') {
			lead++
		}
		stop := lead + len(label)
		if has(s, lead, label) && (stop == len(s) || !word(s[stop])) {
			indent := s[end:lead]
			body := strings.TrimSuffix(strings.TrimSuffix(s[pos:end], "\n"), "\r")
			lines := strings.Split(body, "\n")
			for i, line := range lines {
				if strings.HasPrefix(line, indent) {
					lines[i] = line[len(indent):]
				} else if strings.TrimSpace(line) == "" {
					lines[i] = ""
				} else {
					return fail()
				}
			}
			return string(mode) + strings.Join(lines, "\n"), stop, nil
		}
		j := strings.IndexByte(s[end:], '\n')
		if j < 0 {
			break
		}
		end += j + 1
	}
	return fail()
}

// DecodeString decodes a quoted PHP string, allowing simple interpolation only
// when interpolate is true. It returns alternating text and variable parts.
func DecodeString(raw string, here, interpolate bool) ([]string, error) {
	q := raw[0]
	if here {
		raw = raw[1:]
	} else {
		raw = raw[1 : len(raw)-1]
	}
	if here && q == '\'' {
		return []string{raw}, nil
	}
	var b strings.Builder
	var parts []string
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if q == '"' && (c == '$' && i+1 < len(raw) && (letter(raw[i+1]) || raw[i+1] == '{') || c == '{' && has(raw, i, "{$")) {
			if !interpolate {
				return nil, fmt.Errorf("dynamic PHP string interpolation")
			}
			brace := c == '{'
			if brace {
				i++
			}
			from := i + 1
			j := from
			for j < len(raw) && word(raw[j]) {
				j++
			}
			if j == from || brace && (j == len(raw) || raw[j] != '}') || !brace && (has(raw, j, "->") || has(raw, j, "[")) {
				return nil, fmt.Errorf("complex PHP string interpolation")
			}
			parts = append(parts, b.String(), raw[from:j])
			b.Reset()
			if brace {
				j++
			}
			i = j - 1
			continue
		}
		if c != '\\' || i+1 >= len(raw) {
			b.WriteByte(c)
			continue
		}
		i++
		c = raw[i]
		if q == '\'' {
			if c != '\\' && c != '\'' {
				b.WriteByte('\\')
			}
			b.WriteByte(c)
			continue
		}
		switch c {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case 'e':
			b.WriteByte(27)
		case 'f':
			b.WriteByte('\f')
		case '"':
			if here {
				b.WriteByte('\\')
			}
			b.WriteByte(c)
		case '\\', '$':
			b.WriteByte(c)
		case 'x':
			from := i + 1
			for i+1 < len(raw) && i+1-from < 2 && strings.ContainsRune("0123456789abcdefABCDEF", rune(raw[i+1])) {
				i++
			}
			if i < from {
				b.WriteString("\\x")
				continue
			}
			v, _ := strconv.ParseUint(raw[from:i+1], 16, 8)
			b.WriteByte(byte(v))
		case 'u':
			if !has(raw, i+1, "{") {
				b.WriteString("\\u")
				continue
			}
			end := strings.IndexByte(raw[i+2:], '}')
			if end < 0 {
				return nil, fmt.Errorf("unclosed PHP Unicode escape")
			}
			end += i + 2
			v, err := strconv.ParseUint(raw[i+2:end], 16, 32)
			if err != nil || v > utf8.MaxRune || !utf8.ValidRune(rune(v)) {
				return nil, fmt.Errorf("invalid PHP Unicode escape")
			}
			b.WriteRune(rune(v))
			i = end
		default:
			if c >= '0' && c <= '7' {
				from := i
				for i+1 < len(raw) && i+1-from < 3 && raw[i+1] >= '0' && raw[i+1] <= '7' {
					i++
				}
				v, _ := strconv.ParseUint(raw[from:i+1], 8, 16)
				b.WriteByte(byte(v))
			} else {
				b.WriteByte('\\')
				b.WriteByte(c)
			}
		}
	}
	return append(parts, b.String()), nil
}
