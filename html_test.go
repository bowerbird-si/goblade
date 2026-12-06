package goblade

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestHTMLRejectsDecoders(t *testing.T) {
	const markup = "<strong>OK</strong>"
	h := TrustedHTML(markup)
	for _, input := range []string{`"<script>bad</script>"`, `{}`, `{"raw":"bad"}`, `null`, `true`, `1`} {
		if err := json.Unmarshal([]byte(input), &h); !errors.Is(err, ErrUntrustedHTML) {
			t.Errorf("json.Unmarshal(%s) = %v, want ErrUntrustedHTML", input, err)
		}
		if h.String() != markup {
			t.Fatalf("rejected JSON modified trusted markup: %q", h)
		}
	}
	for _, input := range [][]byte{nil, {}, []byte("<script>bad</script>")} {
		if err := h.UnmarshalText(input); !errors.Is(err, ErrUntrustedHTML) {
			t.Errorf("UnmarshalText(%q) = %v, want ErrUntrustedHTML", input, err)
		}
		if h.String() != markup {
			t.Fatalf("rejected text modified trusted markup: %q", h)
		}
	}
	var zero HTML
	if !zero.IsEmpty() || h.IsEmpty() {
		t.Fatal("IsEmpty disagrees with trusted markup length")
	}
	if data, err := json.Marshal(h); err != nil || string(data) != `"\u003cstrong\u003eOK\u003c/strong\u003e"` {
		t.Fatalf("MarshalJSON = %s, %v", data, err)
	}
}

func ExampleTrustedHTML() {
	markup := TrustedHTML("<strong>OK</strong>")
	fmt.Println(markup.String())
	// Output: <strong>OK</strong>
}
