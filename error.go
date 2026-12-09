package goblade

import (
	"errors"
	"fmt"
	"strings"

	"github.com/bowerbird-si/goblade/internal/runtimeerr"
)

var (
	// ErrSyntax matches invalid template syntax.
	ErrSyntax = runtimeerr.ErrSyntax
	// ErrType matches a statically invalid expression or binding.
	ErrType = runtimeerr.ErrType
	// ErrRender matches a runtime evaluation failure.
	ErrRender = runtimeerr.ErrRender
	// ErrLimit matches an exhausted resource budget.
	ErrLimit = runtimeerr.ErrLimit
	// ErrMissingView matches a view that no loader can find.
	ErrMissingView = errors.New("goblade: missing view")
	// ErrMissingKey matches an absent data lookup under strict evaluation.
	ErrMissingKey = runtimeerr.ErrMissingKey
	// ErrJSONEncoding matches template JSON serialization errors, for example a
	// @json depth violation with JSON_THROW_ON_ERROR.
	ErrJSONEncoding = errors.New("goblade: JSON encoding error")
	// ErrDebugAbort matches a deliberate debug stop.
	ErrDebugAbort = errors.New("goblade: debug abort")
	// ErrPolicy matches an operation rejected by a restricted template policy.
	ErrPolicy = errors.New("goblade: restricted policy violation")
)

// Frame identifies a template call site in the render stack.
type Frame struct {
	// View is the logical view name.
	View string
	// File is the diagnostic source name.
	File string
	// Line and Col locate the call site using one-based coordinates.
	Line, Col int
}

// Error reports a template failure. Use errors.Is(err, ErrSyntax) to check its kind.
type Error struct {
	// Kind is the sentinel that classifies the failure.
	Kind error
	// Message describes what failed.
	Message string
	// Help gives an optional correction.
	Help string
	// View is the logical view name.
	View string
	// File is the physical or logical source name.
	File string
	// Line and Col are one-based when known.
	Line, Col int
	// Snippet shows the relevant source line when available.
	Snippet string
	// Stack lists template call sites from innermost to outermost.
	Stack []Frame
	cause error
}

// Error formats the location and failure followed by any snippet and help.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	var out strings.Builder
	name := e.File
	if name == "" {
		name = e.View
	}
	if name != "" {
		out.WriteString(name)
		if e.Line > 0 {
			fmt.Fprintf(&out, ":%d", e.Line)
			if e.Col > 0 {
				fmt.Fprintf(&out, ":%d", e.Col)
			}
		}
		out.WriteString(": ")
	}
	if e.Kind != nil {
		out.WriteString(e.Kind.Error())
	} else {
		out.WriteString("goblade")
	}
	if e.Message != "" {
		out.WriteString(": ")
		out.WriteString(e.Message)
	}
	if e.Snippet != "" {
		out.WriteByte('\n')
		out.WriteString(e.Snippet)
	}
	if e.Help != "" {
		out.WriteString("\nhelp: ")
		out.WriteString(e.Help)
	}
	return out.String()
}

// Unwrap returns the sentinel class of the error.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Kind
}

// Is classifies a failure or checks its underlying cause, such as context.Canceled.
func (e *Error) Is(target error) bool {
	return e != nil && (e.Kind == target || errors.Is(e.cause, target))
}
