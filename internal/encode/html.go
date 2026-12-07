// Package encode implements Blade's HTML and JSON encoding rules.
package encode

import (
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

func isCleanASCII(s string, apostrophe bool) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf || c == '&' || c == '<' || c == '>' || c == '"' || (apostrophe && c == '\'') {
			return false
		}
	}
	return true
}

// Escape applies Laravel's e() to text, preserving valid HTML 4 entities when
// doubleEncode is false. Malformed UTF-8 is replaced, as with ENT_SUBSTITUTE.
func Escape(s string, doubleEncode bool) string {
	if isCleanASCII(s, true) {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + 8)
	_, _ = EscapeTo(&out, s, doubleEncode)
	return out.String()
}

// EscapeTo streams Escape's output to w and returns the number of bytes written.
func EscapeTo(w io.Writer, s string, doubleEncode bool) (int, error) {
	return escapeTo(w, s, doubleEncode, true)
}

// EscapeAttribute protects a double-quoted HTML attribute. It preserves HTML 4
// entities and leaves apostrophes alone.
func EscapeAttribute(s string) string {
	if isCleanASCII(s, false) {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + 8)
	_, _ = escapeTo(&out, s, false, false)
	return out.String()
}

// EscapeAttributeTo streams an attribute escape without an intermediate string.
func EscapeAttributeTo(w io.Writer, s string) (int, error) { return escapeTo(w, s, false, false) }

func escapeTo(w io.Writer, s string, doubleEncode, apostrophe bool) (int, error) {
	total := 0
	write := func(part string) error {
		n, err := io.WriteString(w, part)
		total += n
		if err == nil && n != len(part) {
			err = io.ErrShortWrite
		}
		return err
	}
	start := 0
	for i := 0; i < len(s); {
		var replacement string
		width := 1
		switch s[i] {
		case '&':
			if !doubleEncode {
				if size := entityLength(s[i+1:]); size != 0 {
					i += size + 1
					continue
				}
			}
			replacement = "&amp;"
		case '<':
			replacement = "&lt;"
		case '>':
			replacement = "&gt;"
		case '"':
			replacement = "&quot;"
		case '\'':
			if apostrophe {
				replacement = "&#039;"
			}
		default:
			if s[i] >= utf8.RuneSelf {
				_, width = phpRune(s[i:])
				if width < 0 {
					width = -width
					replacement = "\ufffd"
				}
			}
		}
		if replacement != "" {
			if start < i {
				if err := write(s[start:i]); err != nil {
					return total, err
				}
			}
			if err := write(replacement); err != nil {
				return total, err
			}
			start = i + width
		}
		i += width
	}
	if start != len(s) {
		err := write(s[start:])
		return total, err
	}
	return total, nil
}

// phpRune returns a negative width for a malformed UTF-8 sequence. PHP consumes
// up to the nominal sequence width, but stops before ASCII or a valid lead
// byte so they can be decoded separately. Other bytes, including invalid
// leads in continuation positions, are part of the malformed sequence.
func phpRune(s string) (rune, int) {
	r, size := utf8.DecodeRuneInString(s)
	if r != utf8.RuneError || size != 1 {
		return r, size
	}
	width := 1
	switch c := s[0]; {
	case 0xc2 <= c && c <= 0xdf:
		width = 2
	case 0xe0 <= c && c <= 0xef:
		width = 3
	case 0xf0 <= c && c <= 0xf4:
		width = 4
	}
	for size < width && size < len(s) {
		c := s[size]
		if c < 0x80 || c >= 0xc2 && c <= 0xf4 {
			break
		}
		size++
	}
	return r, -size
}

func entityLength(s string) int {
	if len(s) == 0 {
		return 0
	}
	if s[0] != '#' {
		// The HTML 4 table has no name longer than eight bytes.
		for i := 1; i < len(s) && i <= 8; i++ {
			if s[i] == ';' {
				if _, ok := slices.BinarySearch(html4Names, s[:i]); ok {
					return i + 1
				}
				break
			}
		}
		return 0
	}

	i, base := 1, 10
	if i < len(s) && (s[i] == 'x' || s[i] == 'X') {
		i++
		base = 16
	}
	start, code := i, 0
	for ; i < len(s); i++ {
		c := s[i]
		var digit int
		switch {
		case c >= '0' && c <= '9':
			digit = int(c - '0')
		case base == 16 && c|32 >= 'a' && c|32 <= 'f':
			digit = int((c | 32) - 'a' + 10)
		case c == ';' && i > start:
			return i + 1
		default:
			return 0
		}
		code = code*base + digit
		if code > utf8.MaxRune {
			return 0
		}
	}
	return 0
}
