//go:build !goblade_no_format

package eval

import (
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/encode"
	"github.com/bowerbird-si/goblade/internal/value"
	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/carbon"
	"github.com/bowerbird-si/laravel-go-format/php"
	"github.com/bowerbird-si/laravel-go-format/str"
)

func optional[T any](args []T, i int, fallback T) T {
	if i < len(args) {
		return args[i]
	}
	return fallback
}

func phpHelpers(now carbon.DateTime) Namespace {
	r := formatRegistry{}
	phpCollections(r)
	phpMigrationHelpers(r)
	add := r.add
	add("number_format", phpNumberFormat, 1, 4, checked)
	add("sprintf", func(c *formatCall, pattern string, args ...any) (string, error) {
		return php.SprintfWithLimits(pattern, c.limits(), args...)
	}, 1, -1, checked)
	add("sprintf_bytes", func(c *formatCall, pattern string, args ...any) ([]byte, error) {
		return php.SprintfBytesWithLimits(pattern, c.limits(), args...)
	}, 1, -1, checked)
	add("is_numeric", func(v value.Value) bool {
		switch v.Kind() {
		case value.KindInt, value.KindUint, value.KindFloat:
			return true
		case value.KindString:
			return encode.IsNumeric(reflect.ValueOf(v.Unwrap()).String())
		default:
			return false
		}
	}, 1, 1, checked)
	add("loose_eq", func(c *formatCall, a, b value.Value) (bool, error) {
		return phpLooseEq(c, a, b, map[*collections.Handle]bool{}, map[*collections.Handle]bool{}, 0)
	}, 2, 2, checked)
	add("htmlentities", php.HTMLEntities, 1, 1, 16)
	add("html_entity_decode", php.HTMLEntityDecode, 1, 1, 1)
	add("rawurldecode", php.Rawurldecode, 1, 1, 1)
	add("crc32", php.CRC32[string], 1, 1, checked)
	add("bin2hex", php.Bin2hex[string], 1, 1, 2)
	add("mb_strwidth", php.MbStrwidth, 1, 1, checked)
	add("mb_strimwidth", php.MbStrimwidth, 4, 4, 2)
	add("mb_str_split", func(c *formatCall, s string, n ...int64) ([]string, error) {
		if err := c.items(len(s)); err != nil {
			return nil, err
		}
		return php.MbStrSplit(s, n...)
	}, 1, 2, checked)
	add("mb_strtoupper", str.Upper, 1, 1, 4)
	add("http_build_query", func(c *formatCall, x any, prefix, sep string, mode int64) (string, error) {
		return php.HTTPBuildQueryWith(x, prefix, sep, php.QueryEncodingFromPHP(mode))
	}, 4, 4, checked)
	for _, name := range []string{"offset_get", "offset_coalesce", "offset_isset", "offset_empty"} {
		add(name, func(c *formatCall, in, key value.Value) (any, error) {
			v, ok, err := phpOffset(c, in, key)
			if err != nil {
				return nil, err
			}
			switch name {
			case "offset_isset":
				return ok && !v.IsNil(), nil
			case "offset_empty":
				return !ok || !value.IsTruthy(v) || (v.Kind() == value.KindString && reflect.ValueOf(v.Unwrap()).String() == "0"), nil
			default:
				return v.Unwrap(), nil
			}
		}, 2, 2, checked)
	}
	add("round", phpRound, 1, 3, checked)
	add("ceil", func(n format.PhpNumber) float64 { return math.Ceil(n.Float64()) }, 1, 1, checked)
	add("floor", func(n format.PhpNumber) float64 { return math.Floor(n.Float64()) }, 1, 1, checked)
	add("abs", phpAbs, 1, 1, checked)
	add("intval", php.Intval, 1, 1, checked)
	add("floatval", php.Floatval, 1, 1, checked)
	add("boolval", func(c *formatCall, v value.Value) (bool, error) {
		if h, ok := v.Unwrap().(*collections.Handle); ok && h != nil {
			return true, nil
		}
		x, err := c.project(v)
		if err != nil {
			return false, err
		}
		return php.Boolval(x), nil
	}, 1, 1, checked)
	add("strval", func(c *formatCall, v value.Value) (string, error) {
		switch col := v.Unwrap().(type) {
		case *collections.Handle:
			return value.Encode(v, c.b, 0, false, false)
		case *collections.Collection:
			out, err := col.Invoke("toJson", c.b)
			if err != nil {
				return "", err
			}
			if s, ok := out.Value.(string); ok {
				return s, nil
			}
		}
		x, err := c.project(v)
		if err != nil {
			return "", err
		}
		return php.Strval(x), nil
	}, 1, 1, checked)
	add("echo", func(c *formatCall, v value.Value) (string, error) {
		if h, ok := v.Unwrap().(*collections.Handle); ok && h != nil {
			return value.Encode(v, c.b, 0, false, false)
		}
		x, err := c.project(v)
		if err != nil {
			return "", err
		}
		return php.Echo(x), nil
	}, 1, 1, checked)
	for name, methods := range map[string]struct {
		plain func(string) string
		mask  func(string, string) []byte
	}{
		"trim": {php.Trim, php.TrimWith}, "ltrim": {php.Ltrim, php.LtrimWith}, "rtrim": {php.Rtrim, php.RtrimWith},
	} {
		add(name, func(s string, mask ...string) []byte {
			if len(mask) > 0 {
				return methods.mask(s, mask[0])
			}
			return []byte(methods.plain(s))
		}, 1, 2, 1)
	}
	for name, fn := range map[string]func(string) string{
		"strtolower": php.Strtolower, "strtoupper": php.Strtoupper, "ucfirst": php.Ucfirst, "lcfirst": php.Lcfirst,
	} {
		add(name, fn, 1, 1, 1)
	}
	add("ucwords", func(s string, separators ...string) string {
		return php.UcwordsWith(s, optional(separators, 0, " \t\r\n\v\f"))
	}, 1, 2, 1)
	add("strlen", php.Strlen, 1, 1, checked)
	add("ord", func(s string) int {
		if len(s) == 0 {
			return 0
		}
		return int(s[0])
	}, 1, 1, checked)
	add("mb_strlen", php.MbStrlen, 1, 1, checked)
	add("substr", php.Substr, 2, 3, 1)
	add("mb_substr", php.MbSubstr, 2, 3, 1)
	add("strpos", phpPosition, 2, 3, checked)
	add("mb_strpos", str.Position, 2, 3, checked)
	add("str_contains", strings.Contains, 2, 2, checked)
	add("str_starts_with", strings.HasPrefix, 2, 2, checked)
	add("str_ends_with", strings.HasSuffix, 2, 2, checked)
	add("str_replace", phpReplace(false), 3, 3, checked)
	add("str_ireplace", phpReplace(true), 3, 3, checked)
	add("str_repeat", func(c *formatCall, s string, n int64) (string, error) {
		return php.StrRepeatWithLimits(s, n, c.limits())
	}, 2, 2, checked)
	add("str_pad", phpPadBytes, 2, 4, checked)
	add("mb_str_pad", phpPadRunes, 2, 4, checked)
	add("explode", phpExplode, 2, 3, checked)
	add("implode", phpImplode, 1, 2, checked)
	r["join"] = r["implode"]
	add("json_encode", bridgeJSON(false), 1, 3, checked)
	add("htmlspecialchars", phpHTML, 1, 4, 6)
	add("strip_tags", php.StripTags, 1, 2, 1)
	add("nl2br", func(s string, xhtml ...bool) string {
		return php.Nl2brWith(s, optional(xhtml, 0, true))
	}, 1, 2, 7)
	add("rawurlencode", php.Rawurlencode, 1, 1, 3)
	add("urlencode", php.Urlencode, 1, 1, 3)
	add("base64_encode", php.Base64Encode[string], 1, 1, 4)
	add("base64_decode", func(s string, strict ...bool) ([]byte, bool) {
		return php.Base64DecodeWith(s, optional(strict, 0, false))
	}, 1, 2, 1)
	add("wordwrap", phpWordwrap, 1, 4, checked)
	add("strtr", phpTranslate, 2, 3, checked)
	add("preg_split", phpSplitRegex, 2, 4, checked)
	add("strtotime", phpStrtotime(now), 1, 2, checked)
	return Namespace(r)
}

