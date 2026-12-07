//go:build !goblade_no_format

package eval

import (
	"math"
	"reflect"
	"strings"

	"github.com/bowerbird-si/goblade/internal/value"
	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/carbon"
	"github.com/bowerbird-si/laravel-go-format/php"
	"github.com/bowerbird-si/laravel-go-format/str"
)

func strHelpers() Namespace {
	r := formatRegistry{}
	add := r.add
	for name, fn := range map[string]func(string) string{
		"camel": str.Camel, "kebab": str.Kebab, "title": str.Title, "headline": str.Headline,
		"lower": str.Lower, "upper": str.Upper, "ucfirst": str.Ucfirst, "lcfirst": str.Lcfirst,
		"reverse": str.Reverse, "squish": str.Squish, "singular": str.Singular,
	} {
		add(name, fn, 1, 1, 4)
	}
	add("slug", strSlug, 1, 3, checked)
	add("snake", func(c *formatCall, s string, sep ...string) (string, error) {
		if err := c.headroom(len(s), 4+len(optional(sep, 0, "_"))); err != nil {
			return "", err
		}
		return str.Snake(s, sep...), nil
	}, 1, 2, checked)
	add("studly", str.Studly, 1, 2, 4)
	add("limit", strLimit, 2, 4, checked)
	add("words", str.Words, 2, 3, 4)
	add("excerpt", strExcerpt, 2, 4, checked)
	add("length", str.Length, 1, 1, checked)
	add("substr", str.Substr, 2, 3, 3)
	add("contains", str.Contains, 2, 3, checked)
	add("startsWith", str.StartsWith, 2, -1, checked)
	add("endsWith", str.EndsWith, 2, -1, checked)
	add("before", str.Before, 2, 2, checked)
	add("beforeLast", str.BeforeLast, 2, 2, checked)
	add("after", str.After, 2, 2, checked)
	add("afterLast", str.AfterLast, 2, 2, checked)
	add("between", str.Between, 3, 3, checked)
	add("replace", strReplace, 3, 4, checked)
	add("replaceFirst", str.ReplaceFirst, 3, 3, 1)
	add("replaceLast", str.ReplaceLast, 3, 3, 1)
	add("remove", str.Remove, 2, 3, 4)
	add("padBoth", strPad(php.PadBoth), 2, 3, checked)
	add("padLeft", strPad(php.PadLeft), 2, 3, checked)
	add("padRight", strPad(php.PadRight), 2, 3, checked)
	add("repeat", func(c *formatCall, s string, n int64) (string, error) {
		return php.StrRepeatWithLimits(s, n, c.limits())
	}, 2, 2, checked)
	add("trim", str.Trim, 1, 2, 1)
	add("ltrim", str.Ltrim, 1, 2, 1)
	add("rtrim", str.Rtrim, 1, 2, 1)
	add("mask", strMask, 3, 4, checked)
	add("wrap", str.Wrap, 2, 3, 2)
	add("unwrap", str.Unwrap, 2, 3, checked)
	add("plural", str.Plural, 1, 2, 8)
	add("ascii", str.ASCII, 1, 2, 16)
	add("markdown", markdown(false), 1, 2, checked)
	add("inlineMarkdown", markdown(true), 1, 2, checked)
	add("is", str.Is, 2, 3, checked)
	add("match", str.Match, 2, 2, 3)
	// The pinned matcher bounds its actual match count and capture bytes.
	// The registry then checks the actual result against this render's budget.
	add("matchAll", str.MatchAll, 2, 2, checked)
	add("replaceMatches", strReplaceMatches, 3, 4, checked)
	add("uuid", func(c *formatCall) (string, error) {
		if err := c.headroom(36, 1); err != nil {
			return "", err
		}
		return str.UUID()
	}, 0, 0, checked)
	add("ulid", func(c *formatCall) (string, error) {
		if err := c.headroom(26, 1); err != nil {
			return "", err
		}
		return str.ULID()
	}, 0, 0, checked)
	add("random", func(c *formatCall, n ...int) (string, error) {
		if err := c.headroom(max(0, optional(n, 0, 16)), 1); err != nil {
			return "", err
		}
		return str.Random(n...)
	}, 0, 1, checked)
	add("password", func(c *formatCall, n ...int) (string, error) {
		size := optional(n, 0, 32)
		if err := c.headroom(max(0, size), 1); err != nil {
			return "", err
		}
		return str.Password(str.PasswordOptions{Length: size, Letters: true, Numbers: true, Symbols: true})
	}, 0, 1, checked)
	add("betweenFirst", str.BetweenFirst, 3, 3, checked)
	add("chopStart", str.ChopStart, 2, -1, checked)
	add("chopEnd", str.ChopEnd, 2, -1, checked)
	add("position", str.Position, 2, 3, checked)
	add("charAt", str.CharAt, 2, 2, checked)
	add("take", str.Take, 2, 2, 1)
	add("doesntContain", str.DoesntContain, 2, 3, checked)
	add("isASCII", str.IsASCII, 1, 1, checked)
	add("isJSON", str.IsJSON, 1, 1, checked)
	add("isURL", str.IsURL, 1, 1, checked)
	add("isUUID", func(s string, version ...value.Value) bool {
		v := optional(version, 0, value.Value{})
		if v.Kind() == value.KindInt {
			n := reflect.ValueOf(v.Unwrap()).Int()
			if n < 0 || n > 8 {
				return false
			}
			return str.IsUUID(s, int(n))
		}
		return str.IsUUID(s, v.Unwrap())
	}, 1, 2, checked)
	add("isULID", str.IsULID, 1, 1, checked)
	add("orderedUUID", func(c *formatCall) (string, error) {
		if err := c.headroom(36, 1); err != nil {
			return "", err
		}
		return str.OrderedUUID()
	}, 0, 0, checked)
	add("uuid7", func(c *formatCall, d carbon.DateTime) (string, error) {
		if err := c.headroom(36, 1); err != nil {
			return "", err
		}
		return str.UUID7(d.Time())
	}, 1, 1, checked)
	add("isMatch", str.IsMatch, 2, 2, checked)
	add("counted", str.Counted, 2, 2, 8)
	add("parseCallback", func(s string) []any {
		class, method := str.ParseCallback(s)
		if method == nil {
			return []any{class, nil}
		}
		return []any{class, *method}
	}, 1, 1, 1)
	add("swap", func(c *formatCall, pairs value.Value, s string) (string, error) {
		keys, err := value.Iter(pairs, c.b)
		if err != nil {
			return "", err
		}
		if err := c.items(len(keys)); err != nil {
			return "", err
		}
		maxReplacement := 1
		mapping := make(map[string]string, len(keys))
		for _, e := range keys {
			k, err := c.argument(e.Key, stringType)
			if err != nil {
				return "", err
			}
			v, err := c.argument(e.Value, stringType)
			if err != nil {
				return "", err
			}
			if err = c.b.ChargeWork(k.Len() + v.Len()); err != nil {
				return "", err
			}
			maxReplacement = max(maxReplacement, v.Len())
			mapping[k.String()] = v.String()
		}
		if err := c.headroom(len(s), maxReplacement); err != nil {
			return "", err
		}
		return str.Swap(mapping, s), nil
	}, 2, 2, checked)
	add("replacePair", func(c *formatCall, s, needle string, first, second value.Value) (string, error) {
		rep := make([]*string, 0, 2)
		for _, x := range []value.Value{first, second} {
			if x.IsNil() {
				rep = append(rep, nil)
				continue
			}
			t, err := c.argument(x, stringType)
			if err != nil {
				return "", err
			}
			s := t.String()
			rep = append(rep, &s)
		}
		return str.ReplaceArray(needle, rep, s)
	}, 4, 4, 2)
	add("substrReplace", str.SubstrReplace, 3, 4, 2)
	return Namespace(r)
}

