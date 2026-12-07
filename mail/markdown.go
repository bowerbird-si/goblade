package mail

import (
	"bytes"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	mdhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
)

var mailTableCellsKey = parser.NewContextKey()

var markdown = goldmark.New(
	goldmark.WithExtensions(mailMarkdownTable{}),
	goldmark.WithRendererOptions(mdhtml.WithXHTML(), mdhtml.WithUnsafe(),
		renderer.WithNodeRenderers(util.Prioritized(markdownLinks{}, 100))),
)

type mailMarkdownTable struct{}

func (mailMarkdownTable) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithParagraphTransformers(util.Prioritized(mailTableTransformer{}, 200)))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(extension.NewTableHTMLRenderer(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)), 500)))
}

var (
	mailTableDelimLeft   = regexp.MustCompile(`^\s*:\-+\s*$`)
	mailTableDelimRight  = regexp.MustCompile(`^\s*\-+:\s*$`)
	mailTableDelimCenter = regexp.MustCompile(`^\s*:\-+:\s*$`)
	mailTableDelimNone   = regexp.MustCompile(`^\s*\-+\s*$`)
)

type mailTableTransformer struct{}

func isMailTableDelimiterLine(bs []byte) bool {
	if w, _ := util.IndentWidth(bs, 0); w > 3 {
		return false
	}
	allDash := true
	for _, b := range bs {
		if b != '-' {
			allDash = false
		}
		if !(util.IsSpace(b) || b == '-' || b == '|' || b == ':') {
			return false
		}
	}
	return !allDash
}

func parseMailTableDelimiter(segment text.Segment, source []byte) []extast.Alignment {
	line := segment.Value(source)
	if !isMailTableDelimiterLine(line) {
		return nil
	}
	cols := bytes.Split(line, []byte{'|'})
	if util.IsBlank(cols[0]) {
		cols = cols[1:]
	}
	if len(cols) > 0 && util.IsBlank(cols[len(cols)-1]) {
		cols = cols[:len(cols)-1]
	}
	if len(cols) == 0 {
		return nil
	}
	alignments := make([]extast.Alignment, 0, len(cols))
	for _, col := range cols {
		switch {
		case mailTableDelimLeft.Match(col):
			alignments = append(alignments, extast.AlignLeft)
		case mailTableDelimRight.Match(col):
			alignments = append(alignments, extast.AlignRight)
		case mailTableDelimCenter.Match(col):
			alignments = append(alignments, extast.AlignCenter)
		case mailTableDelimNone.Match(col):
			alignments = append(alignments, extast.AlignNone)
		default:
			return nil
		}
	}
	return alignments
}

func splitMailTableRow(segment text.Segment, source []byte) []text.Segment {
	segment = segment.TrimLeftSpace(source)
	segment = segment.TrimRightSpace(source)
	line := segment.Value(source)
	pos := 0
	limit := len(line)
	if limit > 0 && line[pos] == '|' {
		pos++
	}
	if limit > pos && line[limit-1] == '|' && (limit-1 == pos || line[limit-2] != '\\') {
		limit--
	}
	var cells []text.Segment
	trailingPipe := false
	for pos < limit {
		closure := pos
		for closure < limit {
			if line[closure] == '|' && (closure == pos || line[closure-1] != '\\') {
				break
			}
			closure++
		}
		seg := text.NewSegment(segment.Start+pos, segment.Start+closure)
		seg = seg.TrimLeftSpace(source)
		seg = seg.TrimRightSpace(source)
		cells = append(cells, seg)
		trailingPipe = closure < limit
		pos = closure + 1
	}
	if trailingPipe {
		cells = append(cells, text.NewSegment(segment.Start+limit, segment.Start+limit))
	}
	return cells
}

func unescapeMailTableCell(seg text.Segment, source []byte) text.Segment {
	w := seg.Start
	for r := seg.Start; r < seg.Stop; r++ {
		if source[r] == '\\' && r+1 < seg.Stop && source[r+1] == '|' {
			source[w] = '|'
			w++
			r++
			continue
		}
		source[w] = source[r]
		w++
	}
	for k := w; k < seg.Stop; k++ {
		source[k] = ' '
	}
	seg.Stop = w
	return seg
}

func buildMailTableRow(cells []text.Segment, alignments []extast.Alignment, source []byte) *extast.TableRow {
	row := extast.NewTableRow(alignments)
	for i := 0; i < len(alignments); i++ {
		cell := extast.NewTableCell()
		cell.Alignment = alignments[i]
		if i < len(cells) {
			seg := unescapeMailTableCell(cells[i], source)
			if seg.Len() > 0 {
				cell.Lines().Append(seg)
			}
		}
		row.AppendChild(row, cell)
	}
	return row
}

