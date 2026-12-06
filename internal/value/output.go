package value

import (
	"math"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
)

// Echo produces an escaped or raw chunk and reserves its final output bytes.
// Trusted HTML and the explicitly raw form do not undergo HTML escaping.
func Echo(v Value, b *budget.Budget, raw bool) (string, error) {
	return EchoWithEncoding(v, b, raw, true)
}

// EchoWithEncoding renders an echo with explicit HTML entity handling.
func EchoWithEncoding(v Value, b *budget.Budget, raw, double bool) (string, error) {
	return escape(v, b, raw, true, double)
}

// EscapeText escapes a value without consuming output bytes. It returns plain
// text even when the input is explicitly trusted markup.
func EscapeText(v Value, b *budget.Budget) (string, error) {
	return escape(v, b, false, false, true)
}

func escape(v Value, b *budget.Budget, raw, output, double bool) (string, error) {
	reserve := b.CheckOutput
	if output {
		reserve = b.ChargeOutput
	}
	t, err := Display(v, b)
	if err != nil {
		return "", err
	}
	if raw || t.Trusted {
		if err = reserve(len(t.String)); err != nil {
			return "", err
		}
		return t.String, nil
	}
	w := escapeSize{b: b}
	if _, err = encode.EscapeTo(&w, t.String, double); err != nil {
		return "", err
	}
	if err = b.ChargeWork(w.size); err != nil {
		return "", err
	}
	if err = reserve(w.size); err != nil {
		return "", err
	}
	var out strings.Builder
	out.Grow(w.size)
	if _, err = encode.EscapeTo(&out, t.String, double); err != nil {
		return "", err
	}
	return out.String(), nil
}

type escapeSize struct {
	b    *budget.Budget
	size int
}

func (w *escapeSize) Write(p []byte) (int, error)       { return w.add(len(p)) }
func (w *escapeSize) WriteString(s string) (int, error) { return w.add(len(s)) }
func (w *escapeSize) add(n int) (int, error) {
	if n > math.MaxInt-w.size {
		return 0, &budget.Error{Kind: budget.KindLimit, Resource: "escaped output"}
	}
	w.size += n
	if err := w.b.CheckOutput(w.size); err != nil {
		return 0, err
	}
	if err := w.b.ChargeWork(n); err != nil {
		return 0, err
	}
	return n, nil
}