func strSlug(c *formatCall, s string, args ...string) (string, error) {
	sep, lang := optional(args, 0, "-"), optional(args, 1, "en")
	if len(sep) > math.MaxInt/64 {
		return "", formattingLimit("slug size")
	}
	if err := c.headroom(len(s), 64*max(1, len(sep))); err != nil {
		return "", err
	}
	return str.Slug(s, str.SlugOptions{Separator: sep, Language: lang}), nil
}

func strLimit(c *formatCall, s string, width int, args ...any) (string, error) {
	end, preserve := "...", false
	if len(args) > 0 {
		var ok bool
		end, ok = args[0].(string)
		if !ok {
			return "", typeError("str.limit end must be a string")
		}
	}
	if len(args) > 1 {
		var ok bool
		preserve, ok = args[1].(bool)
		if !ok {
			return "", typeError("str.limit preserveWords must be a bool")
		}
	}
	if len(end) > math.MaxInt-len(s) {
		return "", formattingLimit("str.limit size")
	}
	if err := c.headroom(len(s)+len(end), 1); err != nil {
		return "", err
	}
	return str.Limit(s, width, str.LimitOptions{End: end, PreserveWords: preserve}), nil
}

func strExcerpt(c *formatCall, s, phrase string, args ...any) (string, bool, error) {
	if err := c.headroom(len(s), 4); err != nil {
		return "", false, err
	}
	if len(args) == 0 {
		out, ok := str.Excerpt(s, phrase)
		return out, ok, nil
	}
	radius, ok := args[0].(int64)
	if !ok {
		return "", false, typeError("excerpt radius must be an integer")
	}
	omission := "..."
	if len(args) > 1 {
		omission, ok = args[1].(string)
		if !ok {
			return "", false, typeError("excerpt omission must be a string")
		}
	}
	out, ok := str.Excerpt(s, phrase, str.ExcerptOptions{Radius: format.Int(radius), Omission: omission})
	return out, ok, nil
}

