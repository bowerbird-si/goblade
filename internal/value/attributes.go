package value

import (
	"math"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/encode"
)

type attributeView interface {
	GobladeAttributeLen() int
	GobladeAttributeAt(int) (string, any)
	GobladeAttributeTextAt(int, *budget.Budget) (name, text string, escape, skip bool, err error)
}

type readOnlyEntries struct {
	n  int
	at func(int) (string, any)
}

// ReadOnlyEntries bridges bag-owned nested data without exposing a mutable slice.
func ReadOnlyEntries(n int, at func(int) (string, any)) Ordered {
	return readOnlyEntries{n: n, at: at}
}

func (a readOnlyEntries) Len() int { return a.n }
func (a readOnlyEntries) At(i int) (Value, Value) {
	if i < 0 || i >= a.n {
		return Value{}, Value{}
	}
	name, x := a.at(i)
	return Wrap(name), Wrap(x)
}
func (a readOnlyEntries) Lookup(k Value, b *budget.Budget) (Value, bool, error) {
	return lookupAttribute(a.n, a.at, k, b)
}

func lookupAttribute(n int, at func(int) (string, any), k Value, b *budget.Budget) (Value, bool, error) {
	if k.kind != KindString {
		return Value{}, false, nil
	}
	name := k.string()
	for i := 0; i < n; i++ {
		if err := b.ChargeWork(1); err != nil {
			return Value{}, false, err
		}
		key, x := at(i)
		if err := b.ChargeWork(min(len(name), len(key))); err != nil {
			return Value{}, false, err
		}
		if key == name {
			return Wrap(x), true, nil
		}
	}
	return Value{}, false, nil
}

func renderAttributes(a attributeView, b *budget.Budget) (string, error) {
	if err := b.ChargeWork(a.GobladeAttributeLen()); err != nil {
		return "", err
	}
	var out strings.Builder
	for i := 0; i < a.GobladeAttributeLen(); i++ {
		name, text, escape, skip, err := a.GobladeAttributeTextAt(i, b)
		if err != nil {
			return "", err
		}
		if skip {
			continue
		}
		if err = b.ChargeWork(len(text)); err != nil {
			return "", err
		}
		if escape {
			// Pre-escaped attribute forms have a different trim boundary than
			// ordinary attributes. Meter and size this intermediate too.
			m := escapeSize{b: b}
			if _, err = encode.EscapeTo(&m, text, true); err != nil {
				return "", err
			}
			if err = b.ChargeWork(m.size); err != nil {
				return "", err
			}
			text = encode.Escape(text, true)
			if err = b.ChargeWork(len(text)); err != nil {
				return "", err
			}
		}
		text = strings.Trim(text, " \t\n\r\x00\v")
		prefix := len(name)
		if prefix > math.MaxInt-4-out.Len() {
			return "", &budget.Error{Kind: budget.KindLimit, Resource: "attribute output"}
		}
		prefix += 3
		if out.Len() != 0 {
			prefix++
		}
		if err = b.ChargeWork(prefix); err != nil {
			return "", err
		}
		size := prefix + out.Len()
		m := escapeSize{b: b, size: size}
		if _, err = encode.EscapeAttributeTo(&m, text); err != nil {
			return "", err
		}
		if err = b.CheckOutput(m.size); err != nil {
			return "", err
		}
		if err = b.ChargeWork(m.size - size); err != nil {
			return "", err
		}
		if out.Len() != 0 {
			out.WriteByte(' ')
		}
		out.WriteString(name)
		out.WriteString("=\"")
		if _, err = encode.EscapeAttributeTo(&out, text); err != nil {
			return "", err
		}
		out.WriteByte('"')
	}
	return out.String(), nil
}
