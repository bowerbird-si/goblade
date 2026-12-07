//go:build !goblade_no_format

package translate

import (
	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/php"
	"github.com/bowerbird-si/laravel-go-format/str"
)

type phpNumber = format.PhpNumber

func numInt(v int64) phpNumber                 { return format.Int(v) }
func numUint64(v uint64) phpNumber             { return format.Uint64(v) }
func numFloat(v float64) phpNumber             { return format.Float(v) }
func numFromString(s string) (phpNumber, bool) { return format.FromNumericString(s) }
func asPhpNumber(v any) (phpNumber, bool)      { n, ok := v.(format.PhpNumber); return n, ok }
func echoNumber(n phpNumber) string            { return php.Echo(n) }
func echoBool(v bool) string                   { return php.Echo(v) }
func echoInt(v int64) string                   { return php.Echo(v) }
func echoFloat(v float64) string               { return php.Echo(v) }
func intvalNumber(n phpNumber) int64           { return php.Intval(n) }
func boolval(v any) bool                       { return php.Boolval(v) }
func ucfirst(s string) string                  { return str.Ucfirst(s) }
func upper(s string) string                    { return str.Upper(s) }
