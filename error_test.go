package goblade

import (
	"errors"
	"strings"
	"testing"
)

func TestErrorSentinels(t *testing.T) {
	for _, kind := range []error{ErrSyntax, ErrType, ErrRender, ErrLimit, ErrMissingView, ErrMissingKey, ErrDebugAbort} {
		t.Run(kind.Error(), func(t *testing.T) {
			err := &Error{Kind: kind, View: "home", File: "home.blade.html", Line: 2, Col: 3, Message: "expected value", Snippet: "  ?\n  ^", Help: "supply a value", Stack: []Frame{{View: "layout"}}}
			if !errors.Is(err, kind) || !strings.Contains(err.Error(), "home.blade.html:2:3") ||
				!strings.Contains(err.Error(), err.Snippet) || !strings.Contains(err.Error(), err.Help) {
				t.Fatal(err)
			}
			var typed *Error
			if !errors.As(err, &typed) || typed != err || typed.Stack[0].View != "layout" {
				t.Fatal(typed)
			}
		})
	}
}