const maxMailTableCells = 50_000

func (mailTableTransformer) Transform(n *ast.Paragraph, r text.Reader, pc parser.Context) {
	lines := n.Lines()
	if lines.Len() < 2 {
		return
	}
	source := r.Source()
	for i := 1; i < lines.Len(); i++ {
		line := lines.At(i)
		prev := lines.At(i - 1)
		if bytes.IndexByte(line.Value(source), '|') < 0 && bytes.IndexByte(prev.Value(source), '|') < 0 {
			continue
		}
		alignments := parseMailTableDelimiter(line, source)
		if alignments == nil {
			continue
		}
		headerCells := splitMailTableRow(prev, source)
		if len(headerCells) != len(alignments) {
			continue
		}
		usedCells, _ := pc.Get(mailTableCellsKey).(int)
		remaining := maxMailTableCells - usedCells
		rows := lines.Len() - i
		if remaining <= 0 || (len(alignments) > 0 && rows > remaining/len(alignments)) {
			return
		}
		pc.Set(mailTableCellsKey, usedCells+rows*len(alignments))
		table := extast.NewTable()
		table.Alignments = alignments
		table.AppendChild(table, extast.NewTableHeader(buildMailTableRow(headerCells, alignments, source)))
		for j := i + 1; j < lines.Len(); j++ {
			rowCells := splitMailTableRow(lines.At(j), source)
			table.AppendChild(table, buildMailTableRow(rowCells, alignments, source))
		}
		n.Lines().SetSliced(0, i-1)
		n.Parent().InsertAfter(n.Parent(), n, table)
		if n.Lines().Len() == 0 {
			n.Parent().RemoveChild(n.Parent(), n)
		} else {
			last := n.Lines().At(i - 2)
			if last.Stop > last.Start && source[last.Stop-1] == '\n' {
				last.Stop--
			}
			n.Lines().Set(i-2, last)
		}
		return
	}
}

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
	if b.err != nil {
		return 0, b.err
	}
	if len(p) > b.limit-b.Len() {
		b.err = goblade.ErrLimit
		return 0, b.err
	}
	return b.Buffer.Write(p)
}

func (b *boundedBuffer) WriteString(s string) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if len(s) > b.limit-b.Len() {
		b.err = goblade.ErrLimit
		return 0, b.err
	}
	return b.Buffer.WriteString(s)
}

func (b *boundedBuffer) WriteByte(c byte) error {
	if b.err != nil {
		return b.err
	}
	if 1 > b.limit-b.Len() {
		b.err = goblade.ErrLimit
		return b.err
	}
	return b.Buffer.WriteByte(c)
}

func (b *boundedBuffer) WriteRune(r rune) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	n := utf8.RuneLen(r)
	if n < 0 {
		n = utf8.RuneLen(utf8.RuneError)
	}
	if n > b.limit-b.Len() {
		b.err = goblade.ErrLimit
		return 0, b.err
	}
	return b.Buffer.WriteRune(r)
}

func (b *boundedBuffer) Flush() error   { return b.err }
func (b *boundedBuffer) Buffered() int  { return 0 }
func (b *boundedBuffer) Available() int { return max(0, b.limit-b.Len()) }

func (b *boundedBuffer) write(s string) {
	_, _ = b.WriteString(s)
}

func bufferErr(w util.BufWriter) error {
	if lb, ok := w.(*boundedBuffer); ok {
		return lb.err
	}
	return nil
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
	register.Register(ast.KindHTMLBlock, renderHTMLBlock)
	register.Register(ast.KindLink, renderLink)
	register.Register(ast.KindImage, renderImage)
	register.Register(ast.KindAutoLink, renderAutoLink)
}

func renderHTMLBlock(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if err := bufferErr(w); err != nil {
		return ast.WalkStop, err
	}
	if !entering {
		return ast.WalkContinue, nil
	}
	h := node.(*ast.HTMLBlock)
	var last byte
	for i := 0; i < h.Lines().Len(); i++ {
		seg := h.Lines().At(i)
		line := seg.Value(source)
		if len(line) > 0 {
			if _, err := w.Write(line); err != nil {
				return ast.WalkStop, err
			}
			last = line[len(line)-1]
		}
	}
	if h.HasClosure() {
		seg := h.ClosureLine
		line := seg.Value(source)
		if len(line) > 0 {
			if _, err := w.Write(line); err != nil {
				return ast.WalkStop, err
			}
			last = line[len(line)-1]
		}
	}
	if last != '\n' {
		if err := w.WriteByte('\n'); err != nil {
			return ast.WalkStop, err
		}
	}
	return ast.WalkContinue, nil
}

