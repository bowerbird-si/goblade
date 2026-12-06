package mail

import (
	"strconv"
	"strings"

	xhtml "golang.org/x/net/html"
)

type specificity [3]int

type selector struct {
	spec  specificity
	steps []compound
}

type compound struct {
	tag   string
	comb  byte
	tests []testSelector
}

type testSelector struct {
	kind           byte
	key, op, value string
	sub            *selector
}

func cssWord(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func nextWord(s string) int {
	i := 0
	for i < len(s) && cssWord(s[i]) {
		i++
	}
	return i
}

func balancedEnd(s string, start byte, end byte) int {
	var quote byte
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			i++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == start {
			depth++
		}
		if c == end {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func parseSelector(raw string, depth int) (out selector, ok bool) {
	if raw == "" || len(raw) > 1024 || depth >= 4 {
		return out, false
	}
	s := raw
	var comb byte
	for s != "" {
		if len(out.steps) >= 24 {
			return out, false
		}
		p := compound{comb: comb}
		if s[0] == '*' {
			p.tag = "*"
			s = s[1:]
		} else if i := nextWord(s); i > 0 {
			p.tag = strings.ToLower(s[:i])
			s = s[i:]
			out.spec[2]++
		}
		for s != "" {
			var t testSelector
			t.kind = s[0]
			switch t.kind {
			case '.', '#':
				i := nextWord(s[1:])
				if i == 0 {
					return out, false
				}
				t.key = s[1 : i+1]
				s = s[i+1:]
				if t.kind == '#' {
					out.spec[0]++
				} else {
					out.spec[1]++
				}
			case '[':
				i := balancedEnd(s, '[', ']')
				if i < 0 {
					return out, false
				}
				inside := strings.TrimSpace(s[1:i])
				j := nextWord(inside)
				if j == 0 {
					return out, false
				}
				t.key = strings.ToLower(inside[:j])
				rest := strings.TrimSpace(inside[j:])
				if rest != "" {
					at := strings.IndexByte(rest, '=')
					if at < 0 || at > 1 {
						return out, false
					}
					t.op = rest[:at+1]
					t.value = strings.Trim(strings.TrimSpace(rest[at+1:]), "'\"")
					if t.value == "" && t.op != "=" {
						return out, false
					}
				}
				s = s[i+1:]
				out.spec[1]++
			case ':':
				i := nextWord(s[1:])
				if i == 0 {
					return out, false
				}
				t.key = strings.ToLower(s[1 : i+1])
				s = s[i+1:]
				if s != "" && s[0] == '(' {
					j := balancedEnd(s, '(', ')')
					if j < 0 {
						return out, false
					}
					t.value = strings.TrimSpace(s[1:j])
					s = s[j+1:]
				}
				switch t.key {
				case "not":
					sub, ok := parseSelector(t.value, depth+1)
					if !ok || len(sub.steps) != 1 {
						return out, false
					}
					t.sub = &sub
					// Tijs counts class/ID markers inside :not(), but not bare types.
					for i := range 2 {
						out.spec[i] += sub.spec[i]
					}
				case "first-child", "last-child", "only-child", "first-of-type", "last-of-type", "only-of-type",
					"nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type", "empty", "root",
					"lang", "contains", "link", "checked", "disabled", "enabled":
					out.spec[1]++
				default:
					return out, false
				}
			default:
				goto found
			}
			p.tests = append(p.tests, t)
		}
	found:
		if p.tag == "" && len(p.tests) == 0 {
			return out, false
		}
		out.steps = append(out.steps, p)
		rest := strings.TrimLeft(s, " \t")
		comb = ' '
		if rest == "" {
			break
		}
		if strings.IndexByte(">+~", rest[0]) >= 0 {
			comb = rest[0]
			rest = strings.TrimLeft(rest[1:], " \t")
			if rest == "" {
				return out, false
			}
		} else if len(rest) == len(s) {
			return out, false
		}
		s = rest
	}
	return out, true
}

func prevElement(n *xhtml.Node) *xhtml.Node {
	for n = n.PrevSibling; n != nil; n = n.PrevSibling {
		if n.Type == xhtml.ElementNode {
			return n
		}
	}
	return nil
}

func (s selector) matches(n *xhtml.Node, work *int) bool { return s.match(n, len(s.steps)-1, work) }

func (s selector) match(n *xhtml.Node, i int, work *int) bool {
	*work--
	if *work < 0 || n == nil || n.Type != xhtml.ElementNode {
		return false
	}
	p := s.steps[i]
	if p.tag != "" && p.tag != "*" && n.Data != p.tag {
		return false
	}
	for _, t := range p.tests {
		*work--
		if *work < 0 || !t.matches(n, work) {
			return false
		}
	}
	if i == 0 {
		return true
	}
	switch p.comb {
	case '>':
		return s.match(n.Parent, i-1, work)
	case '+':
		return s.match(prevElement(n), i-1, work)
	case '~':
		for a := prevElement(n); a != nil && *work >= 0; a = prevElement(a) {
			if s.match(a, i-1, work) {
				return true
			}
		}
	default:
		for a := n.Parent; a != nil && *work >= 0; a = a.Parent {
			if s.match(a, i-1, work) {
				return true
			}
		}
	}
	return false
}

func (t testSelector) matches(n *xhtml.Node, work *int) bool {
	switch t.kind {
	case '#':
		id, _ := attr(n, "id")
		return t.key == id
	case '.':
		class, _ := attr(n, "class")
		return slicesContains(strings.Fields(class), t.key)
	case '[':
		v, ok := attr(n, t.key)
		if !ok {
			return false
		}
		switch t.op {
		case "":
			return true
		case "=":
			return v == t.value
		case "~=":
			return slicesContains(strings.Fields(v), t.value)
		case "|=":
			return v == t.value || strings.HasPrefix(v, t.value+"-")
		case "^=":
			return strings.HasPrefix(v, t.value)
		case "$=":
			return strings.HasSuffix(v, t.value)
		case "*=":
			return strings.Contains(v, t.value)
		}
	case ':':
		switch t.key {
		case "not":
			return !t.sub.matches(n, work)
		case "empty":
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				*work--
				if *work < 0 || c.Type == xhtml.ElementNode || (c.Type == xhtml.TextNode && c.Data != "") {
					return false
				}
			}
			return true
		case "root":
			return n.Parent == nil || n.Parent.Type == xhtml.DocumentNode
		case "link":
			_, ok := attr(n, "href")
			return ok && (n.Data == "a" || n.Data == "area")
		case "checked", "disabled", "enabled":
			key := t.key
			if key == "enabled" {
				key = "disabled"
			}
			_, ok := attr(n, key)
			if t.key == "enabled" {
				return !ok && slicesContains([]string{"button", "input", "select", "textarea", "option", "optgroup", "fieldset"}, n.Data)
			}
			return ok
		case "lang":
			want := strings.ToLower(strings.Trim(t.value, "'\""))
			for cur := n; cur != nil; cur = cur.Parent {
				*work--
				if *work < 0 {
					return false
				}
				if v, ok := attr(cur, "lang"); ok {
					v = strings.ToLower(v)
					return v == want || strings.HasPrefix(v, want+"-")
				}
			}
		case "contains":
			return containsText(n, strings.Trim(t.value, "'\""), work)
		default:
			ofType := strings.HasSuffix(t.key, "of-type")
			switch {
			case strings.HasPrefix(t.key, "first"):
				return siblingIndex(n, false, ofType, 1, work) == 1
			case strings.HasPrefix(t.key, "last"):
				return siblingIndex(n, true, ofType, 1, work) == 1
			case strings.HasPrefix(t.key, "only"):
				return siblingIndex(n, false, ofType, 1, work) == 1 && siblingIndex(n, true, ofType, 1, work) == 1
			case strings.HasPrefix(t.key, "nth"):
				return nth(t.value, siblingIndex(n, strings.HasPrefix(t.key, "nth-last"), ofType, 0, work))
			}
		}
	}
	return false
}

func containsText(n *xhtml.Node, s string, work *int) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		*work--
		if *work < 0 {
			return false
		}
		if c.Type == xhtml.TextNode && strings.Contains(c.Data, s) || containsText(c, s, work) {
			return true
		}
	}
	return false
}

