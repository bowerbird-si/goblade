package mail

import (
	"bytes"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	mdhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
)

var markdown = goldmark.New(
	goldmark.WithExtensions(extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute))),
	goldmark.WithRendererOptions(mdhtml.WithXHTML(), mdhtml.WithUnsafe(),
		renderer.WithNodeRenderers(util.Prioritized(markdownLinks{}, 100))),
)

// Markdown converts trusted Markdown to HTML using CommonMark and tables.
// For example, Markdown("Hello **world**") returns a paragraph with bold text.
// Like Laravel, this preserves raw HTML. Do not pass untrusted Markdown.
func Markdown(source string) (goblade.HTML, error) {
	if len(source) > maxMarkdown {
		return goblade.HTML{}, goblade.ErrLimit
	}
	source = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(source)
	out := boundedBuffer{limit: maxHTML}
	if err := markdown.Convert([]byte(source), &out); err != nil {
		return goblade.HTML{}, err
	}
	if out.Len() != 0 && out.Bytes()[out.Len()-1] != '\n' {
		out.write("\n")
	}
	if out.err != nil {
		return goblade.HTML{}, out.err
	}
	return goblade.TrustedHTML(out.String()), nil
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
	err   error
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		b.err = goblade.ErrLimit
		return 0, b.err
	}
	return b.Buffer.Write(p)
}

func (b *boundedBuffer) write(s string) {
	if b.err != nil {
		return
	}
	if len(s) > b.limit-b.Len() {
		b.err = goblade.ErrLimit
		return
	}
	_, _ = b.Buffer.WriteString(s)
}

func safeURL(raw string, raster bool) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	// Browsers ignore ASCII line breaks and tabs when interpreting a URL.
	s = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(s)
	switch {
	case strings.HasPrefix(s, "javascript:"), strings.HasPrefix(s, "vbscript:"), strings.HasPrefix(s, "file:"):
		return false
	case strings.HasPrefix(s, "data:"):
		if !raster {
			return false
		}
		mime, _, _ := strings.Cut(strings.TrimPrefix(s, "data:"), ";")
		switch mime {
		case "image/png", "image/gif", "image/jpeg", "image/webp":
			return true
		}
		return false
	}
	return true
}

type markdownLinks struct{}

func (markdownLinks) RegisterFuncs(register renderer.NodeRendererFuncRegisterer) {
	register.Register(ast.KindLink, renderLink)
	register.Register(ast.KindImage, renderImage)
	register.Register(ast.KindAutoLink, renderAutoLink)
}

func mdAttr(w util.BufWriter, key string, val []byte) {
	_, _ = w.WriteString(" " + key + "=\"")
	_, _ = w.Write(util.EscapeHTML(val))
	_ = w.WriteByte('"')
}

func mdTitle(w util.BufWriter, title []byte) {
	if len(title) == 0 {
		return
	}
	_, _ = w.WriteString(` title="`)
	mdhtml.DefaultWriter.Write(w, title)
	_ = w.WriteByte('"')
}

func renderLink(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*ast.Link)
	if entering {
		_, _ = w.WriteString("<a")
		dest := util.URLEscape(n.Destination, true)
		if safeURL(string(dest), true) {
			mdAttr(w, "href", dest)
		}
		mdTitle(w, n.Title)
		_ = w.WriteByte('>')
	} else {
		_, _ = w.WriteString("</a>")
	}
	return ast.WalkContinue, nil
}

func renderAutoLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.AutoLink)
	dest := util.URLEscape(n.URL(source), false)
	if n.AutoLinkType == ast.AutoLinkEmail && !bytes.HasPrefix(dest, []byte("mailto:")) {
		dest = append([]byte("mailto:"), dest...)
	}
	_, _ = w.WriteString("<a")
	if safeURL(string(dest), true) {
		mdAttr(w, "href", dest)
	}
	_ = w.WriteByte('>')
	_, _ = w.Write(util.EscapeHTML(n.Label(source)))
	_, _ = w.WriteString("</a>")
	return ast.WalkContinue, nil
}

func renderImage(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	_, _ = w.WriteString("<img")
	dest := util.URLEscape(n.Destination, true)
	if !safeURL(string(dest), true) {
		dest = nil
	}
	mdAttr(w, "src", dest)
	_, _ = w.WriteString(` alt="`)
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		if err := ast.Walk(child, func(n ast.Node, in bool) (ast.WalkStatus, error) {
			if !in {
				return ast.WalkContinue, nil
			}
			switch n := n.(type) {
			case *ast.Text:
				mdhtml.DefaultWriter.Write(w, n.Segment.Value(source))
				if n.SoftLineBreak() || n.HardLineBreak() {
					_ = w.WriteByte('\n')
				}
			case *ast.String:
				mdhtml.DefaultWriter.Write(w, n.Value)
			case *ast.RawHTML:
				for i := range n.Segments.Len() {
					s := n.Segments.At(i)
					_, _ = w.Write(util.EscapeHTML(s.Value(source)))
				}
			}
			return ast.WalkContinue, nil
		}); err != nil {
			return ast.WalkStop, err
		}
	}
	_ = w.WriteByte('"')
	mdTitle(w, n.Title)
	_, _ = w.WriteString(" />")
	return ast.WalkSkipChildren, nil
}

var (
	lineRun = regexp.MustCompile(`[\r\n]{2,}`)
	entity  = regexp.MustCompile(`&(?:[a-zA-Z][a-zA-Z0-9]*|#[0-9]+|#[xX][0-9A-Fa-f]+);`)
)

func normalizeText(s string) string {
	s = lineRun.ReplaceAllString(s, "\n\n")
	return entity.ReplaceAllStringFunc(s, func(e string) string {
		// PHP uses ENT_HTML401 (not HTML5) and decodes each entity only once.
		if strings.HasPrefix(e, "&#") {
			n := e[2 : len(e)-1]
			base := 10
			if strings.HasPrefix(n, "x") || strings.HasPrefix(n, "X") {
				base = 16
				n = n[1:]
			}
			code, err := strconv.ParseUint(n, base, 32)
			if err != nil || code > 0x10ffff || code >= 0xd800 && code <= 0xdfff || code < 32 && code != 9 && code != 10 && code != 13 {
				return e
			}
			return string(rune(code))
		}
		if _, ok := html401Entities[e[1:len(e)-1]]; ok {
			return html.UnescapeString(e)
		}
		return e
	})
}

func stripMarkup(input any) (string, error) {
	var source string
	switch v := input.(type) {
	case goblade.Slot:
		source = v.String()
	case goblade.HTML:
		source = v.String()
	case string:
		source = v
	case nil:
	default:
		return "", fmt.Errorf("goblade/mail: expected a text slot")
	}
	z := xhtml.NewTokenizer(strings.NewReader(source))
	var out strings.Builder
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return strings.ReplaceAll(out.String(), "\x00", ""), nil
		case xhtml.TextToken:
			out.Write(z.Raw())
		}
		// PHP strip_tags retains script/style text but removes tags inside it.
		z.NextIsNotRawText()
	}
}
