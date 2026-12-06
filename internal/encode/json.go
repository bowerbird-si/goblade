package encode

import (
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// JSONFlags is the PHP json_encode option bitmask.
type JSONFlags uint32

const (
	HexTag                   JSONFlags = 1 << 0                              // Escape angle brackets.
	HexAmp                   JSONFlags = 1 << 1                              // Escape ampersands.
	HexApos                  JSONFlags = 1 << 2                              // Escape apostrophes.
	HexQuot                  JSONFlags = 1 << 3                              // Escape double quotes as Unicode.
	ForceObject              JSONFlags = 1 << 4                              // Encode lists as objects.
	NumericCheck             JSONFlags = 1 << 5                              // Convert numeric string values to numbers.
	UnescapedSlashes         JSONFlags = 1 << 6                              // Leave forward slashes alone.
	PrettyPrint              JSONFlags = 1 << 7                              // Indent with four spaces.
	UnescapedUnicode         JSONFlags = 1 << 8                              // Leave non-ASCII text intact.
	PartialOutputOnError     JSONFlags = 1 << 9                              // Substitute values on error and ignore the PHP compatibility depth.
	PreserveZeroFraction     JSONFlags = 1 << 10                             // Keep integral floats recognizable as floats.
	UnescapedLineTerminators JSONFlags = 1 << 11                             // Also leave U+2028 and U+2029 intact with UnescapedUnicode.
	InvalidUTF8Ignore        JSONFlags = 1 << 20                             // Discard malformed UTF-8.
	InvalidUTF8Substitute    JSONFlags = 1 << 21                             // Replace malformed UTF-8 with U+FFFD.
	ThrowOnError             JSONFlags = 1 << 22                             // PHP's exception mode. Go returns errors in either mode.
	BladeDefault             JSONFlags = HexTag | HexAmp | HexApos | HexQuot // Blade's default @json flags.
)

// DefaultDepth is the container nesting limit used by Blade if none is supplied.
const DefaultDepth = 512

// hardMaxDepth is the stack ceiling regardless of PHP flags or requested depth.
const hardMaxDepth = 1024

// UnlimitedOutput disables the output byte budget.
const UnlimitedOutput = -1

var (
	// ErrDepth indicates that a container exceeds the configured depth.
	//lint:ignore ST1005 PHP json_encode error string
	ErrDepth = errors.New("Maximum stack depth exceeded")
	// ErrInvalidUTF8 indicates that a string or key contains invalid UTF-8.
	//lint:ignore ST1005 PHP json_encode error string
	ErrInvalidUTF8 = errors.New("Malformed UTF-8 characters, possibly incorrectly encoded")
	// ErrNonFiniteFloat indicates that a float is NaN or infinite.
	//lint:ignore ST1005 PHP json_encode error string
	ErrNonFiniteFloat = errors.New("Inf and NaN cannot be JSON encoded")
	// ErrRecursion indicates that a container references an ancestor.
	//lint:ignore ST1005 PHP json_encode error string
	ErrRecursion = errors.New("Recursion detected")
	// ErrOutputLimit indicates that the result would exceed the available bytes.
	ErrOutputLimit = errors.New("render output limit exceeded during JSON encoding")
	// ErrUnsupportedType indicates an unsupported Go value.
	//lint:ignore ST1005 PHP json_encode error string
	ErrUnsupportedType = errors.New("Type is not supported")
)

// JSONValue accepts nil, bool, string, the built-in integer and float types,
// []JSONValue, Array and Object. Use ordered entries rather than Go maps.
type JSONValue = any

// Entry holds a key and value in an ordered PHP collection.
type Entry struct {
	Key   string    // Key is the member name or the decimal array index.
	Value JSONValue // Value is the associated value.
}

// Array is an insertion-ordered PHP array with unique keys. Canonical decimal keys "0", "1",
// etc. in order encode as a list, otherwise it encodes as an object.
type Array []Entry

// Object is an insertion-ordered PHP object with unique keys. Keys beginning with NUL represent
// non-public PHP members and are omitted.
type Object []Entry

// EncodeJSON produces PHP json_encode bytes. Pass BladeDefault and DefaultDepth
// for omitted Blade options, or flags of zero for explicit PHP defaults. A
// depth of zero permits scalars only. A negative byte budget is unlimited.
func EncodeJSON(v JSONValue, flags JSONFlags, maxDepth, maxOutputBytes int) (string, error) {
	return encode(v, flags, maxDepth, maxOutputBytes, false, nil)
}

// EncodeJS produces Laravel Js::from bytes. Caller flags augment Laravel's
// required flags. Strings use single quotes and nonempty containers use
// JSON.parse. Like Laravel, UnescapedLineTerminators explicitly opts out of
// the default escaping of U+2028 and U+2029.
func EncodeJS(v JSONValue, flags JSONFlags, maxDepth, maxOutputBytes int) (string, error) {
	return encode(v, flags|BladeDefault|UnescapedUnicode|ThrowOnError|InvalidUTF8Substitute,
		maxDepth, maxOutputBytes, true, nil)
}

type emitter func(string) error

// EncodeMetered checks each measured byte and reserves the final size before allocating.
func EncodeMetered(v JSONValue, flags JSONFlags, depth int, js bool, measure, reserve func(int) error) (string, error) {
	if js {
		flags |= BladeDefault | UnescapedUnicode | ThrowOnError | InvalidUTF8Substitute
	}
	return encode(v, flags, depth, UnlimitedOutput, js, &meter{measure, reserve})
}

type meter struct{ measure, reserve func(int) error }

func encode(v JSONValue, flags JSONFlags, depth, limit int, js bool, accounting *meter) (string, error) {
	// Measure the final representation before allocating the output. For JS
	// containers this also charges the outer quoting, without a JSON buffer.
	size := 0
	if err := emitValue(v, flags, depth, js, func(s string) error {
		if len(s) > int(^uint(0)>>1)-size || (limit >= 0 && len(s) > limit-size) {
			return ErrOutputLimit
		}
		size += len(s)
		if accounting != nil {
			return accounting.measure(len(s))
		}
		return nil
	}); err != nil {
		return "", err
	}
	if accounting != nil {
		if err := accounting.reserve(size); err != nil {
			return "", err
		}
	}
	var out strings.Builder
	out.Grow(size)
	if err := emitValue(v, flags, depth, js, func(s string) error {
		if len(s) > size-out.Len() {
			return ErrOutputLimit
		}
		out.WriteString(s)
		return nil
	}); err != nil {
		return "", err
	}
	return out.String(), nil
}

func emitValue(v JSONValue, flags JSONFlags, depth int, js bool, out emitter) error {
	if js {
		if s, ok := v.(string); ok {
			if err := out("'"); err != nil {
				return err
			}
			if numeric, ok := numericText(s, flags); ok {
				// Laravel strips the first and last byte even when the
				// original string was encoded as a number.
				if len(numeric) > 2 {
					if err := out(numeric[1 : len(numeric)-1]); err != nil {
						return err
					}
				}
			} else if err := stringContents(out, s, flags); err != nil {
				return err
			}
			return out("'")
		}
		root := containerOf(v, flags)
		if root.hasEntries() {
			if err := out("JSON.parse('"); err != nil {
				return err
			}
			inner := func(s string) error { return stringContents(out, s, flags) }
			if err := emitJSON(v, flags, depth, inner); err != nil {
				return err
			}
			return out("')")
		}
	}
	return emitJSON(v, flags, depth, out)
}

type containerID struct {
	ptr uintptr
	len int
	typ uint8
}

type container struct {
	values  []JSONValue
	entries []Entry
	typ     uint8 // 1: Go list, 2: PHP array, 3: PHP object
	list    bool
	next    int
	first   bool
	id      containerID
}

func containerOf(v JSONValue, flags JSONFlags) container {
	switch v := v.(type) {
	case []JSONValue:
		return container{values: v, typ: 1, list: flags&ForceObject == 0, first: true}
	case Array:
		return container{entries: v, typ: 2, list: flags&ForceObject == 0, first: true}
	case Object:
		return container{entries: v, typ: 3, first: true}
	default:
		return container{}
	}
}

func (c container) hasEntries() bool {
	if c.typ != 3 {
		return len(c.values)+len(c.entries) != 0
	}
	for _, entry := range c.entries {
		if !strings.HasPrefix(entry.Key, "\x00") {
			return true
		}
	}
	return false
}

func (c *container) nextEntry() (Entry, bool) {
	if c.typ == 1 && c.next < len(c.values) {
		i := c.next
		c.next++
		key := ""
		if !c.list {
			key = strconv.Itoa(i)
		}
		return Entry{key, c.values[i]}, true
	}
	for c.next < len(c.entries) {
		entry := c.entries[c.next]
		c.next++
		if c.typ != 3 || !strings.HasPrefix(entry.Key, "\x00") {
			return entry, true
		}
	}
	return Entry{}, false
}

func emitJSON(v JSONValue, flags JSONFlags, maxDepth int, out emitter) error {
	var stack []container
	var ancestors map[containerID]bool
	visit := func(v JSONValue) error {
		c := containerOf(v, flags)
		if c.typ == 0 {
			return scalar(out, v, flags)
		}
		if len(stack) >= hardMaxDepth || len(stack) >= maxDepth && flags&PartialOutputOnError == 0 {
			return ErrDepth
		}
		if c.hasEntries() {
			if c.typ == 1 {
				c.id = containerID{reflect.ValueOf(c.values).Pointer(), len(c.values), c.typ}
			} else {
				c.id = containerID{reflect.ValueOf(c.entries).Pointer(), len(c.entries), c.typ}
			}
			if ancestors[c.id] {
				if flags&PartialOutputOnError != 0 {
					return out("null")
				}
				return ErrRecursion
			}
		}
		open, close := "{", "}"
		if c.list {
			for i, entry := range c.entries {
				key, ok := IntegerKey(entry.Key)
				if !ok || key != int64(i) {
					c.list = false
					break
				}
			}
			if c.list {
				open, close = "[", "]"
			}
		}
		if c.id.ptr == 0 {
			return out(open + close)
		}
		if err := out(open); err != nil {
			return err
		}
		if ancestors == nil {
			ancestors = make(map[containerID]bool)
		}
		ancestors[c.id] = true
		stack = append(stack, c)
		return nil
	}
	if err := visit(v); err != nil {
		return err
	}
	for len(stack) != 0 {
		frame := &stack[len(stack)-1]
		entry, ok := frame.nextEntry()
		if !ok {
			if err := indent(out, flags, len(stack)-1); err != nil {
				return err
			}
			close := "}"
			if frame.list {
				close = "]"
			}
			if err := out(close); err != nil {
				return err
			}
			delete(ancestors, frame.id)
			*frame = container{}
			stack = stack[:len(stack)-1]
			continue
		}
		if !frame.first {
			if err := out(","); err != nil {
				return err
			}
		}
		frame.first = false
		if err := indent(out, flags, len(stack)); err != nil {
			return err
		}
		if !frame.list {
			if err := quoted(out, entry.Key, flags, true); err != nil {
				return err
			}
			colon := ":"
			if flags&PrettyPrint != 0 {
				colon = ": "
			}
			if err := out(colon); err != nil {
				return err
			}
		}
		if err := visit(entry.Value); err != nil {
			return err
		}
	}
	return nil
}

func indent(out emitter, flags JSONFlags, depth int) error {
	if flags&PrettyPrint == 0 {
		return nil
	}
	if err := out("\n"); err != nil {
		return err
	}
	for range depth {
		if err := out("    "); err != nil {
			return err
		}
	}
	return nil
}

func scalar(out emitter, v JSONValue, flags JSONFlags) error {
	switch v := v.(type) {
	case nil:
		return out("null")
	case bool:
		return out(strconv.FormatBool(v))
	case string:
		if text, ok := numericText(v, flags); ok {
			return out(text)
		}
		return quoted(out, v, flags, false)
	case float64:
		return float(out, v, flags)
	case float32:
		return float(out, float64(v), flags)
	case int:
		return out(strconv.FormatInt(int64(v), 10))
	case int8:
		return out(strconv.FormatInt(int64(v), 10))
	case int16:
		return out(strconv.FormatInt(int64(v), 10))
	case int32:
		return out(strconv.FormatInt(int64(v), 10))
	case int64:
		return out(strconv.FormatInt(v, 10))
	case uint:
		return out(strconv.FormatUint(uint64(v), 10))
	case uint8:
		return out(strconv.FormatUint(uint64(v), 10))
	case uint16:
		return out(strconv.FormatUint(uint64(v), 10))
	case uint32:
		return out(strconv.FormatUint(uint64(v), 10))
	case uint64:
		return out(strconv.FormatUint(v, 10))
	case uintptr:
		return out(strconv.FormatUint(uint64(v), 10))
	default:
		if flags&PartialOutputOnError != 0 {
			return out("null")
		}
		return ErrUnsupportedType
	}
}

func numericText(input string, flags JSONFlags) (string, bool) {
	if flags&NumericCheck == 0 || !IsNumeric(input) {
		return "", false
	}
	s := strings.Trim(input, " \t\r\n\v\f")
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return strconv.FormatInt(i, 10), true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return "", false
	}
	return floatText(f, flags), true
}