func slicesContains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func siblingIndex(n *xhtml.Node, reverse, ofType bool, limit int, work *int) int {
	i := 1
	step := func(x *xhtml.Node) *xhtml.Node {
		if reverse {
			return x.NextSibling
		}
		return x.PrevSibling
	}
	for a := step(n); a != nil; a = step(a) {
		*work--
		if *work < 0 {
			return 0
		}
		if a.Type == xhtml.ElementNode && (!ofType || a.Data == n.Data) {
			i++
			if limit > 0 && i > limit {
				break
			}
		}
	}
	return i
}

func nth(raw string, i int) bool {
	if i == 0 {
		return false
	}
	raw = strings.ToLower(strings.ReplaceAll(raw, " ", ""))
	switch raw {
	case "odd":
		return i%2 == 1
	case "even":
		return i%2 == 0
	}
	left, right, ok := strings.Cut(raw, "n")
	b, err := strconv.ParseInt(right, 10, 32)
	if !ok {
		k, err := strconv.ParseInt(raw, 10, 32)
		return err == nil && int64(i) == k
	}
	if right != "" && err != nil {
		return false
	}
	var a int64
	switch left {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		a, err = strconv.ParseInt(left, 10, 32)
		if err != nil {
			return false
		}
	}
	delta := int64(i) - b
	if a == 0 {
		return delta == 0
	}
	return delta%a == 0 && delta/a >= 0
}
