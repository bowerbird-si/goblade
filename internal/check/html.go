package check

import (
	"bytes"
	"html"
	"sort"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/span"
	xhtml "golang.org/x/net/html"
)

func urlAttribute(name string) bool {
	switch strings.ToLower(name) {
	case "href", "src", "xlink:href", "action", "formaction", "poster", "background":
		return true
	}
	return false
}

func normalizedURL(raw string) string {
	s := html.UnescapeString(raw)
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s)
	return strings.ToLower(strings.TrimLeftFunc(s, func(r rune) bool { return r <= 0x20 }))
}

func unsafeScheme(raw string) bool {
	s := normalizedURL(raw)
	return strings.HasPrefix(s, "javascript:") || strings.HasPrefix(s, "vbscript:")
}

func (w *walker) url(at span.Span, name, raw string, dynamicValue bool) {
	prefix := normalizedURL(raw)
	if unsafeScheme(raw) {
		w.note(at, OutcomeInvalid, "url-scheme", "unsafe URL scheme in "+name, "Use an application-validated URL.")
		return
	}
	if !dynamicValue {
		return
	}
	if i := strings.IndexAny(prefix, "/:?#"); i >= 0 && prefix[i] != ':' {
		return
	}
	if strings.HasPrefix(prefix, "https://") || strings.HasPrefix(prefix, "http://") {
		return
	}
	w.note(at, OutcomeDynamic, "url-dynamic", "cannot prove the URL scheme in "+name, "Allow-list URL schemes in Go before rendering. HTML escaping alone does not validate URLs.")
}
func (w *walker) attributeEcho(name string, at span.Span, style string, value term, quoted bool) {
	if !quoted {
		example := "{{ value }}"
		if raw := at.Slice(w.source.text); len(raw) <= 80 && !strings.ContainsAny(raw, "\"\n\r") {
			example = raw
		}
		w.note(at, OutcomeInvalid, "unquoted-attribute", "echo in unquoted "+name+" attribute", "Quote the full attribute value, for example "+name+"=\""+example+"\".")
	}
	if style == "raw" {
		w.note(at, OutcomeInvalid, "raw-attribute", "raw echo inside "+name+" attribute", "Use an escaped echo in a quoted attribute.")
	} else if kind := special(value); kind == "html" || kind == "slot" || kind == "attributes" {
		w.note(at, OutcomeInvalid, "trusted-attribute", "trusted markup inside "+name+" bypasses attribute escaping", "Pass a plain string as the quoted attribute value.")
	}
}

// A zero insertion context is ordinary HTML body output.
type htmlContext struct {
	attr, rawTag string
	quote        byte
}

type htmlRange struct {
	start, end int
	context    htmlContext
}

type htmlPlan struct {
	cmap                   *lexer.CommentMap
	ranges, tags, captures []htmlRange
	output                 []*ast.Node
}

func (w *walker) insertion(n *ast.Node) htmlContext {
	plan := w.source.html
	i := sort.Search(len(plan.captures), func(i int) bool { return plan.captures[i].end > n.Open.Start })
	if i < len(plan.captures) && plan.captures[i].start < n.Open.Start {
		return htmlContext{} // This output is captured as lookup input.
	}
	if w.htmlInput != (htmlContext{}) {
		return w.htmlInput
	}
	ranges := plan.ranges
	i = sort.Search(len(ranges), func(i int) bool { return ranges[i].end > n.Open.Start })
	if i < len(ranges) && ranges[i].start <= n.Open.Start {
		return ranges[i].context
	}
	return htmlContext{}
}

func translationDirective(n *ast.Node) bool {
	return n.Kind == ast.Directive && (n.Name == "lang" || n.Name == "choice")
}

func staticInsertion(name string) bool {
	switch name {
	case "include", "includeif", "includeisolated", "includefirst", "includewhen", "includeunless", "each":
		return true
	}
	return false
}

// These directives may emit arbitrary markup, or output intended for a
// different HTML context. Unknown extensions are diagnosed by directive().
func opaqueInsertion(name string) bool {
	switch name {
	case "yield", "parent", "stack", "extends", "extendsfirst", "component", "componentfirst",
		"csrf", "method", "lang", "choice", "vite", "vitereactrefresh", "json", "js", "class", "style",
		"checked", "selected", "disabled", "readonly", "required", "bool":
		return true
	}
	return false
}

