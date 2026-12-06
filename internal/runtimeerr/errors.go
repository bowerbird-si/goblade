// Package runtimeerr owns the error identities shared by Goblade and its runtime.
package runtimeerr

import "errors"

var (
	ErrType       = errors.New("goblade: type error")
	ErrRender     = errors.New("goblade: render error")
	ErrLimit      = errors.New("goblade: limit exceeded")
	ErrMissingKey = errors.New("goblade: missing key")
)