func phpStrtotime(now carbon.DateTime) func(string, ...int64) (int64, bool) {
	return func(s string, base ...int64) (int64, bool) {
		clock := now
		if len(base) != 0 {
			var err error
			clock, err = carbon.CreateFromTimestamp(base[0], "UTC")
			if err != nil {
				return 0, false
			}
		}
		return carbon.Strtotime(s, "UTC", clock)
	}
}

func phpNumberFormat(c *formatCall, n format.PhpNumber, args ...value.Value) (string, error) {
	type opts struct {
		decimals   int32
		point, sep string
	}
	o := opts{0, ".", ","}
	for i, v := range args {
		// These arguments were charged by the shared adapter before conversion.
		switch i {
		case 0:
			d, err := c.argument(v, int32Type)
			if err != nil {
				return "", err
			}
			o.decimals = int32(d.Int())
		case 1, 2:
			if v.IsNil() {
				continue
			}
			s, err := c.argument(v, stringType)
			if err != nil {
				return "", err
			}
			if i == 1 {
				o.point = s.String()
			} else {
				o.sep = s.String()
			}
		}
	}
	return php.NumberFormatWithLimits(n, o.decimals, o.point, o.sep, c.limits())
}

func phpRound(n format.PhpNumber, args ...int64) (float64, error) {
	precision := optional(args, 0, int64(0))
	if precision < math.MinInt32 || precision > math.MaxInt32 {
		return 0, badFormat("round precision is outside int32")
	}
	mode, err := php.RoundingModeFromPHP(optional(args, 1, int64(1)))
	if err != nil {
		return 0, err
	}
	return php.RoundWith(n, int32(precision), mode), nil
}