func mdAttr(w util.BufWriter, key string, val []byte) error {
	if _, err := w.WriteString(" " + key + "=\""); err != nil {
		return err
	}
	if _, err := w.Write(util.EscapeHTML(val)); err != nil {
		return err
	}
	return w.WriteByte('"')
}

func mdTitle(w util.BufWriter, title []byte) error {
	if len(title) == 0 {
		return nil
	}
	if _, err := w.WriteString(` title="`); err != nil {
		return err
	}
	mdhtml.DefaultWriter.Write(w, title)
	if err := bufferErr(w); err != nil {
		return err
	}
	return w.WriteByte('"')
}

func renderLink(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if err := bufferErr(w); err != nil {
		return ast.WalkStop, err
	}
	n := node.(*ast.Link)
	if entering {
		if _, err := w.WriteString("<a"); err != nil {
			return ast.WalkStop, err
		}
		dest := util.URLEscape(n.Destination, true)
		// Match Laravel/CommonMark's RegexHelper::isLinkPotentiallyUnsafe (allows raster data:image/*).
		if safeURL(string(dest), true) {
			if err := mdAttr(w, "href", dest); err != nil {
				return ast.WalkStop, err
			}
		}
		if err := mdTitle(w, n.Title); err != nil {
			return ast.WalkStop, err
		}
		if err := w.WriteByte('>'); err != nil {
			return ast.WalkStop, err
		}
	} else {
		if _, err := w.WriteString("</a>"); err != nil {
			return ast.WalkStop, err
		}
	}
	return ast.WalkContinue, nil
}

func renderAutoLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if err := bufferErr(w); err != nil {
		return ast.WalkStop, err
	}
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.AutoLink)
	dest := util.URLEscape(n.URL(source), false)
	if n.AutoLinkType == ast.AutoLinkEmail && !bytes.HasPrefix(dest, []byte("mailto:")) {
		dest = append([]byte("mailto:"), dest...)
	}
	if _, err := w.WriteString("<a"); err != nil {
		return ast.WalkStop, err
	}
	// Match Laravel/CommonMark's RegexHelper::isLinkPotentiallyUnsafe (allows raster data:image/*).
	if safeURL(string(dest), true) {
		if err := mdAttr(w, "href", dest); err != nil {
			return ast.WalkStop, err
		}
	}
	if err := w.WriteByte('>'); err != nil {
		return ast.WalkStop, err
	}
	if _, err := w.Write(util.EscapeHTML(n.Label(source))); err != nil {
		return ast.WalkStop, err
	}
	if _, err := w.WriteString("</a>"); err != nil {
		return ast.WalkStop, err
	}
	return ast.WalkContinue, nil
}

func renderImage(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if err := bufferErr(w); err != nil {
		return ast.WalkStop, err
	}
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	if _, err := w.WriteString("<img"); err != nil {
		return ast.WalkStop, err
	}
	dest := util.URLEscape(n.Destination, true)
	if !safeURL(string(dest), true) {
		dest = nil
	}
	if err := mdAttr(w, "src", dest); err != nil {
		return ast.WalkStop, err
	}
	if _, err := w.WriteString(` alt="`); err != nil {
		return ast.WalkStop, err
	}
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		if err := ast.Walk(child, func(n ast.Node, in bool) (ast.WalkStatus, error) {
			if err := bufferErr(w); err != nil {
				return ast.WalkStop, err
			}
			if !in {
				return ast.WalkContinue, nil
			}
			switch n := n.(type) {
			case *ast.Text:
				mdhtml.DefaultWriter.Write(w, n.Segment.Value(source))
				if err := bufferErr(w); err != nil {
					return ast.WalkStop, err
				}
				if n.SoftLineBreak() || n.HardLineBreak() {
					if err := w.WriteByte('\n'); err != nil {
						return ast.WalkStop, err
					}
				}
			case *ast.String:
				mdhtml.DefaultWriter.Write(w, n.Value)
				if err := bufferErr(w); err != nil {
					return ast.WalkStop, err
				}
			case *ast.RawHTML:
				for i := range n.Segments.Len() {
					s := n.Segments.At(i)
					if _, err := w.Write(util.EscapeHTML(s.Value(source))); err != nil {
						return ast.WalkStop, err
					}
				}
			}
			return ast.WalkContinue, nil
		}); err != nil {
			return ast.WalkStop, err
		}
	}
	if err := w.WriteByte('"'); err != nil {
		return ast.WalkStop, err
	}
	if err := mdTitle(w, n.Title); err != nil {
		return ast.WalkStop, err
	}
	if _, err := w.WriteString(" />"); err != nil {
		return ast.WalkStop, err
	}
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
