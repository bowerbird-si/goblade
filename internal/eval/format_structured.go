//go:build !goblade_no_format

package eval

import (
	"strings"

	"github.com/bowerbird-si/goblade/internal/value"
	"github.com/bowerbird-si/laravel-go-format/arr"
	"github.com/bowerbird-si/laravel-go-format/php"
)

func arrJoin(c *formatCall, array any, glue string, final ...string) (any, error) {
	v, err := arr.JoinWithLimits(array, glue, optional(final, 0, ""), c.limits())
	if err != nil {
		return nil, err
	}
	return v, nil
}

func jsHelpers() Namespace {
	r := formatRegistry{}
	r.add("from", bridgeJSON(true), 1, 3, checked)
	return Namespace(r)
}

func bridgeJSON(js bool) func(*formatCall, value.Value, ...int64) (string, error) {
	return func(c *formatCall, input value.Value, options ...int64) (string, error) {
		mask := optional(options, 0, int64(0))
		depth := optional(options, 1, int64(512))
		if mask < 0 || mask > 1<<32-1 || depth < 1 || depth > 1<<31-1 {
			return "", typeError("invalid JSON flags or depth")
		}
		flags := php.JSONFlags(mask)
		tree, err := value.ToFormatValue(input, c.b)
		if err != nil {
			return "", err
		}
		if js {
			flags |= php.JSONBlade | php.JSONUnescapedUnicode | php.JSONThrowOnError
		}
		jsonFlags := flags
		if js {
			jsonFlags |= php.JSONInvalidUTF8Substitute
		}
		encoderDepth := min(depth-1, int64(c.b.DataDepth())) + 1
		text, err := php.JSONEncodeWithLimits(phpTree(tree, true), jsonFlags, encoderDepth, c.limits())
		if !js || err != nil {
			return text, err
		}
		// v0.1.0 js.From exposes no limits. Use exactly its quote/wrapper
		// rules around the limit-aware encoder, including the second pass.
		if _, ok := tree.(string); ok {
			if len(text) < 2 {
				return "''", nil
			}
			if err := c.headroom(len(text), 1); err != nil {
				return "", err
			}
			return "'" + text[1:len(text)-1] + "'", nil
		}
		if text == "[]" || text == "{}" || len(text) == 0 || !strings.ContainsRune(`"[{`, rune(text[0])) {
			return text, nil
		}
		if err := c.b.ChargeWork(len(text)); err != nil {
			return "", err
		}
		limits := c.limits()
		// The wrapper adds 12 bytes and replaces two existing quotes.
		const extra = len("JSON.parse('')") - 2
		if limits.MaxOutputBytes < extra {
			return "", formattingLimit("JS wrapper bytes")
		}
		limits.MaxOutputBytes -= extra
		quoted, err := php.JSONEncodeWithLimits(text, flags, 512, limits)
		if err != nil {
			return "", err
		}
		return "JSON.parse('" + quoted[1:len(quoted)-1] + "')", nil
	}
}
