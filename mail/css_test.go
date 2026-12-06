package mail

import (
	"errors"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
)

func TestCSSSharedRetainedStyleBudget(t *testing.T) {
	doc, err := parseDocument(t.Context(), "<table>"+strings.Repeat("<tr><td>row</td></tr>", 8)+"</table>")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := parseCSS("tr { color: red; padding: 4px; }", nil)
	if err != nil {
		t.Fatal(err)
	}
	const style = "color: red; padding: 4px;"
	const limit = 3 * len(style)
	if err := applyCSS(t.Context(), doc, rules, limit); !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("applyCSS = %v, want ErrLimit", err)
	}
	styled, retained := 0, 0
	for _, n := range doc.elements {
		if got, ok := attr(n, "style"); ok {
			if got != style {
				t.Fatalf("unexpected merged style %q", got)
			}
			styled++
			retained += len(got)
		}
	}
	if styled != 3 || retained != limit {
		t.Fatalf("retained %d styles and %d bytes, want exactly 3 styles and %d bytes", styled, retained, limit)
	}
}