// Mask template syntax with equal-length bytes before tokenizing HTML. Output
// markers are non-space so an include can itself be an unquoted value.
func planHTML(stripped string, cmap *lexer.CommentMap, nodes []*ast.Node) htmlPlan {
	p := htmlPlan{cmap: cmap}
	masked := []byte(stripped)
	mask := func(a span.Span, c byte) {
		lo := cmap.ToStripped(a.Start)
		hi := cmap.ToStripped(a.End)
		for i := lo; i < hi && i < len(masked); i++ {
			masked[i] = c
		}
	}
	var visit func([]*ast.Node)
	visit = func(nodes []*ast.Node) {
		for _, n := range nodes {
			switch n.Kind {
			case ast.Text:
				continue
			case ast.Echo:
				mask(n.Span, 'x')
				p.output = append(p.output, n)
			case ast.Comment, ast.Code:
				mask(n.Span, ' ')
			case ast.Component, ast.Slot, ast.Directive:
				if translationDirective(n) {
					// Even a block's literal body is a lookup key, not HTML
					// emitted in the surrounding context.
					mask(n.Span, 'x')
					if n.Close == "endlang" {
						p.captures = append(p.captures, htmlRange{start: n.Span.Start, end: n.Span.End})
					}
					p.output = append(p.output, n)
					continue
				}
				if n.Kind == ast.Directive && (staticInsertion(n.Name) || opaqueInsertion(n.Name)) {
					mask(n.Open, 'x')
					p.output = append(p.output, n)
				} else {
					mask(n.Open, ' ')
					if n.Kind == ast.Component {
						p.output = append(p.output, n)
					}
				}
				for _, b := range n.Branches {
					mask(b.Span, ' ')
					visit(b.Body)
				}
				visit(n.Body)
			}
		}
	}
	visit(nodes)
	sort.Slice(p.output, func(i, j int) bool { return p.output[i].Open.Start < p.output[j].Open.Start })
	sort.Slice(p.captures, func(i, j int) bool { return p.captures[i].start < p.captures[j].start })
	remapRange := func(lo, hi int) (int, int) {
		s := cmap.Remap(span.Span{Start: lo, End: hi})
		return s.Start, s.End
	}
	z := xhtml.NewTokenizer(bytes.NewReader(masked))
	pos := 0
	rawTag := ""
	for {
		k := z.Next()
		raw := z.Raw()
		at := pos
		pos += len(raw)
		switch k {
		case xhtml.ErrorToken:
			return p
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			ts, te := remapRange(at, pos)
			p.tags = append(p.tags, htmlRange{start: ts, end: te})
			htmlAttrs(raw, func(n string, lo, hi int, quote byte) {
				as, ae := remapRange(at+lo, at+hi)
				p.ranges = append(p.ranges, htmlRange{as, ae, htmlContext{attr: n, quote: quote}})
			})
			name, _ := z.TagName()
			switch string(name) {
			case "iframe", "noembed", "noframes", "noscript", "plaintext", "script", "style", "textarea", "title", "xmp":
				rawTag = string(name)
			}
		case xhtml.TextToken:
			if rawTag != "" {
				rs, re := remapRange(at, pos)
				p.ranges = append(p.ranges, htmlRange{rs, re, htmlContext{rawTag: rawTag}})
			}
		case xhtml.EndTagToken:
			rawTag = ""
		}
	}
}

func (w *walker) checkInheritedText(at span.Span, text string, input htmlContext) {
	if input == (htmlContext{}) {
		return
	}
	var changes bool
	switch {
	case input.rawTag != "":
		changes = strings.Contains(strings.ToLower(text), "</"+input.rawTag)
	case input.quote != 0:
		changes = strings.IndexByte(text, input.quote) >= 0
	default:
		changes = text == "" || strings.ContainsAny(text, " \t\r\n\f>\"'=<`")
	}
	if changes {
		w.deferSite(at, "html-context-dynamic", "included text can change the surrounding HTML context")
	}
}

func (p htmlPlan) insideTag(at int) bool {
	i := sort.Search(len(p.tags), func(i int) bool { return p.tags[i].end > at })
	return i < len(p.tags) && p.tags[i].start < at
}

