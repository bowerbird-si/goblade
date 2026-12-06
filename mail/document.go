package mail

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/bowerbird-si/goblade"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const defaultDoctype = `<!DOCTYPE html PUBLIC "-//W3C//DTD HTML 4.0 Transitional//EN" "http://www.w3.org/TR/REC-html40/loose.dtd">`

var voidElements = wordSet("area base br col embed hr img input keygen link meta param source track wbr")
var blockElements = wordSet("address blockquote body caption center dd dir div dl dt fieldset form frameset h1 h2 h3 h4 h5 h6 head hr html isindex li menu noframes noscript ol p pre table tbody td tfoot th thead tr ul")
var rawTextElements = wordSet("script style xmp iframe noembed noframes plaintext")

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(s) {
		m[k] = true
	}
	return m
}

type document struct {
	root     *xhtml.Node
	elements []*xhtml.Node
	doctype  string
}

// Parse an email document in source order without inserting an HTML5 tbody.
// Laravel's HTML4 tree treats an explicit table > tr as a direct child and
// selectors must see that same tree. The tokenizer still handles comments,
// entities, foreign names, and the raw-text state of script and style.
func parseDocument(ctx context.Context, s string) (document, error) {
	out := document{doctype: defaultDoctype}
	tree := &xhtml.Node{Type: xhtml.DocumentNode}
	stack := []*xhtml.Node{tree}
	z := xhtml.NewTokenizer(strings.NewReader(s))
	z.SetMaxBuf(maxHTML)
	for tokens := 0; ; tokens++ {
		if err := ctx.Err(); err != nil {
			return document{}, err
		}
		kind := z.Next()
		if kind == xhtml.ErrorToken {
			if z.Err() != io.EOF {
				return document{}, z.Err()
			}
			break
		}
		if tokens >= 131_072 {
			return document{}, goblade.ErrLimit
		}
		t := z.Token()
		parent := stack[len(stack)-1]
		switch kind {
		case xhtml.DoctypeToken:
			raw := string(z.Raw())
			if strings.EqualFold(t.Data, "html") {
				out.doctype = "<!doctype html>"
			} else {
				i := strings.IndexByte(raw, ' ')
				if i >= 0 {
					out.doctype = "<!DOCTYPE" + raw[i:]
				}
			}
		case xhtml.TextToken:
			parent.AppendChild(&xhtml.Node{Type: xhtml.TextNode, Data: t.Data})
		case xhtml.CommentToken:
			parent.AppendChild(&xhtml.Node{Type: xhtml.CommentNode, Data: t.Data})
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			stack = closeOptional(stack, t.Data)
			parent = stack[len(stack)-1]
			n := &xhtml.Node{Type: xhtml.ElementNode, Data: t.Data, DataAtom: t.DataAtom}
			seen := map[string]bool{}
			for _, a := range t.Attr {
				if !seen[a.Key] {
					n.Attr = append(n.Attr, a)
					seen[a.Key] = true
				}
			}
			parent.AppendChild(n)
			out.elements = append(out.elements, n)
			if t.Data == "html" && out.root == nil {
				out.root = n
			}
			if !voidElements[t.Data] && kind != xhtml.SelfClosingTagToken {
				if len(stack) >= 256 {
					return document{}, goblade.ErrLimit
				}
				stack = append(stack, n)
			}
		case xhtml.EndTagToken:
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].Data == t.Data {
					stack = stack[:i]
					break
				}
			}
		}
	}
	if out.root == nil {
		if strings.TrimSpace(s) == "" {
			return out, fmt.Errorf("goblade/mail: empty HTML document")
		}
		root := &xhtml.Node{Type: xhtml.ElementNode, Data: "html", DataAtom: atom.Html}
		body := &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body}
		root.AppendChild(body)
		for tree.FirstChild != nil {
			c := tree.FirstChild
			tree.RemoveChild(c)
			body.AppendChild(c)
		}
		out.root = root
		out.elements = append([]*xhtml.Node{root, body}, out.elements...)
	}
	return out, nil
}

func closeOptional(stack []*xhtml.Node, tag string) []*xhtml.Node {
	for i := len(stack) - 1; i > 0; i-- {
		name := stack[i].Data
		switch {
		case name == "p" && blockElements[tag] && tag != "body" && tag != "html":
			return stack[:i]
		case (tag == "td" || tag == "th") && (name == "td" || name == "th"):
			return stack[:i]
		case tag == "tr" && name == "tr":
			return stack[:i]
		case tag == "li" && name == "li":
			return stack[:i]
		case (tag == "dt" || tag == "dd") && (name == "dt" || name == "dd"):
			return stack[:i]
		case tag == "a" && name == "a":
			return stack[:i]
		case name == "table" || name == "ul" || name == "ol" || name == "dl" || name == "body":
			return stack
		}
	}
	return stack
}

var textEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
var doubleQuote = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;")

func (d document) render() (string, error) {
	b := boundedBuffer{limit: maxHTML}
	b.write(d.doctype)
	b.write("\n")
	serialize(&b, d.root)
	if b.err != nil {
		return "", b.err
	}
	return b.String(), nil
}

func serialize(b *boundedBuffer, n *xhtml.Node) {
	if b.err != nil {
		return
	}
	switch n.Type {
	case xhtml.TextNode:
		if n.Parent != nil && rawTextElements[n.Parent.Data] {
			b.write(n.Data)
		} else {
			b.write(textEscape.Replace(n.Data))
		}
	case xhtml.CommentNode:
		b.write("<!--")
		b.write(n.Data)
		b.write("-->")
	case xhtml.ElementNode:
		b.write("<")
		b.write(n.Data)
		for _, a := range n.Attr {
			val := a.Val
			if urlAttribute(a.Key) {
				val = escapeURI(val)
			}
			b.write(" ")
			b.write(a.Key)
			b.write("=")
			if strings.Contains(val, "\"") && !strings.Contains(val, "'") {
				b.write("'")
				b.write(textEscape.Replace(val))
				b.write("'")
			} else {
				b.write("\"")
				b.write(doubleQuote.Replace(val))
				b.write("\"")
			}
		}
		b.write(">")
		if voidElements[n.Data] {
			return
		}
		first, last := n.FirstChild, n.LastChild
		hasSiblings := first != last
		if hasSiblings && blockElements[n.Data] && first.Type == xhtml.ElementNode && n.Data != "p" && n.Data != "pre" {
			b.write("\n")
		}
		for child := first; child != nil; child = child.NextSibling {
			if prior := child.PrevSibling; prior != nil && prior.Type == xhtml.ElementNode && blockElements[prior.Data] && child.Type == xhtml.ElementNode && n.Data != "pre" {
				b.write("\n")
			}
			serialize(b, child)
		}
		if hasSiblings && blockElements[n.Data] && last.Type == xhtml.ElementNode && n.Data != "p" && n.Data != "pre" {
			b.write("\n")
		}
		b.write("</")
		b.write(n.Data)
		b.write(">")
	}
}

func urlAttribute(key string) bool {
	switch key {
	case "href", "src", "action", "background", "cite", "longdesc", "usemap", "formaction", "poster":
		return true
	}
	return false
}

// libxml's HTML serializer escapes non-ASCII URI bytes and delimiters but
// preserves existing percent escapes and ordinary URL punctuation.
func escapeURI(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'();/?:@&=+$,%#", c) >= 0 {
			continue
		}
		b.WriteString(s[start:i])
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
		start = i + 1
	}
	if start == 0 {
		return s
	}
	b.WriteString(s[start:])
	return b.String()
}
