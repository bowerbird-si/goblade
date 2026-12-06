package encode

import (
	"github.com/bowerbird-si/goblade/internal/testfixture"

	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func oracle(t *testing.T, name string, total int, check func(*testing.T, []byte)) {
	t.Helper()
	path := testfixture.Path(t, filepath.Join("..", "..", "..", "oxblade", "conformance"), "encode", name+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	line, passed := 0, 0
	for scanner.Scan() {
		line++
		if t.Run(strconv.Itoa(line), func(t *testing.T) { check(t, scanner.Bytes()) }) {
			passed++
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if line != total {
		t.Fatalf("read %d fixtures, want %d", line, total)
	}
	t.Logf("%s: %d/%d fixtures passed", name, passed, line)
}

func TestLaravelEscape(t *testing.T) {
	oracle(t, "escape", 542, func(t *testing.T, line []byte) {
		var fixture struct {
			Hex, Output string
			Double      bool
		}
		if err := json.Unmarshal(line, &fixture); err != nil {
			t.Fatal(err)
		}
		raw, err := hex.DecodeString(fixture.Hex)
		if err != nil {
			t.Fatal(err)
		}
		if got := Escape(string(raw), fixture.Double); got != fixture.Output {
			t.Errorf("Escape(%q, %t) = %q, want %q", raw, fixture.Double, got, fixture.Output)
		}
		var out strings.Builder
		n, err := EscapeTo(&out, string(raw), fixture.Double)
		if err != nil || n != len(fixture.Output) || out.String() != fixture.Output {
			t.Errorf("EscapeTo(%q, %t) = %q, %d, %v, want %q (%d bytes)", raw, fixture.Double, out.String(), n, err, fixture.Output, len(fixture.Output))
		}
	})
}

var phpFlags = map[string]JSONFlags{
	"hex_tag": HexTag, "hex_amp": HexAmp, "hex_apos": HexApos, "hex_quot": HexQuot,
	"force_object": ForceObject, "numeric_check": NumericCheck, "pretty_print": PrettyPrint,
	"unescaped_slashes": UnescapedSlashes, "unescaped_unicode": UnescapedUnicode,
	"partial_output_on_error": PartialOutputOnError, "preserve_zero_fraction": PreserveZeroFraction,
	"unescaped_line_terminators": UnescapedLineTerminators, "invalid_utf8_ignore": InvalidUTF8Ignore,
	"invalid_utf8_substitute": InvalidUTF8Substitute, "throw_on_error": ThrowOnError,
}

type oracleResult struct {
	Output *string
	Error  string
}

func (r oracleResult) check(t *testing.T, directive, got string, err error) {
	t.Helper()
	switch {
	case r.Error != "" && (err == nil || err.Error() != r.Error || got != ""):
		t.Errorf("%s = %q, %v, want error %q", directive, got, err, r.Error)
	case r.Error == "" && (err != nil || r.Output == nil || got != *r.Output):
		t.Errorf("%s = %q, %v, want %+v", directive, got, err, r)
		if r.Output != nil {
			t.Logf("expected output %q", *r.Output)
		}
	}
}

func TestLaravelJSONAndJS(t *testing.T) {
	oracle(t, "json-js", 1088, func(t *testing.T, line []byte) {
		var fixture struct {
			Name     string
			Value    json.RawMessage
			Flags    []string
			Depth    *int
			JSON, JS oracleResult
		}
		if err := json.Unmarshal(line, &fixture); err != nil {
			t.Fatal(err)
		}
		var encoded any
		dec := json.NewDecoder(strings.NewReader(string(fixture.Value)))
		dec.UseNumber()
		if err := dec.Decode(&encoded); err != nil {
			t.Fatal(err)
		}
		v := oracleValue(t, encoded)
		depth, flags, jsFlags := DefaultDepth, BladeDefault, JSONFlags(0)
		if fixture.Depth != nil {
			depth = *fixture.Depth
		}
		if fixture.Flags != nil {
			for _, name := range fixture.Flags {
				flag, ok := phpFlags[name]
				if !ok {
					t.Fatalf("unknown flag %q", name)
				}
				jsFlags |= flag
			}
			flags = jsFlags
		}
		got, err := EncodeJSON(v, flags, depth, UnlimitedOutput)
		fixture.JSON.check(t, fixture.Name+" @json", got, err)
		got, err = EncodeJS(v, jsFlags, depth, UnlimitedOutput)
		fixture.JS.check(t, fixture.Name+" @js", got, err)
	})
}

func oracleValue(t *testing.T, input any) JSONValue {
	t.Helper()
	switch v := input.(type) {
	case nil, bool, string:
		return v
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			t.Fatal(err)
		}
		return n
	case map[string]any:
		for kind, raw := range v {
			switch kind {
			case "array", "object":
				pairs := raw.([]any)
				entries := make([]Entry, 0, len(pairs))
				for _, item := range pairs {
					pair := item.([]any)
					entries = append(entries, Entry{fmt.Sprint(oracleValue(t, pair[0])), oracleValue(t, pair[1])})
				}
				if kind == "object" {
					return Object(entries)
				}
				return Array(entries)
			case "float":
				bits, err := strconv.ParseUint(raw.(string), 16, 64)
				if err != nil {
					t.Fatal(err)
				}
				return math.Float64frombits(bits)
			case "bytes":
				b, err := hex.DecodeString(raw.(string))
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			case "nested_depth":
				n, err := raw.(json.Number).Int64()
				if err != nil {
					t.Fatal(err)
				}
				var value JSONValue = Array{}
				for i := int64(1); i < n; i++ {
					value = Array{{"0", value}}
				}
				return value
			case "recursive":
				key := "0"
				if raw == "object" {
					key = "self"
				}
				entries := []Entry{{Key: key}}
				var value JSONValue = Array(entries)
				if raw == "object" {
					value = Object(entries)
				}
				entries[0].Value = value
				return value
			}
		}
	}
	t.Fatalf("unsupported oracle data: %#v", input)
	return nil
}

type limitedWriter struct {
	left int
	err  error
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	n := min(w.left, len(p))
	w.left -= n
	if n < len(p) {
		return n, w.err
	}
	return n, nil
}

func TestEscapeWriteFailure(t *testing.T) {
	stopped := errors.New("stop")
	for _, tc := range []struct {
		writeErr, want error
	}{{nil, io.ErrShortWrite}, {stopped, stopped}} {
		for _, raw := range []string{"abc", "ab<", "a<bc"} {
			n, err := EscapeTo(&limitedWriter{2, tc.writeErr}, raw, true)
			if n != 2 || !errors.Is(err, tc.want) {
				t.Errorf("EscapeTo(%q) = %d, %v, want 2, %v", raw, n, err, tc.want)
			}
		}
	}
}

func TestOutputLimits(t *testing.T) {
	for _, fn := range []func(JSONValue, JSONFlags, int, int) (string, error){EncodeJSON, EncodeJS} {
		for _, v := range []JSONValue{nil, "a'\xff", 2.0, Object{}, Object{{"key", "x</script>"}}, "123", Array{{"0", "💼"}}} {
			flags := BladeDefault | NumericCheck | InvalidUTF8Substitute
			want, err := fn(v, flags, DefaultDepth, UnlimitedOutput)
			if err != nil {
				t.Fatal(err)
			}
			for limit := 0; limit <= len(want); limit++ {
				got, err := fn(v, flags, DefaultDepth, limit)
				if limit < len(want) && (got != "" || !errors.Is(err, ErrOutputLimit)) {
					t.Errorf("limit %d for %q = %q, %v", limit, want, got, err)
				} else if limit == len(want) && (err != nil || got != want) {
					t.Errorf("exact limit %d for %q = %q, %v", limit, want, got, err)
				}
			}
		}
	}
}

func TestCSSListNumericKeys(t *testing.T) {
	entries := []CSSEntry{
		{Key: "00", Text: "leading"},
		{Key: "-1", Text: "negative"},
		{Key: "1e3", Text: "exponent"},
		{Key: "18446744073709551616", Text: "wide"},
		{Key: "1e99999", Text: "overflow"},
		{Key: " +.1 ", Text: "fraction"},
		{Key: "0xFF", Enabled: true},
		{Key: "off"},
	}
	if got, want := ClassList(entries...), "leading negative exponent wide overflow fraction 0xFF"; got != want {
		t.Errorf("ClassList = %q, want %q", got, want)
	}
	if got, want := StyleList(entries...), "leading; negative; exponent; wide; overflow; fraction; 0xFF;"; got != want {
		t.Errorf("StyleList = %q, want %q", got, want)
	}
}