func phpAbs(n format.PhpNumber) format.PhpNumber {
	if n.IsInt() && n.Int64() != math.MinInt64 {
		if n.Int64() < 0 {
			return format.Int(-n.Int64())
		}
		return n
	}
	return format.Float(math.Abs(n.Float64()))
}

func phpPosition(s, needle string, offsets ...int) (int, bool, error) {
	offset := optional(offsets, 0, 0)
	if offset < -len(s) || offset > len(s) {
		return 0, false, badFormat("strpos offset is outside the input")
	}
	if offset < 0 {
		offset += len(s)
	}
	p := strings.Index(s[offset:], needle)
	return offset + p, p >= 0, nil
}

func padOptions(args []value.Value, c *formatCall) (string, php.Pad, error) {
	padding, mode := " ", php.PadRight
	if len(args) > 0 {
		p, err := c.argument(args[0], stringType)
		if err != nil {
			return "", mode, err
		}
		padding = p.String()
	}
	if len(args) > 1 {
		m, err := c.argument(args[1], int64Type)
		if err != nil {
			return "", mode, err
		}
		var ok bool
		mode, ok = php.PadFromPHP(m.Int())
		if !ok {
			return "", mode, badFormat("unknown padding mode")
		}
	}
	return padding, mode, nil
}

func phpPadBytes(c *formatCall, s string, n int64, args ...value.Value) ([]byte, error) {
	p, m, err := padOptions(args, c)
	if err != nil {
		return nil, err
	}
	return php.StrPadWithLimits(s, n, p, m, c.limits())
}

func phpPadRunes(c *formatCall, s string, n int64, args ...value.Value) (string, error) {
	p, m, err := padOptions(args, c)
	if err != nil {
		return "", err
	}
	return php.MbStrPadWithLimits(s, n, p, m, c.limits())
}

func phpExplode(c *formatCall, sep, s string, limit ...int64) ([]string, error) {
	if sep != "" {
		// The pinned implementation splits all fields before applying a
		// negative limit, so preflight the full temporary in that case.
		count := strings.Count(s, sep) + 1
		if n := optional(limit, 0, int64(math.MaxInt)); n >= 0 {
			count = int(min(int64(count), max(1, n)))
		}
		if err := c.items(count); err != nil {
			return nil, err
		}
		if err := c.headroom(len(s), 1); err != nil {
			return nil, err
		}
	}
	return php.Explode(sep, s, limit...)
}

func phpImplode(c *formatCall, first any, rest ...any) (any, error) {
	if len(rest) == 0 {
		return arrJoin(c, first, "")
	}
	return arrJoin(c, rest[0], php.Strval(first))
}