func float(out emitter, f float64, flags JSONFlags) error {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		if flags&PartialOutputOnError != 0 {
			return out("0")
		}
		return ErrNonFiniteFloat
	}
	return out(floatText(f, flags))
}

func floatText(f float64, flags JSONFlags) string {
	var tmp [32]byte
	scientific := strconv.AppendFloat(tmp[:0], f, 'e', -1, 64)
	at := len(scientific) - 1
	for scientific[at] != 'e' {
		at--
	}
	exponent, _ := strconv.Atoi(string(scientific[at+1:]))
	if exponent >= -4 && exponent < 17 {
		decimal := strconv.AppendFloat(tmp[:0], f, 'f', -1, 64)
		if flags&PreserveZeroFraction != 0 && !strings.ContainsRune(string(decimal), '.') {
			decimal = append(decimal, '.', '0')
		}
		return string(decimal)
	}
	if !strings.ContainsRune(string(scientific[:at]), '.') {
		sign := scientific[at+1]
		scientific = append(scientific[:at], '.', '0', 'e', sign)
	} else {
		scientific = scientific[:at+2]
	}
	if exponent < 0 {
		exponent = -exponent
	}
	return string(strconv.AppendInt(scientific, int64(exponent), 10))
}

func quoted(out emitter, s string, flags JSONFlags, key bool) error {
	if flags&(InvalidUTF8Ignore|InvalidUTF8Substitute) == 0 && !utf8.ValidString(s) {
		if flags&PartialOutputOnError != 0 {
			if key {
				return out("\"\"")
			}
			return out("null")
		}
		return ErrInvalidUTF8
	}
	if err := out("\""); err != nil {
		return err
	}
	if err := stringContents(out, s, flags); err != nil {
		return err
	}
	return out("\"")
}

