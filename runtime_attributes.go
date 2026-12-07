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

// GobladeAttributeOperation exposes the immutable template-facing bag operations
// with render budget enforcement. For example, attributes.Class(["wide"]).
func (b AttributeBag) GobladeAttributeOperation(name string, args []value.Value, m *budget.Budget) (any, error) {
	if err := m.ChargeExpansion(len(b.attributes)); err != nil {
		return nil, err
	}
	if err := m.ChargeWork(len(b.attributes)); err != nil {
		return nil, err
	}
	switch name {
	case "InsertBound":
		if len(args) != 2 {
			return nil, badType("InsertBound expects a key and a value")
		}
		key, err := stringValue(args[0])
		if err != nil {
			return nil, err
		}
		if err = m.ChargeWork(len(key)); err != nil {
			return nil, err
		}
		// In templates, protect newly supplied values as bound attributes.
		return b.InsertBound(key, args[1].Unwrap())
	case "Class", "Style", "Merge":
		if len(args) != 1 {
			return nil, badType("attribute operation expects one collection")
		}
		if name != "Merge" {
			isStyle := name == "Style"
			css, err := cssText(args[0], isStyle, m)
			if err != nil {
				return nil, err
			}
			return b.Merge(Attributes{{Name: strings.ToLower(name), Value: css}}, true)
		}
		var rowBuf [4]value.Entry
		rows, err := value.IterInto(args[0], m, rowBuf[:0])
		if err != nil {
			return nil, err
		}
		if err = m.ChargeExpansion(len(rows)); err != nil {
			return nil, err
		}
		var defBuf [4]Attribute
		var defaults Attributes
		if len(rows) <= len(defBuf) {
			defaults = defBuf[:0]
		} else {
			defaults = make(Attributes, 0, len(rows))
		}
		for _, row := range rows {
			k, err := value.Display(row.Key, m)
			if err != nil {
				return nil, err
			}
			if err := validateAttributeName(k.String); err != nil {
				return nil, err
			}
			if row.Value.Kind() == value.KindString || row.Value.Kind() == value.KindHTML {
				if _, err := value.Display(row.Value, m); err != nil {
					return nil, err
				}
			}
			defaults = append(defaults, Attribute{Name: k.String, Value: row.Value.Unwrap()})
		}
		return b.Merge(defaults, true)
	}

	keys := make([]string, 0, len(args))
	for _, arg := range args {
		key, err := stringValue(arg)
		if err != nil {
			return nil, err
		}
		if err := m.ChargeWork(len(key)); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	switch name {
	case "Only":
		return b.Only(keys...), nil
	case "Except":
		return b.Except(keys...), nil
	case "OnlyProps":
		return b.OnlyProps(keys...), nil
	case "ExceptProps":
		return b.ExceptProps(keys...), nil
	case "WhereStartsWith", "ThatStartWith":
		return b.WhereStartsWith(keys...), nil
	case "WhereDoesntStartWith":
		return b.WhereDoesntStartWith(keys...), nil
	case "All":
		if len(keys) != 0 {
			b = b.Only(keys...)
		}
		return value.ReadOnlyEntries(len(b.attributes), b.GobladeAttributeAt), nil
	default:
		return nil, badType("unknown attribute operation")
	}
}
