package migrate

import (
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/migrate/php"
)

func (m *migration) tag(t lexer.Token, raw string, offset int) string {
	bodyAt, bodyEnd := t.Body.Start-t.Span.Start, t.Body.End-t.Span.Start
	head := raw[:bodyAt]
	if namespace, _, ok := strings.Cut(t.TagKey, ":"); ok {
		if renamed := m.cfg.Renames.Tags[namespace]; renamed != "" {
			start := 1
			if t.Closing {
				start++
			}
			head = head[:start] + renamed + head[start+len(namespace):]
		}
	}
	if t.Closing {
		return head + raw[bodyAt:]
	}
	body := raw[bodyAt:bodyEnd]
	rdr := lexer.NewEchoReader([]byte(body), lexer.LosslessMode)
	var out, markers strings.Builder
	for i := 0; i < len(body); {
		start := i
		if isSpace(rune(body[i])) {
			out.WriteByte(body[i])
			i++
			continue
		}
		if j := rdr.BladeCommentEnd(i); j >= 0 {
			out.WriteString(body[i:j])
			i = j
			continue
		}
		if x, ok := rdr.Read(0, i); ok && x.Kind == lexer.Echo {
			i = x.Span.End
			a, e := m.echoBody(x.Body.Slice(body), x.Name == "raw")
			if e != nil {
				markers.WriteString(m.marker("attribute", offset+bodyAt+start, body[start:i], e.Error()))
			} else {
				out.WriteString(replaceBody(x, x.Span.Slice(body), a.code))
			}
			continue
		}
		for i < len(body) && !isSpace(rune(body[i])) && !strings.ContainsRune("=('\"<>", rune(body[i])) {
			i++
		}
		if i == start {
			out.WriteByte(body[i])
			i++
			continue
		}
		name := body[start:i]
		endName := i
		for i < len(body) && isSpace(rune(body[i])) {
			i++
		}
		if (name == "@class" || name == "@style") && i < len(body) && body[i] == '(' {
			if j := rdr.ArgumentEnd(i); j >= 0 {
				n, e := php.Expressions(body[i+1 : j])
				if e == nil && len(n) == 1 {
					a, err := m.expr(n[0])
					if err == nil {
						out.WriteString(body[start:i+1] + a.code + ")")
						i = j + 1
						continue
					}
					e = err
				}
				if e == nil {
					e = strconv.ErrSyntax
				}
				markers.WriteString(m.marker("attribute", offset+bodyAt+start, body[start:j+1], e.Error()))
				i = j + 1
				continue
			}
		}
		if i == len(body) || body[i] != '=' {
			if strings.HasPrefix(name, ":$") {
				v := name[2:]
				if php.Identifier(v) {
					m.use(v)
					out.WriteString(":" + v + "=" + strconv.Quote(variable(v)))
				} else {
					markers.WriteString(m.marker("attribute", offset+bodyAt+start, name, "invalid component shorthand"))
				}
			} else if renamed := m.cfg.Renames.Attributes[name]; renamed != "" {
				out.WriteString(renamed)
			} else {
				out.WriteString(name)
			}
			i = endName
			continue
		}
		i++
		for i < len(body) && isSpace(rune(body[i])) {
			i++
		}
		if i == len(body) {
			markers.WriteString(m.marker("attribute", offset+bodyAt+start, body[start:i], "missing attribute value"))
			break
		}
		valueStart := i
		q := byte(0)
		if body[i] == '\'' || body[i] == '"' {
			q = body[i]
			end := rdr.AttributeQuoteEnd(i)
			if end < 0 {
				markers.WriteString(m.marker("attribute", offset+bodyAt+start, body[start:], "unclosed attribute"))
				break
			}
			valueStart = i + 1
			i = end
		} else {
			for i < len(body) && !isSpace(rune(body[i])) {
				if x, ok := rdr.Read(0, i); ok {
					i = x.Span.End
				} else {
					i++
				}
			}
		}
		valueEnd := i
		if q != 0 {
			i++
		}
		head := body[start:valueStart]
		if renamed := m.cfg.Renames.Attributes[name]; renamed != "" {
			head = renamed + head[len(name):]
		}
		val := body[valueStart:valueEnd]
		if strings.HasPrefix(name, ":") && !strings.HasPrefix(name, "::") {
			ns, e := php.Expressions(val)
			var a expression
			if e == nil && len(ns) == 1 {
				a, e = m.expr(ns[0])
			} else if e == nil {
				e = strconv.ErrSyntax
			}
			if e != nil {
				markers.WriteString(m.marker("attribute", offset+bodyAt+start, body[start:i], e.Error()))
				continue
			}
			// Choose an outer delimiter absent from the Go string literals.
			// If both occur, replace literal apostrophes with a string escape.
			if q == 0 || strings.ContainsRune(a.code, rune(q)) {
				q = '\''
				if valueStart > 0 && (body[valueStart-1] == '\'' || body[valueStart-1] == '"') {
					head = head[:len(head)-1]
				}
				head += string(q)
				a.code = strings.ReplaceAll(a.code, "'", `\x27`)
			}
			out.WriteString(head + a.code + string(q))
		} else {
			v := m.attributeText(val, offset+bodyAt+valueStart, &markers)
			out.WriteString(head + v + body[valueEnd:i])
		}
	}
	return markers.String() + head + out.String() + raw[bodyEnd:]
}

func (m *migration) attributeText(s string, offset int, markers *strings.Builder) string {
	var out strings.Builder
	lexed := lexer.Lex(0, s, m.table, lexer.LosslessMode, MaxSourceBytes)
	for _, t := range lexed.Tokens {
		raw := t.Span.Slice(s)
		switch t.Kind {
		case lexer.Text, lexer.Comment, lexer.Verbatim, lexer.Escaped:
			out.WriteString(raw)
		case lexer.Echo:
			body := t.Body.Slice(s)
			a, e := m.echoBody(body, t.Name == "raw")
			if e != nil {
				if php.ExpressionMayExit(body) {
					m.aborted = true
				}
				markers.WriteString(m.marker("attribute", offset+t.Span.Start, raw, e.Error()))
			} else {
				out.WriteString(replaceBody(t, raw, a.code))
			}
		case lexer.Directive:
			var body string
			if t.Body != nil {
				body = t.Body.Slice(s)
			}
			converted, _, e := m.directive(t, raw, body)
			if e != nil {
				if t.Name == "php" && php.ControlContinues(body, false) {
					m.aborted = true
				}
				markers.WriteString(m.marker("attribute", offset+t.Span.Start, raw, e.Error()))
			} else {
				out.WriteString(converted)
			}
		case lexer.PHP:
			var body string
			if t.Body != nil {
				body = t.Body.Slice(s)
			}
			converted, e := m.phpBlock(raw, body, t.StripNewline)
			if e != nil {
				if php.ControlContinues(body, strings.HasPrefix(raw, "<?=")) {
					m.aborted = true
				}
				markers.WriteString(m.marker("attribute", offset+t.Span.Start, raw, e.Error()))
			} else {
				out.WriteString(converted)
			}
		default:
			out.WriteString(raw)
		}
	}
	return out.String()
}
