//go:build goblade_no_format

package translate

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type phpNumber struct {
	i     int64
	f     float64
	isInt bool
}

func (n phpNumber) IsInt() bool  { return n.isInt }
func (n phpNumber) Int64() int64 { return n.i }
func (n phpNumber) Float64() float64 {
	if n.isInt {
		return float64(n.i)
	}
	return n.f
}

func numInt(v int64) phpNumber { return phpNumber{i: v, isInt: true} }

func numUint64(v uint64) phpNumber {
	if v <= math.MaxInt64 {
		return phpNumber{i: int64(v), isInt: true}
	}
	return phpNumber{f: float64(v)}
}

func numFloat(v float64) phpNumber { return phpNumber{f: v} }

func numFromString(s string) (phpNumber, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, "_xXpP") {
		return phpNumber{}, false
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return phpNumber{i: i, isInt: true}, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return phpNumber{}, false
	}
	return phpNumber{f: f}, true
}

func asPhpNumber(v any) (phpNumber, bool) {
	n, ok := v.(phpNumber)
	return n, ok
}

func echoNumber(n phpNumber) string {
	if n.isInt {
		return strconv.FormatInt(n.i, 10)
	}
	return echoFloat(n.f)
}

func echoBool(v bool) string {
	if v {
		return "1"
	}
	return ""
}

func echoInt(v int64) string { return strconv.FormatInt(v, 10) }

func echoFloat(v float64) string {
	if math.IsNaN(v) {
		return "NAN"
	}
	if math.IsInf(v, 1) {
		return "INF"
	}
	if math.IsInf(v, -1) {
		return "-INF"
	}
	return strconv.FormatFloat(v, 'g', 14, 64)
}

func intvalNumber(n phpNumber) int64 {
	if n.isInt {
		return n.i
	}
	if math.IsNaN(n.f) || math.IsInf(n.f, 0) || n.f < math.MinInt64 || n.f >= math.MaxInt64 {
		return 0
	}
	return int64(n.f)
}

func boolval(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "0"
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case phpNumber:
		if x.isInt {
			return x.i != 0
		}
		return x.f != 0
	default:
		return true
	}
}

func ucfirst(s string) string {
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[size:]
}

func upper(s string) string { return strings.ToUpper(s) }
