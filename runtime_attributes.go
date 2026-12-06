package goblade

import (
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

// GobladeAttributeLen is the internal evaluator's size hook.
func (b AttributeBag) GobladeAttributeLen() int { return len(b.attributes) }

// GobladeAttributeAt is the internal evaluator's read-only entry hook.
func (b AttributeBag) GobladeAttributeAt(i int) (string, any) {
	return runtimeAttributeAt(b.attributes, i)
}

func runtimeAttributeAt(entries Attributes, i int) (string, any) {
	if i < 0 || i >= len(entries) {
		return "", nil
	}
	e := entries[i]
	switch v := e.Value.(type) {
	case Attributes:
		return e.Name, value.ReadOnlyEntries(len(v), func(i int) (string, any) { return runtimeAttributeAt(v, i) })
	case StringableAttribute:
		return e.Name, string(v)
	default:
		return e.Name, v
	}
}

// GobladeAttributeTextAt exposes one attribute's unescaped text to the internal
// evaluator. It never allocates a string proportional to the attribute value.
func (b AttributeBag) GobladeAttributeTextAt(i int, m *budget.Budget) (name, text string, escape, skip bool, err error) {
	if i < 0 || i >= len(b.attributes) {
		return "", "", false, true, nil
	}
	e := b.attributes[i]
	v := e.Value
	for d := 0; ; d++ {
		if err = m.CheckDataDepth(d); err != nil {
			return
		}
		switch x := v.(type) {
		case prependedAttribute:
			if err = m.ChargeWork(1); err != nil {
				return
			}
			v = x.value
			continue
		case nil:
			return e.Name, "", false, true, nil
		case bool:
			if !x {
				return e.Name, "", false, true, nil
			}
			if e.Name != "x-data" && !strings.HasPrefix(e.Name, "wire:") {
				return e.Name, e.Name, false, false, nil
			}
			return e.Name, "", false, false, nil
		case EscapableAttribute:
			return e.Name, x.Text, x.Escape, false, nil
		}
		text, err = attributeText(v)
		return e.Name, text, false, false, err
	}
}

// GobladeAttributeRenderHTML is the internal metered attribute trust boundary.
func (b AttributeBag) GobladeAttributeRenderHTML(m *budget.Budget) (any, error) {
	t, err := value.Display(value.Wrap(b), m)
	if err != nil {
		return nil, err
	}
	return TrustedHTML(t.String), nil
}