func strReplace(c *formatCall, search, replacement, s string, caseSensitive ...bool) (string, error) {
	fold := !optional(caseSensitive, 0, true)
	if fold {
		if err := c.headroom(len(s), 4); err != nil {
			return "", err
		}
	}
	// The case-insensitive form uses Unicode folding, where the matched
	// substring can be shorter than the original search term.
	if search != "" && (fold || len(replacement) > len(search)) {
		count := strings.Count(s, search)
		delta := len(replacement) - len(search)
		if fold {
			count, delta = len(s), len(replacement)
		}
		if delta > 0 && count > (math.MaxInt-len(s))/delta {
			return "", formattingLimit("replacement output bytes")
		}
		if err := c.headroom(len(s)+count*delta, 1); err != nil {
			return "", err
		}
	} else if err := c.headroom(len(s), 1); err != nil {
		return "", err
	}
	return str.Replace(search, replacement, s, caseSensitive...), nil
}

func strPad(mode php.Pad) func(*formatCall, string, int64, ...string) (string, error) {
	return func(c *formatCall, s string, width int64, padding ...string) (string, error) {
		p := optional(padding, 0, " ")
		// Both packages pad in Unicode code points. The pinned Str functions
		// have no WithLimits forms, so use the bounded PHP primitive.
		return php.MbStrPadWithLimits(s, width, p, mode, c.limits())
	}
}

func strMask(c *formatCall, s, mask string, index int, length ...int) (string, error) {
	if err := c.headroom(len(s), 4); err != nil {
		return "", err
	}
	return str.Mask(s, mask, index, length...)
}

func markdown(inline bool) func(*formatCall, string, ...string) (string, error) {
	return func(c *formatCall, s string, policy ...string) (string, error) {
		// Cap parser input and pass the render budget to the bounded Markdown
		// renderer so reference/table amplification fails before unbounded growth.
		const maxInput = 64 << 10
		if len(s) > maxInput {
			return "", formattingLimit("Markdown input bytes")
		}
		if strings.Contains(s, "]:") {
			// A repeated reference can reuse a destination and title as
			// large as the source, with escaping of at most sixfold.
			if err := c.headroom(strings.Count(s, "["), 6*len(s)); err != nil {
				return "", err
			}
		}
		if strings.Contains(s, "|") {
			// A short row can still allocate and render every cell up to
			// the column count of the header. Include either line ending
			// recognized by the parser.
			rows, pipes, maxPipes := 1, 0, 0
			for i := range len(s) {
				switch s[i] {
				case '|':
					pipes++
				case '\n', '\r':
					rows++
					maxPipes = max(maxPipes, pipes)
					pipes = 0
				}
			}
			columns := max(maxPipes, pipes) + 1
			if rows >= 2 {
				if err := c.headroom(rows, 64*columns); err != nil {
					return "", err
				}
			}
		}
		opts := str.MarkdownOptions{HTMLInput: optional(policy, 0, "allow"), SoftBreak: "\n"}
		if inline {
			return str.InlineMarkdownWithLimits(s, c.limits(), opts)
		}
		return str.MarkdownWithLimits(s, c.limits(), opts)
	}
}

func strReplaceMatches(c *formatCall, pattern, replacement, s string, limit ...int) (string, error) {
	matches := len(s) + 1
	if n := optional(limit, 0, -1); n >= 0 {
		matches = min(matches, n)
	}
	if len(replacement) > (math.MaxInt-1)/max(1, len(s)) {
		return "", formattingLimit("regex replacement size")
	}
	// A backreference in every replacement can copy a capture as long as
	// the subject. Without backreferences the replacement is a literal.
	size := len(replacement)
	if strings.ContainsAny(replacement, "$\\") {
		size *= max(1, len(s))
	}
	if matches > 0 && size > (math.MaxInt-len(s))/matches {
		return "", formattingLimit("regex replacement size")
	}
	if err := c.headroom(len(s)+matches*size, 1); err != nil {
		return "", err
	}
	return str.ReplaceMatches(pattern, replacement, s, limit...)
}