func (w *walker) htmlOutput() {
	p := w.source.html
	if input := w.htmlInput; input != (htmlContext{}) {
		// In an inherited attribute or raw-text context, the child's literal
		// content is not standalone HTML. Warn if it can end that context.
		var checkText func([]*ast.Node)
		checkText = func(nodes []*ast.Node) {
			for _, n := range nodes {
				if translationDirective(n) {
					continue
				}
				if n.Kind == ast.Text {
					w.checkInheritedText(n.Span, n.Text, input)
				}
				checkText(n.Body)
				for _, b := range n.Branches {
					checkText(b.Body)
				}
			}
		}
		checkText(w.source.tree.Nodes)
	}
	for _, n := range p.output {
		ctx := w.insertion(n)
		if n.Kind == ast.Echo {
			v := w.echoValues[n.Span.Start]
			if ctx.attr != "" {
				w.attributeEcho(ctx.attr, n.Span, n.Name, v, ctx.quote != 0)
			} else if ctx.rawTag != "" && (n.Name == "raw" || special(v) == "html" || special(v) == "slot" || special(v) == "attributes") {
				w.deferSite(n.Open, "html-context-dynamic", "trusted output can change the surrounding raw-text context")
			}
		} else if ctx != (htmlContext{}) && (n.Kind == ast.Component || opaqueInsertion(n.Name)) ||
			translationDirective(n) && p.insideTag(n.Open.Start) {
			w.deferSite(n.Open, "html-context-dynamic", "cannot establish how this output changes the surrounding HTML context")
		}
	}
	if w.htmlInput != (htmlContext{}) {
		return // An attribute's URL is checked at its insertion site.
	}
	src := w.source.text
	for _, r := range p.ranges {
		name := r.context.attr
		if !urlAttribute(name) {
			continue
		}
		var prefix strings.Builder
		prev := r.start
		dynamicValue := false
		i := sort.Search(len(p.output), func(i int) bool { return p.output[i].Open.Start >= r.start })
		for ; i < len(p.output) && p.output[i].Open.Start < r.end; i++ {
			n := p.output[i]
			prefix.WriteString(p.cmap.StripSlice(src, prev, n.Open.Start))
			if s, ok := w.echoValues[n.Span.Start].str(); n.Kind == ast.Echo && ok {
				prefix.WriteString(s)
			} else {
				dynamicValue = true
				break
			}
			prev = min(n.Span.End, r.end)
		}
		if !dynamicValue {
			prefix.WriteString(p.cmap.StripSlice(src, prev, r.end))
		}
		w.url(span.Span{File: 1, Start: r.start, End: r.end}, name, prefix.String(), dynamicValue)
	}
}

func htmlSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// htmlAttrs reads attribute spans from a token already identified as a start tag.
func htmlAttrs(raw []byte, visit func(string, int, int, byte)) {
	i := 1
	for i < len(raw) && !htmlSpace(raw[i]) && raw[i] != '>' && raw[i] != '/' {
		i++
	}
	spaces := func() {
		for i < len(raw) && htmlSpace(raw[i]) {
			i++
		}
	}
	for i < len(raw) {
		spaces()
		if i >= len(raw) || raw[i] == '>' {
			break
		}
		if raw[i] == '/' {
			i++
			continue
		}
		start := i
		for i < len(raw) && !htmlSpace(raw[i]) && raw[i] != '=' && raw[i] != '>' && raw[i] != '/' {
			i++
		}
		if start == i {
			i++
			continue
		}
		name := strings.ToLower(string(raw[start:i]))
		spaces()
		if i >= len(raw) || raw[i] != '=' {
			continue
		}
		i++
		spaces()
		if i >= len(raw) {
			break
		}
		quoted := raw[i] == '"' || raw[i] == '\''
		if quoted {
			delimiter := raw[i]
			i++
			start = i
			for i < len(raw) && raw[i] != delimiter {
				i++
			}
			visit(name, start, i, delimiter)
			if i < len(raw) {
				i++
			}
		} else {
			start = i
			for i < len(raw) && !htmlSpace(raw[i]) && raw[i] != '>' {
				i++
			}
			visit(name, start, i, 0)
		}
	}
}
