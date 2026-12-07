// Package render implements the framework-independent IR interpreter.
package render

import (
	"bytes"
	"strings"
	"sync"

	"github.com/bowerbird-si/goblade/internal/budget"
)

const trimBytes = " \t\n\r\x00\x0b"

func TrimSlot(s string) string { return strings.Trim(s, trimBytes) }

var buffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// Capture holds rendered bytes and out-of-band section parent offsets.
// Only the renderer can add a marker, never interpolated data.
type Capture struct {
	Text    string
	Parents []int
}

func (c Capture) TrimView(b *budget.Budget) (Capture, error) {
	i := 0
	for i < len(c.Text) && strings.IndexByte(trimBytes, c.Text[i]) >= 0 {
		i++
	}
	if err := b.ChargeWork(i); err != nil {
		return Capture{}, err
	}
	c.Text = c.Text[i:]
	for j, p := range c.Parents {
		c.Parents[j] = max(p-i, 0)
	}
	return c, nil
}

type Output struct {
	b       *budget.Budget
	buf     *bytes.Buffer
	parents []int
}

func NewOutput(b *budget.Budget) *Output { return &Output{b: b, buf: buffers.Get().(*bytes.Buffer)} }

// Init initializes a stack-allocated Output with a pooled buffer.
func (o *Output) Init(b *budget.Budget) {
	o.b = b
	o.buf = buffers.Get().(*bytes.Buffer)
	o.parents = nil
}

func (o *Output) Close() {
	if o.buf.Cap() <= 64<<10 {
		o.buf.Reset()
		buffers.Put(o.buf)
	}
	o.buf = nil
}

// ReserveRetained reserves a saved copy before Capture allocates it. A section
// parent offset takes at most eight bytes on supported architectures.
func (o *Output) ReserveRetained() error {
	if err := budget.CheckSlots(len(o.parents), 8); err != nil {
		return err
	}
	if err := o.b.ChargeRetainedOutput(len(o.parents) * 8); err != nil {
		return err
	}
	return o.b.ChargeRetainedOutput(o.buf.Len())
}

// Capture copies the text so it remains valid after recycling the buffer.
func (o *Output) Capture() (Capture, error) {
	if err := o.b.ChargeWork(o.buf.Len()); err != nil {
		return Capture{}, err
	}
	return Capture{o.buf.String(), o.parents}, nil
}

func (o *Output) WriteText(s string) error {
	if err := o.b.ChargeOutput(len(s)); err != nil {
		return err
	}
	return o.WriteCharged(s)
}

func (o *Output) WriteCharged(s string) error {
	if err := o.b.ChargeWork(len(s)); err != nil {
		return err
	}
	o.buf.WriteString(s)
	return nil
}

func (o *Output) Parent() error {
	if err := o.b.ChargeExpansion(1); err != nil {
		return err
	}
	if err := o.b.ChargeOutput(1); err != nil {
		return err
	}
	o.parents = append(o.parents, o.buf.Len())
	return nil
}

// Append transfers an existing capture or copies it into an additional output.
func (o *Output) Append(c Capture, alreadyCharged bool) error {
	if !alreadyCharged {
		// Replaying a chunk costs work even when it contains no output bytes.
		if err := o.b.CheckCancellation(); err != nil {
			return err
		}
		if err := o.b.ChargeWork(1); err != nil {
			return err
		}
		if err := o.b.ChargeOutput(len(c.Text)); err != nil {
			return err
		}
		if err := o.b.ChargeOutput(len(c.Parents)); err != nil {
			return err
		}
		if err := o.b.ChargeExpansion(len(c.Parents)); err != nil {
			return err
		}
	}
	if err := o.b.ChargeWork(len(c.Parents)); err != nil {
		return err
	}
	offset := o.buf.Len()
	if err := o.WriteCharged(c.Text); err != nil {
		return err
	}
	for _, p := range c.Parents {
		o.parents = append(o.parents, offset+p)
	}
	return nil
}

func Substitute(b *budget.Budget, content, parent Capture) (Capture, error) {
	if len(content.Parents) == 0 {
		return content, nil
	}
	out := NewOutput(b)
	defer out.Close()
	start := 0
	for i, at := range content.Parents {
		if err := out.WriteCharged(content.Text[start:at]); err != nil {
			return Capture{}, err
		}
		if err := out.Append(parent, i == 0); err != nil {
			return Capture{}, err
		}
		start = at
	}
	if err := out.WriteCharged(content.Text[start:]); err != nil {
		return Capture{}, err
	}
	return out.Capture()
}

// NormalizeEscapedParent replaces "@@parent" with "@parent" within each text
// span separated by section parent markers, never matching across a marker.
func NormalizeEscapedParent(b *budget.Budget, c Capture) (string, error) {
	if err := b.ChargeWork(len(c.Text) + len(c.Parents)); err != nil {
		return "", err
	}
	if !strings.Contains(c.Text, "@@parent") {
		return c.Text, nil
	}
	if len(c.Parents) == 0 {
		return strings.ReplaceAll(c.Text, "@@parent", "@parent"), nil
	}
	var out strings.Builder
	out.Grow(len(c.Text))
	start := 0
	for _, at := range c.Parents {
		if at < start {
			at = start
		}
		if at > len(c.Text) {
			at = len(c.Text)
		}
		out.WriteString(strings.ReplaceAll(c.Text[start:at], "@@parent", "@parent"))
		start = at
	}
	out.WriteString(strings.ReplaceAll(c.Text[start:], "@@parent", "@parent"))
	return out.String(), nil
}

// NormalizeEscapedParentText replaces "@@parent" with "@parent" in plain text,
// such as a @yield fallback string.
func NormalizeEscapedParentText(b *budget.Budget, text string) (string, error) {
	if err := b.ChargeWork(len(text)); err != nil {
		return "", err
	}
	if !strings.Contains(text, "@@parent") {
		return text, nil
	}
	return strings.ReplaceAll(text, "@@parent", "@parent"), nil
}
