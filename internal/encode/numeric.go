package encode

import (
	"strconv"
	"strings"
)

// IsNumeric reports whether text follows PHP's decimal is_numeric grammar,
// independently of whether it fits an integer or float.
func IsNumeric(text string) bool {
	s := strings.Trim(text, " \t\r\n\v\f")
	if len(s) == 0 {
		return false
	}
	i := skipSign(s, 0)
	start := i
	i = skipDigits(s, i)
	digits := i - start
	if i < len(s) && s[i] == '.' {
		i++
		start = i
		i = skipDigits(s, i)
		digits += i - start
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		start = skipSign(s, i+1)
		i = skipDigits(s, start)
		if i == start {
			return false
		}
	}
	return i == len(s)
}

func skipSign(s string, i int) int {
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	return i
}

func skipDigits(s string, i int) int {
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

// IntegerKey recognizes canonical signed 64-bit PHP array keys.
func IntegerKey(key string) (int64, bool) {
	if key == "" {
		return 0, false
	}
	i := 0
	if key[0] == '-' {
		if len(key) == 1 || key[1] == '0' {
			return 0, false
		}
		i = 1
	} else if key[0] < '0' || key[0] > '9' || (len(key) > 1 && key[0] == '0') {
		return 0, false
	}
	for ; i < len(key); i++ {
		if key[i] < '0' || key[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(key, 10, 64)
	return n, err == nil
}

// CSSEntry is an ordered entry in a PHP class or style list. Numeric keys
// include Text unconditionally. Other keys name a class or style included
// only if Enabled is true.
type CSSEntry struct {
	Key     string // Key is a positional number or the conditional CSS text.
	Text    string // Text is CSS text for a positional entry.
	Enabled bool   // Enabled selects a conditional entry.
}

// ClassList joins class list entries in order, as in Arr::toCssClasses.
// For example, ClassList(CSSEntry{Key: "00", Text: "active"}) returns "active".
func ClassList(entries ...CSSEntry) string { return cssList(entries, false) }

// StyleList joins style list entries in order, finishing each with a semicolon.
func StyleList(entries ...CSSEntry) string { return cssList(entries, true) }

// FinishStyle normalizes the last semicolon run to a single suffix.
func FinishStyle(s string) string { return strings.TrimRight(s, ";") + ";" }

func cssList(entries []CSSEntry, style bool) string {
	var out strings.Builder
	first := true
	for _, e := range entries {
		text := e.Key
		if IsNumeric(e.Key) {
			text = e.Text
		} else if !e.Enabled {
			continue
		}
		if !first {
			out.WriteByte(' ')
		}
		first = false
		if style {
			text = FinishStyle(text)
		}
		out.WriteString(text)
	}
	return out.String()
}
