package bladetransform

import (
	"fmt"
	"strings"

	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/runtimeerr"
)

// The core reserves Laravel's block markers but cannot register their
// predicates or inject lexical bindings into a lazy block. Lower just those
// tokens to core @if and @let. Reuse its lossless tokenizer to leave raw
// blocks, comments, escaped directives and argument strings untouched.
// The engine checks each precompiler pass's output before passing it here.
// Laravel returns edits lowering the adapter directives to the core grammar.
func Laravel(text string) ([]Edit, error) {
	stripped, cmap, stripDs := lexer.StripComments(0, text, lexer.TemplateMode, len(text))
	if len(stripDs) > 0 {
		stripped, cmap = text, nil
	}
	result := lexer.Lex(0, stripped, nil, lexer.TemplateMode, len(stripped))
	var edits []Edit
	for _, tok := range result.Tokens {
		if tok.Kind != lexer.Directive {
			continue
		}
		args := ""
		if tok.Body != nil {
			args = stripped[tok.Body.Start:tok.Body.End]
		}
		var lowered string
		preserve := tok.Body
		var prefix, suffix string
		switch tok.Name {
		case "auth", "guest", "can", "cannot", "canany", "env", "production":
			prefix, suffix = "@if(blade_facts."+tok.Name+"(", "))"
		case "elseauth", "elseguest", "elsecan", "elsecannot", "elsecanany":
			prefix, suffix = "@elseif(blade_facts."+strings.TrimPrefix(tok.Name, "else")+"(", "))"
		case "error", "context", "session":
			name := "value"
			if tok.Name == "error" {
				name = "message"
			}
			// @let consumes the original trailing newline instead of @if.
			prefix, suffix = "@if(blade_facts.bind('"+tok.Name+"',", "))@let("+name+" := blade_facts.bound())"
		case "endauth", "endguest", "endcan", "endcannot", "endcanany",
			"endenv", "endproduction", "enderror", "endcontext", "endsession":
			lowered = "@endif"
		case "inject":
			name, key, ok := strings.Cut(args, ",")
			name = strings.TrimSpace(name)
			if !ok || !identifier(name) || strings.TrimSpace(key) == "" {
				return nil, fmt.Errorf("%w: @inject expects @inject(name, 'alias')", runtimeerr.ErrSyntax)
			}
			prefix, suffix = "@let("+name+" := blade_facts.inject(", "))"
			keep := *tok.Body
			keep.Start += len(args) - len(key)
			preserve = &keep
		default:
			continue
		}
		tokSpan := cmap.Remap(tok.Span)
		if prefix != "" {
			if preserve == nil {
				lowered = prefix + suffix
			} else {
				pres := cmap.Remap(*preserve)
				edits = append(edits, Edit{Start: tokSpan.Start, End: pres.Start, Text: prefix}, Edit{Start: pres.End, End: tokSpan.End, Text: suffix})
				continue
			}
		}
		edits = append(edits, Edit{Start: tokSpan.Start, End: tokSpan.End, Text: lowered})
	}
	return edits, nil
}

func identifier(s string) bool {
	for i, r := range s {
		if r != '_' && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}
