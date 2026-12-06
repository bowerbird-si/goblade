package lexer

import "strings"

// ValidViewName reports whether key is a safe logical view or component name.
func ValidViewName(key string) bool {
	valid := func(s string) bool {
		if s == "" {
			return false
		}
		for i := range len(s) {
			if !word(s[i]) && s[i] != '-' {
				return false
			}
		}
		return true
	}
	view := key
	if ns, local, ok := strings.Cut(key, "::"); ok {
		if !valid(ns) {
			return false
		}
		view = local
	}
	for part := range strings.SplitSeq(view, ".") {
		if !valid(part) {
			return false
		}
	}
	return true
}
