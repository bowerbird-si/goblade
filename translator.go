package goblade

import (
	"context"

	"github.com/bowerbird-si/goblade/translate"
)

// Replacement is one ordered translation placeholder, e.g. Replacement{"name", "Ana"}.
type Replacement = translate.Replacement

// Translator is the text lookup used by @lang, @choice and the translation
// helpers. A translator installed on an Engine must be safe for concurrent
// calls. The built-in translate.Translator implements this interface.
type Translator interface {
	Get(ctx context.Context, key string, replace []Replacement, locale string) (string, error)
	Choice(ctx context.Context, key string, count any, replace []Replacement, locale string) (string, error)
}

var (
	_                    Translator = (*translate.Translator)(nil)
	defaultTranslator, _            = translate.New("en", "en", nil)
)
