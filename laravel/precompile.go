package laravel

import (
	"fmt"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/lexer"
)

// The core reserves Laravel's block markers but cannot register their
// predicates or inject lexical bindings into a lazy block. Lower just those
// tokens to core @if and @let. Reuse its lossless tokenizer to leave raw
// blocks, comments, escaped directives and argument strings untouched.
// The engine checks each precompiler pass's output before passing it here.
func lowerDirectives(source goblade.Source) (string, error) {
	text := source.Text
	result := lexer.Lex(0, text, nil, lexer.TemplateMode, len(text))
	var out strings.Builder
	end := 0
	for _, tok := range result.Tokens {
		if tok.Kind != lexer.Directive {
			continue
		}
		args := ""
		if tok.Body != nil {
			args = text[tok.Body.Start:tok.Body.End]
		}
		var lowered string
		switch tok.Name {
		case "auth", "guest", "can", "cannot", "canany", "env", "production":
			lowered = "@if(blade_facts." + tok.Name + "(" + args + "))"
		case "elseauth", "elseguest", "elsecan", "elsecannot", "elsecanany":
			lowered = "@elseif(blade_facts." + strings.TrimPrefix(tok.Name, "else") + "(" + args + "))"
		case "error", "context", "session":
			name := "value"
			if tok.Name == "error" {
				name = "message"
			}
			// @let consumes the original trailing newline instead of @if.
			lowered = "@if(blade_facts.bind('" + tok.Name + "'," + args +
				"))@let(" + name + " := blade_facts.bound())"
		case "endauth", "endguest", "endcan", "endcannot", "endcanany",
			"endenv", "endproduction", "enderror", "endcontext", "endsession":
			lowered = "@endif"
		case "inject":
			name, key, ok := strings.Cut(args, ",")
			name = strings.TrimSpace(name)
			if !ok || !identifier(name) || strings.TrimSpace(key) == "" {
				return "", fmt.Errorf("%w: @inject expects @inject(name, 'alias')", goblade.ErrSyntax)
			}
			lowered = "@let(" + name + " := blade_facts.inject(" + key + "))"
		default:
			continue
		}
		out.WriteString(text[end:tok.Span.Start])
		out.WriteString(lowered)
		end = tok.Span.End
	}
	if end == 0 {
		return text, nil
	}
	out.WriteString(text[end:])
	return out.String(), nil
}

func identifier(s string) bool {
	for i, r := range s {
		if r != '_' && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}
