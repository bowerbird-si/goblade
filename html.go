package goblade

import (
	"encoding/json"
	"errors"
)

// ErrUntrustedHTML is returned when a decoder tries to populate an HTML value.
var ErrUntrustedHTML = errors.New("goblade: untrusted data cannot be used as trusted HTML")

// HTML is explicitly trusted markup. Its zero value is empty.
type HTML struct {
	raw    string
	credit *captureCredit
}

// TrustedHTML marks raw markup as trusted, without escaping or sanitizing it.
// For example, TrustedHTML("<strong>OK</strong>") preserves the tags. Never
// pass untrusted input to this function.
func TrustedHTML(raw string) HTML { return HTML{raw: raw} }

// String returns the original markup.
func (h HTML) String() string { return h.raw }

// IsEmpty reports whether the markup has zero bytes.
func (h HTML) IsEmpty() bool { return h.raw == "" }

// MarshalJSON encodes the markup as a JSON string, not a trust marker.
func (h HTML) MarshalJSON() ([]byte, error) { return json.Marshal(h.raw) }

// UnmarshalJSON always rejects input, including JSON null, without changing h.
func (*HTML) UnmarshalJSON([]byte) error { return ErrUntrustedHTML }

// UnmarshalText always rejects input without changing h.
func (*HTML) UnmarshalText([]byte) error { return ErrUntrustedHTML }
