package goblade

import (
	"strconv"

	"github.com/bowerbird-si/goblade/internal/value"
)

// WriteEscapedString writes a string using the configured HTML escaping rules.
func (r *CompiledRuntime) WriteEscapedString(x string) error {
	return r.writeScalar(x, false, false, false)
}

// WriteEscapedInt writes a signed integer without reflection.
func (r *CompiledRuntime) WriteEscapedInt(x int64) error {
	return r.WriteEscapedString(strconv.FormatInt(x, 10))
}

// WriteEscapedUint writes an unsigned integer without reflection.
func (r *CompiledRuntime) WriteEscapedUint(x uint64) error {
	return r.WriteEscapedString(strconv.FormatUint(x, 10))
}

// WriteEscapedFloat writes a floating-point number without reflection.
func (r *CompiledRuntime) WriteEscapedFloat(x float64) error {
	return r.WriteEscapedString(strconv.FormatFloat(x, 'g', -1, 64))
}

// WriteEscapedBool writes true or false without reflection.
func (r *CompiledRuntime) WriteEscapedBool(x bool) error {
	return r.WriteEscapedString(strconv.FormatBool(x))
}

// WriteEscapedHTML preserves the explicit trust of HTML.
func (r *CompiledRuntime) WriteEscapedHTML(x HTML) error { return r.WriteRawString(x.String()) }

// WriteRawString writes an explicitly unescaped string.
func (r *CompiledRuntime) WriteRawString(x string) error { return r.writeScalar(x, true, false, false) }

// WriteEscapedValue writes an echo, honoring safe HTML and entity settings.
func (r *CompiledRuntime) WriteEscapedValue(x any) error { return r.writeValue(x, false, false, false) }

// WriteRawValue writes an unescaped echo.
func (r *CompiledRuntime) WriteRawValue(x any) error { return r.writeValue(x, true, false, false) }

// WriteTripleValue writes a legacy echo, always double-encoding entities.
func (r *CompiledRuntime) WriteTripleValue(x any) error { return r.writeValue(x, false, true, false) }

func (r *CompiledRuntime) writeScalar(text string, raw, triple, echo bool) error {
	if err := r.ChargeWork(len(text)); err != nil {
		return err
	}
	s, err := value.EchoText(text, r.v.b, raw, true, triple || !r.v.engine.cfg.withoutDoubleEncoding)
	if err != nil {
		return err
	}
	if echo {
		r.at = r.ops[r.echoIndex].Open
	}
	return r.frame.Output.WriteCharged(s)
}

func (r *CompiledRuntime) writeValue(x any, raw, triple, echo bool) error {
	var text string
	switch v := x.(type) {
	case nil:
	case string:
		text = v
	case bool:
		text = strconv.FormatBool(v)
	case int:
		text = strconv.Itoa(v)
	case int8:
		text = strconv.FormatInt(int64(v), 10)
	case int16:
		text = strconv.FormatInt(int64(v), 10)
	case int32:
		text = strconv.FormatInt(int64(v), 10)
	case int64:
		text = strconv.FormatInt(v, 10)
	case uint:
		text = strconv.FormatUint(uint64(v), 10)
	case uint8:
		text = strconv.FormatUint(uint64(v), 10)
	case uint16:
		text = strconv.FormatUint(uint64(v), 10)
	case uint32:
		text = strconv.FormatUint(uint64(v), 10)
	case uint64:
		text = strconv.FormatUint(v, 10)
	case uintptr:
		text = strconv.FormatUint(uint64(v), 10)
	case float32:
		text = strconv.FormatFloat(float64(v), 'g', -1, 32)
	case float64:
		text = strconv.FormatFloat(v, 'g', -1, 64)
	case HTML:
		text, raw = v.String(), true
	default:
		s, err := value.EchoWithEncoding(value.Wrap(x), r.v.b, raw, triple || !r.v.engine.cfg.withoutDoubleEncoding)
		if err != nil {
			return err
		}
		if echo {
			r.at = r.ops[r.echoIndex].Open
		}
		return r.frame.Output.WriteCharged(s)
	}
	return r.writeScalar(text, raw, triple, echo)
}
