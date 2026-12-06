package mail

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/bowerbird-si/goblade"
	xhtml "golang.org/x/net/html"
)

const maxRules = 2048

var (
	cssComments = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssSpaces   = regexp.MustCompile(`[ \t\f\v]{2,}`)
	cssCleanup  = strings.NewReplacer("\r", "", "\n", "", "\t", " ", "\"", "'")
	cssProperty = regexp.MustCompile(`^(?:--)?[-_a-zA-Z][-a-zA-Z_0-9]*$`)
)

type declaration struct {
	name, val string
	important bool
}
type cssRule struct {
	selector     selector
	declarations []declaration
	order        int
}

func cleanCSS(s string) string {
	s = cssComments.ReplaceAllString(s, "")
	return strings.TrimSpace(cssSpaces.ReplaceAllString(cssCleanup.Replace(s), " "))
}

// splitCSS returns spans outside strings and balanced parentheses/brackets.
func splitCSS(s string, separators string) []string {
	var parts []string
	var quote byte
	start, depth := 0, 0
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
		switch c {
		case '\'', '"':
			quote = c
		case '(', '[':
			depth++
		case ')', ']':
			depth = max(0, depth-1)
		default:
			if depth == 0 && strings.IndexByte(separators, c) >= 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

func declarations(s string) []declaration {
	var out []declaration
	for _, part := range splitCSS(cleanCSS(s), ";") {
		name, val, ok := strings.Cut(part, ":")
		name, val = strings.TrimSpace(name), strings.TrimSpace(val)
		if !ok || val == "" || !cssProperty.MatchString(name) {
			continue
		}
		check := strings.ToLower(val)
		out = append(out, declaration{name, val, strings.HasSuffix(check, "!important")})
	}
	return out
}

func cssBoundary(s string, chars string) int {
	var quote byte
	paren, bracket := 0, 0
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
		if paren == 0 && bracket == 0 && strings.IndexByte(chars, c) >= 0 {
			return i
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(':
			paren++
		case ')':
			paren = max(paren-1, 0)
		case '[':
			bracket++
		case ']':
			bracket = max(bracket-1, 0)
		}
	}
	return -1
}

func parseCSS(s string, rules []cssRule) ([]cssRule, error) {
	s = cleanCSS(s)
	// The Laravel inliner starts its source-order counter again for the
	// supplied theme. Stable sorting retains stylesheet encounter order on ties.
	order := 0
	for strings.TrimSpace(s) != "" {
		s = strings.TrimSpace(s)
		i := cssBoundary(s, "{;")
		if i < 0 {
			break
		}
		if s[i] == ';' {
			s = s[i+1:]
			continue
		}
		before := s[:i]
		tail := s[i+1:]
		at, depth := 0, 1
		for depth > 0 {
			j := cssBoundary(tail[at:], "{}")
			if j < 0 {
				return rules, nil
			}
			at += j
			if tail[at] == '{' {
				depth++
			} else {
				depth--
			}
			at++
		}
		s = tail[at:]
		if strings.HasPrefix(before, "@") {
			continue
		}
		order++
		d := declarations(tail[:at-1])
		if len(d) == 0 {
			continue
		}
		for _, raw := range splitCSS(before, ",") {
			sel, ok := parseSelector(strings.TrimSpace(raw), 0)
			if !ok {
				continue
			}
			if len(rules) >= maxRules {
				return nil, goblade.ErrLimit
			}
			rules = append(rules, cssRule{sel, d, order})
		}
	}
	return rules, nil
}

type cascade struct {
	list  []declaration
	index map[string]int
}

func (c *cascade) put(d declaration, inline bool) {
	if c.index == nil {
		c.index = make(map[string]int)
	}
	if at, ok := c.index[d.name]; ok {
		if inline {
			c.list[at] = d
			return
		}
		if c.list[at].important && !d.important {
			return
		}
		// When a rule wins, its declaration moves to its new source position.
		c.list[at].name = ""
	}
	c.index[d.name] = len(c.list)
	c.list = append(c.list, d)
}

func attr(n *xhtml.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func inlineCSS(ctx context.Context, html, css string) (string, error) {
	if len(html) > maxHTML || len(css) > maxCSS {
		return "", goblade.ErrLimit
	}
	doc, err := parseDocument(ctx, html)
	if err != nil {
		return "", err
	}
	var sheet strings.Builder
	for _, n := range doc.elements {
		if n.Data != "style" {
			continue
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type == xhtml.TextNode {
				if len(ch.Data) >= maxCSS-sheet.Len() {
					return "", goblade.ErrLimit
				}
				sheet.WriteString(ch.Data)
				sheet.WriteByte('\n')
			}
		}
	}
	if len(css) > maxCSS-sheet.Len() {
		return "", goblade.ErrLimit
	}
	rules, err := parseCSS(sheet.String(), nil)
	if err != nil {
		return "", err
	}
	rules, err = parseCSS(css, rules)
	if err != nil {
		return "", err
	}
	slices.SortStableFunc(rules, func(a, b cssRule) int {
		for i := range a.selector.spec {
			if n := cmp.Compare(a.selector.spec[i], b.selector.spec[i]); n != 0 {
				return n
			}
		}
		return cmp.Compare(a.order, b.order)
	})
	if err := applyCSS(ctx, doc, rules, maxHTML); err != nil {
		return "", err
	}
	if doc.root == nil {
		return "", fmt.Errorf("goblade/mail: HTML document has no root")
	}
	return doc.render()
}

func applyCSS(ctx context.Context, doc document, rules []cssRule, retained int) error {
	work := 4_000_000
	for _, n := range doc.elements {
		if err := ctx.Err(); err != nil {
			return err
		}
		var c cascade
		for _, rule := range rules {
			if rule.selector.matches(n, &work) {
				work -= len(rule.declarations)
				if work < 0 || len(c.list)+len(rule.declarations) > 4096 {
					return goblade.ErrLimit
				}
				for _, d := range rule.declarations {
					c.put(d, false)
				}
			}
			if work < 0 {
				return goblade.ErrLimit
			}
		}
		if len(c.list) == 0 {
			continue
		}
		old, _ := attr(n, "style")
		var inline cascade
		for _, d := range declarations(old) {
			inline.put(d, true)
		}
		merged := func(yield func(declaration) bool) {
			for _, d := range c.list {
				if _, excluded := inline.index[d.name]; d.name != "" && !excluded && !yield(d) {
					return
				}
			}
			for _, d := range inline.list {
				if !yield(d) {
					return
				}
			}
		}
		size := 0
		limit := min(maxCSS, retained, work)
		for d := range merged {
			bytes := len(d.name) + len(d.val) + len(": ;")
			if size != 0 {
				bytes++ // Space between declarations.
			}
			if bytes > limit-size {
				return goblade.ErrLimit
			}
			size += bytes
		}
		retained -= size
		work -= size
		var style strings.Builder
		style.Grow(size)
		for d := range merged {
			if style.Len() != 0 {
				style.WriteByte(' ')
			}
			style.WriteString(d.name)
			style.WriteString(": ")
			style.WriteString(d.val)
			style.WriteByte(';')
		}
		setStyle(n, style.String())
	}
	return nil
}

func setStyle(n *xhtml.Node, val string) {
	for i, a := range n.Attr {
		if a.Key == "style" {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, xhtml.Attribute{Key: "style", Val: val})
}
