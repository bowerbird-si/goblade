package goblade

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrSyntax matches invalid template syntax.
	ErrSyntax = errors.New("goblade: syntax error")
	// ErrType matches a statically invalid expression or binding.
	ErrType = errors.New("goblade: type error")
	// ErrRender matches a runtime evaluation failure.
	ErrRender = errors.New("goblade: render error")
	// ErrLimit matches an exhausted resource budget.
	ErrLimit = errors.New("goblade: limit exceeded")
	// ErrMissingView matches a view that no loader can find.
	ErrMissingView = errors.New("goblade: missing view")
	// ErrMissingKey matches an absent data lookup under strict evaluation.
	ErrMissingKey = errors.New("goblade: missing key")
	// ErrDebugAbort matches a deliberate debug stop.
	ErrDebugAbort = errors.New("goblade: debug abort")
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