func stringContents(out emitter, s string, flags JSONFlags) error {
	for i := 0; i < len(s); {
		r, n := phpRune(s[i:])
		part := ""
		if n < 0 {
			n = -n
			if flags&InvalidUTF8Ignore != 0 {
				i += n
				continue
			}
			part = "\ufffd"
		} else {
			part = s[i : i+n]
		}
		i += n
		switch {
		case r == '"' && flags&HexQuot != 0:
			part = `\u0022`
		case r == '"':
			part = `\"`
		case r == '\\':
			part = `\\`
		case r == '/' && flags&UnescapedSlashes == 0:
			part = `\/`
		case r == '<' && flags&HexTag != 0:
			part = `\u003C`
		case r == '>' && flags&HexTag != 0:
			part = `\u003E`
		case r == '&' && flags&HexAmp != 0:
			part = `\u0026`
		case r == '\'' && flags&HexApos != 0:
			part = `\u0027`
		case r == '\b':
			part = `\b`
		case r == '\f':
			part = `\f`
		case r == '\t':
			part = `\t`
		case r == '\n':
			part = `\n`
		case r == '\r':
			part = `\r`
		case r < 0x20 || (r >= 0x80 && flags&UnescapedUnicode == 0) ||
			((r == 0x2028 || r == 0x2029) && flags&UnescapedLineTerminators == 0):
			if r > 0xffff {
				hi, lo := utf16.EncodeRune(r)
				if err := unicodeEscape(out, hi); err != nil {
					return err
				}
				r = lo
			}
			if err := unicodeEscape(out, r); err != nil {
				return err
			}
			continue
		}
		if err := out(part); err != nil {
			return err
		}
	}
	return nil
}

func unicodeEscape(out emitter, r rune) error {
	const digits = "0123456789abcdef"
	code := [...]byte{'\\', 'u', digits[r>>12], digits[r>>8&15], digits[r>>4&15], digits[r&15]}
	return out(string(code[:]))
}
