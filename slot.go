package goblade

import (
	"strings"

	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/render"
	"github.com/bowerbird-si/goblade/internal/value"
)

// Slot holds a renderer-produced component capture. For example, echo
// {{ header }} for its HTML and {{ header.Attributes() }} for its attributes.
type Slot struct {
	html  HTML
	attrs AttributeBag
}

// HTML returns the slot's already-rendered markup.
func (s Slot) HTML() HTML { return s.html }

// String returns the rendered slot bytes, without escaping again.
func (s Slot) String() string { return s.html.String() }

// IsEmpty reports whether the trimmed capture has no bytes.
func (s Slot) IsEmpty() bool { return s.html.IsEmpty() }

// IsNotEmpty reports whether the trimmed capture has any bytes.
func (s Slot) IsNotEmpty() bool { return !s.IsEmpty() }

// HasActualContent ignores HTML comments and PHP trim whitespace.
func (s Slot) HasActualContent() bool {
	text := s.String()
	for {
		before, rest, found := strings.Cut(text, "<!--")
		if render.TrimSlot(before) != "" {
			return true
		}
		if !found {
			return false
		}
		_, text, found = strings.Cut(rest, "-->")
		if !found {
			return true
		}
	}
}

// Attributes returns an immutable bag for the named slot's attributes.
func (s Slot) Attributes() AttributeBag { return s.attrs }

type slotCapture struct {
	named    map[string]any
	preserve bool
}

func (s *slotCapture) set(name string, v any) {
	if s.named == nil {
		s.named = make(map[string]any, 4)
	}
	s.named[name] = v
}

var slotExcludedName = map[string]bool{"name": true}

func (v *viewRun) captureSlot(op *ir.Op, f render.Frame) error {
	if v.slots == nil {
		return &Error{Kind: ErrRender, Message: "slot has no active component"}
	}
	if err := v.enter(); err != nil {
		return err
	}
	defer v.b.PopDepth()
	var err error
	name := op.Name
	var attrs AttributeBag
	var text string
	switch {
	case op.TagKey == "":
		name, err = stringArg(f.Scope, op.Args[0])
		if err != nil {
			return err
		}
		if len(op.Args) == 3 {
			raw, err := f.Scope.EvalWithRecover(op.Args[2])
			if err != nil {
				return err
			}
			rows, err := value.Iter(raw, v.b)
			if err != nil {
				return err
			}
			if err = v.b.ChargeExpansion(len(rows)); err != nil {
				return err
			}
			for _, row := range rows {
				k, err := stringValue(row.Key)
				if err != nil {
					return err
				}
				attr, err := v.bagEntry(k, row.Value.Unwrap(), true)
				if err != nil {
					return err
				}
				attrs.attributes = append(attrs.attributes, attr)
			}
		}
		if len(op.Args) >= 2 && op.Close == "" {
			x, err := f.Scope.EvalWithRecover(op.Args[1])
			if err != nil {
				return err
			}
			if err = v.b.ChargeWork(len(name)); err != nil {
				return err
			}
			if err = ValidateComponentName(name); err != nil {
				return err
			}
			slotKey := camel(name)
			if v.slots.preserve {
				slotKey = name
			}
			v.slots.set(slotKey, x.Unwrap())
			return nil
		} else {
			c, err := v.body(op, f)
			if err != nil {
				return err
			}
			text = c.Text
		}
	default:
		var a attributes
		if err = v.evalAttributes(&a, op.Attributes, f.Scope); err != nil {
			return err
		}
		if name == "" {
			x, ok := a.get("name")
			if !ok {
				return badType("slot requires a name")
			}
			name, err = stringValue(x.val)
			if err != nil {
				return err
			}
		}
		attrs, err = v.attributeBag(&a, slotExcludedName)
		if err != nil {
			return err
		}
		c, err := v.body(op, f)
		if err != nil {
			return err
		}
		text = c.Text
	}
	if err = v.b.ChargeWork(len(name) + len(text)); err != nil {
		return err
	}
	if err = ValidateComponentName(name); err != nil {
		return err
	}
	slotKey := camel(name)
	slotText := render.TrimSlot(text)
	if v.slots.preserve {
		slotKey = name
		slotText = text
	}
	v.slots.set(slotKey, Slot{html: TrustedHTML(slotText), attrs: attrs})
	return nil
}