func phpHTML(c *formatCall, s string, args ...value.Value) (string, error) {
	flags := int64(php.ENT_QUOTES | php.ENT_SUBSTITUTE)
	double := true
	if len(args) > 0 {
		if args[0].Kind() != value.KindInt && args[0].Kind() != value.KindUint {
			return "", typeError("htmlspecialchars flags must be an integer")
		}
		n, err := c.project(args[0])
		if err != nil {
			return "", err
		}
		flags = php.Intval(n)
	}
	if len(args) > 1 && !args[1].IsNil() {
		enc, err := c.argument(args[1], stringType)
		if err != nil {
			return "", err
		}
		encoding := enc.String()
		if encoding != "" && !strings.EqualFold(encoding, "UTF-8") {
			return "", badFormat("htmlspecialchars supports UTF-8")
		}
	}
	if len(args) > 2 {
		b, err := c.argument(args[2], boolType)
		if err != nil {
			return "", err
		}
		double = b.Bool()
	}
	return php.HtmlspecialcharsWith(s, flags, double), nil
}

func phpWordwrap(c *formatCall, s string, args ...value.Value) ([]byte, error) {
	width, br, cut := int64(75), "\n", false
	for i, v := range args {
		t := []reflect.Type{int64Type, stringType, boolType}[i]
		x, err := c.argument(v, t)
		if err != nil {
			return nil, err
		}
		switch i {
		case 0:
			width = x.Int()
		case 1:
			br = x.String()
		case 2:
			cut = x.Bool()
		}
	}
	if err := c.headroom(len(s), max(1, len(br)+1)); err != nil {
		return nil, err
	}
	return php.WordwrapWith(s, width, br, cut)
}

func phpSplitRegex(c *formatCall, pattern, subject string, opts ...int) (any, error) {
	flags := optional(opts, 1, 0)
	limits := c.limits()
	offsets := flags&php.PREG_SPLIT_OFFSET_CAPTURE != 0
	if offsets {
		limits.MaxCollectionItems /= 3
	}
	parts, err := php.PregSplitWithLimits(pattern, subject, php.SplitOptions{Limit: optional(opts, 0, -1), Flags: flags}, limits)
	if err != nil {
		return nil, err
	}
	if offsets {
		n := len(parts) * 3
		if err := c.b.ChargeWork(n); err != nil {
			return nil, err
		}
		if err := c.b.ChargeExpansion(n); err != nil {
			return nil, err
		}
		out := make([][]any, len(parts))
		for i, p := range parts {
			text, err := c.result(p.Text)
			if err != nil {
				return nil, err
			}
			out[i] = []any{text.Unwrap(), p.Offset}
		}
		return out, nil
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = string(p.Text)
	}
	return out, nil
}

func phpReplace(fold bool) func(*formatCall, any, any, any) (any, error) {
	return func(c *formatCall, search, replacement, subject any) (any, error) {
		s, r, a := php.Value(search), php.Value(replacement), php.Value(subject)
		if s.Kind() != php.KindArray && r.Kind() == php.KindArray {
			return nil, badFormat("array replacement requires an array search")
		}
		fn := php.StrReplace
		if fold {
			fn = php.StrIreplace
		}
		apply := func(text, needle, rep string) (string, error) {
			if err := c.b.ChargeWork(1); err != nil {
				return "", err
			}
			if needle == "" {
				return text, nil
			}
			if err := c.b.ChargeWork(len(text)); err != nil {
				return "", err
			}
			if err := c.b.ChargeWork(len(needle)); err != nil {
				return "", err
			}
			haystack, match := text, needle
			if fold {
				haystack, match = php.Strtolower(text), php.Strtolower(needle)
			}
			count := strings.Count(haystack, match)
			size := len(text)
			delta := len(rep) - len(needle)
			if delta > 0 && count > (math.MaxInt-size)/delta {
				return "", formattingLimit("replacement output bytes")
			}
			size += count * delta
			if err := c.b.CheckOutput(size); err != nil {
				return "", err
			}
			if err := c.b.ChargeWork(size); err != nil {
				return "", err
			}
			v, _, err := fn(needle, rep, text)
			return php.Strval(v), err
		}
		var searchEntries, replacements []php.Entry
		if s.Kind() == php.KindArray {
			searchEntries = s.Array().Entries()
		}
		if r.Kind() == php.KindArray {
			replacements = r.Array().Entries()
		}
		replace := func(text string) (string, error) {
			if s.Kind() != php.KindArray {
				return apply(text, php.Strval(s), php.Strval(r))
			}
			for i, entry := range searchEntries {
				var rep string
				if r.Kind() != php.KindArray {
					rep = php.Strval(r)
				} else if i < len(replacements) {
					rep = php.Strval(replacements[i].Value)
				}
				var err error
				text, err = apply(text, php.Strval(entry.Value), rep)
				if err != nil {
					return "", err
				}
			}
			return text, nil
		}
		if a.Kind() != php.KindArray {
			return replace(php.Strval(a))
		}
		if err := c.items(a.Array().Len()); err != nil {
			return nil, err
		}
		out := php.NewArray()
		remaining := c.b.RemainingOutput()
		for _, e := range a.Array().Entries() {
			text, err := replace(php.Strval(e.Value))
			if err != nil {
				return nil, err
			}
			if len(text) > remaining {
				return nil, formattingLimit("replacement output bytes")
			}
			remaining -= len(text)
			out.Insert(e.Key, text)
		}
		return out, nil
	}
}

