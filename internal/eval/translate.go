package eval

import (
	"reflect"
	"strconv"

	"github.com/bowerbird-si/goblade/internal/value"
	"github.com/bowerbird-si/goblade/translate"
)

// TranslationLookup is the engine's render-local text lookup.
type TranslationLookup func(key string, count any, pairs []translate.Replacement, locale string, choice bool) (string, error)

func translationString(v value.Value) (string, error) {
	if v.Kind() != value.KindString {
		return "", typeError("translation key and locale must be strings")
	}
	return reflect.ValueOf(v.Unwrap()).String(), nil
}

// Translate handles the common argument forms used by helpers and directives.
func (s *Scope) Translate(args []value.Value, choice bool) (string, error) {
	first := 1
	var count any
	if choice {
		first++
	}
	if len(args) < first || len(args) > first+2 {
		return "", typeError("invalid translation argument count")
	}
	key, err := translationString(args[0])
	if err != nil {
		return "", err
	}
	if choice {
		v := args[1]
		switch v.Kind() {
		case value.KindMap, value.KindSlice, value.KindCollection, value.KindAttrs:
			count, err = value.Len(v)
			if err != nil {
				return "", err
			}
		case value.KindString, value.KindInt, value.KindUint, value.KindFloat:
			count = v.Unwrap()
		case value.KindBytes:
			count, err = value.Len(v)
			if err != nil {
				return "", err
			}
		default:
			return "", typeError("translation count must be numeric or countable")
		}
	}
	var replacements []translate.Replacement
	if len(args) > first {
		replacements, err = s.translationPairs(args[first])
		if err != nil {
			return "", err
		}
	}
	locale := ""
	if len(args) > first+1 && !args[first+1].IsNil() {
		locale, err = translationString(args[first+1])
		if err != nil {
			return "", err
		}
	}
	return s.lookupTranslation(key, count, replacements, locale, choice)
}

// StartTranslation sets the current block replacements. Laravel keeps one set
// per render, not a stack: a nested block overwrites the outer block's set.
func (s *Scope) StartTranslation(v value.Value) error {
	pairs, err := s.translationPairs(v)
	if err != nil {
		return err
	}
	s.state.langReplace = pairs
	return nil
}

// EndTranslation looks up a captured and trimmed block body.
func (s *Scope) EndTranslation(key string) (string, error) {
	return s.lookupTranslation(key, nil, s.state.langReplace, "", false)
}

func (s *Scope) lookupTranslation(key string, count any, pairs []translate.Replacement, locale string, choice bool) (string, error) {
	b := s.state.Budget
	if err := b.CheckCancellation(); err != nil {
		return "", err
	}
	for _, work := range [...]int{1, len(key), len(pairs), len(locale)} {
		if err := b.ChargeWork(work); err != nil {
			return "", err
		}
	}
	if s.state.Translate == nil {
		return "", typeError("translation is not configured")
	}
	out, err := s.state.Translate(key, count, pairs, locale, choice)
	if err != nil {
		return "", err
	}
	if err := b.CheckCancellation(); err != nil {
		return "", err
	}
	if err := b.ChargeWork(len(out)); err != nil {
		return "", err
	}
	return out, b.CheckOutput(len(out))
}

func (s *Scope) translationPairs(v value.Value) ([]translate.Replacement, error) {
	if v.IsNil() {
		return nil, nil
	}
	switch v.Kind() {
	case value.KindMap, value.KindSlice, value.KindCollection:
	default:
		return nil, typeError("translation replacements must be a map or list")
	}
	entries, err := value.Iter(v, s.state.Budget)
	if err != nil {
		return nil, err
	}
	if err := s.slots(len(entries), 32); err != nil {
		return nil, err
	}
	out := make([]translate.Replacement, 0, len(entries))
	for _, e := range entries {
		var key string
		switch r := reflect.ValueOf(e.Key.Unwrap()); e.Key.Kind() {
		case value.KindString:
			key = r.String()
		case value.KindInt:
			key = strconv.FormatInt(r.Int(), 10)
		case value.KindUint:
			key = strconv.FormatUint(r.Uint(), 10)
		default:
			return nil, typeError("translation replacement key must be a string or integer")
		}
		var raw any
		if !e.Value.IsNil() {
			raw = e.Value.Unwrap()
		}
		out = append(out, translate.Replacement{Key: key, Value: raw})
	}
	return out, nil
}
