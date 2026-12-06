package encode

import (
	"errors"
	"strings"
	"testing"
)

func TestHardDepthCeiling(t *testing.T) {
	var v JSONValue = nil
	for range hardMaxDepth {
		v = []JSONValue{v}
	}
	if _, err := EncodeJSON(v, PartialOutputOnError, 1, UnlimitedOutput); err != nil {
		t.Fatalf("partial output should bypass only the PHP depth: %v", err)
	}
	for _, encode := range []func(JSONValue, JSONFlags, int, int) (string, error){EncodeJSON, EncodeJS} {
		for _, flags := range []JSONFlags{0, PartialOutputOnError} {
			got, err := encode([]JSONValue{v}, flags, hardMaxDepth+1, UnlimitedOutput)
			if got != "" || !errors.Is(err, ErrDepth) {
				t.Fatalf("hard depth with flags %d: output size %d, error %v", flags, len(got), err)
			}
		}
	}
}

func TestPHP84MalformedUTF8(t *testing.T) {
	for _, tc := range []struct{ input, substitute, ignore string }{
		{"\xe1\xff\x80", "\ufffd", ""},
		{"\xe1\xc0\x80", "\ufffd", ""},
		{"\xe1\x80\xff\x80", "\ufffd\ufffd", ""},
		{"\xe1\xc2\x80", "\ufffd\u0080", "\u0080"},
		{"\xe1\xffA", "\ufffdA", "A"},
		{"\xf1\xff\x80A", "\ufffdA", "A"},
		{"\xf4\x90\x80\x80", "\ufffd", ""},
		{"\xed\xb0\x80", "\ufffd", ""},
		{"\xc0\x80", "\ufffd\ufffd", ""},
		{"\xf5\x80\x80\x80", strings.Repeat("\ufffd", 4), ""},
	} {
		for _, double := range []bool{false, true} {
			entity := "&amp;"
			if double {
				entity = "&amp;amp;"
			}
			if got := Escape(tc.input+"&amp;", double); got != tc.substitute+entity {
				t.Errorf("Escape(%x, %t) = %q, want %q", tc.input, double, got, tc.substitute+entity)
			}
		}
		for flags, want := range map[JSONFlags]string{
			InvalidUTF8Substitute:                     tc.substitute,
			InvalidUTF8Ignore:                         tc.ignore,
			InvalidUTF8Ignore | InvalidUTF8Substitute: tc.ignore,
		} {
			got, err := EncodeJSON(tc.input, flags|UnescapedUnicode, DefaultDepth, UnlimitedOutput)
			if err != nil || got != "\""+want+"\"" {
				t.Errorf("EncodeJSON(%x, %d) = %q, %v, want %q", tc.input, flags, got, err, want)
			}
		}
	}
	got, err := EncodeJSON("\xe1\xff\x80", InvalidUTF8Substitute, DefaultDepth, UnlimitedOutput)
	if got != `"\ufffd"` || err != nil {
		t.Fatalf("JSON with ASCII escapes: %q, %v", got, err)
	}
}