func phpTranslate(c *formatCall, s string, from any, to ...string) (string, error) {
	if len(to) != 0 {
		// In the three-argument form PHP translates bytes in place, choosing
		// the last mapping for a duplicate byte.
		var table [256]byte
		for i := range table {
			table[i] = byte(i)
		}
		f := php.Strval(from)
		for i := 0; i < min(len(f), len(to[0])); i++ {
			table[f[i]] = to[0][i]
		}
		if err := c.headroom(len(s), 1); err != nil {
			return "", err
		}
		var out strings.Builder
		out.Grow(len(s))
		for i := range len(s) {
			out.WriteByte(table[s[i]])
		}
		return out.String(), nil
	}
	a := php.Value(from).Array()
	if a == nil {
		return "", typeError("strtr expects replacement pairs")
	}
	factor := 1
	for _, e := range a.Entries() {
		factor = max(factor, len(php.Strval(e.Value)))
		if len(s) != 0 && len(e.Key.String()) > c.b.RemainingWork()/len(s) {
			return "", formattingLimit("work")
		}
		if err := c.b.ChargeWork(len(s) * len(e.Key.String())); err != nil {
			return "", err
		}
	}
	if err := c.headroom(len(s), factor); err != nil {
		return "", err
	}
	return php.Strtr(s, a)
}

// phpOffset is opt-in. Ordinary Go indexing does not coerce keys or use
// PHP's signed byte offsets into strings.
func phpOffset(c *formatCall, in, k value.Value) (value.Value, bool, error) {
	if in.IsNil() {
		return value.Value{}, false, nil
	}
	b := c.b
	var n int64
	if in.Kind() == value.KindString {
		switch k.Kind() {
		case value.KindString:
			text := strings.TrimSpace(reflect.ValueOf(k.Unwrap()).String())
			i, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return value.Value{}, false, nil
			}
			n = i
		case value.KindInt:
			n = reflect.ValueOf(k.Unwrap()).Int()
		default:
			return value.Value{}, false, nil
		}
		text := reflect.ValueOf(in.Unwrap()).String()
		if n < 0 {
			n += int64(len(text))
		}
		if n < 0 || n >= int64(len(text)) {
			return value.Value{}, false, nil
		}
		return value.Wrap(text[n : n+1]), true, nil
	}
	if k.Kind() == value.KindBool {
		if value.IsTruthy(k) {
			n = 1
		}
		k = value.Wrap(int(n))
	}
	if in.Kind() == value.KindSlice && k.Kind() == value.KindString {
		text := reflect.ValueOf(k.Unwrap()).String()
		n, ok := encode.IntegerKey(text)
		if !ok {
			return value.Value{}, false, nil
		}
		k = value.Wrap(n)
	}
	if in.Kind() == value.KindCollection {
		list, err := collections.Collect(in.Unwrap(), b)
		if err != nil {
			return value.Value{}, false, err
		}
		return list.Lookup(k, b)
	}
	v, ok, err := value.GetIndex(in, k, b)
	if errors.Is(err, value.ErrIndexBounds) {
		return value.Value{}, false, nil
	}
	return v, ok, err
}
