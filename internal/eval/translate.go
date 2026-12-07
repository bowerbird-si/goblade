package eval

import (
	"reflect"
	"strconv"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/value"
	"github.com/bowerbird-si/goblade/translate"
)

// TranslationLookup is the engine's render-local text lookup.
type TranslationLookup func(key string, count any, pairs []translate.Replacement, locale string, choice bool) (string, error)

// TranslationValueLookup returns either a translated string or a translated
// group/nested map or slice for expression helpers (__ and trans).
type TranslationValueLookup func(key string, pairs []translate.Replacement, locale string) (any, error)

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

// TranslateValue handles __() and trans() expression calls, returning either a
// translated string or an ordered collection/slice when the key resolves to a
// translation group or nested map.
func (s *Scope) TranslateValue(args []value.Value) (any, error) {
	if len(args) < 1 || len(args) > 3 {
		return nil, typeError("invalid translation argument count")
	}
	key, err := translationString(args[0])
	if err != nil {
		return nil, err
	}
	var replacements []translate.Replacement
	if len(args) > 1 {
		replacements, err = s.translationPairs(args[1])
		if err != nil {
			return nil, err
		}
	}
	locale := ""
	if len(args) > 2 && !args[2].IsNil() {
		locale, err = translationString(args[2])
		if err != nil {
			return nil, err
		}
	}
	if s.state.TranslateValue == nil {
		return s.lookupTranslation(key, nil, replacements, locale, false)
	}
	b := s.state.Budget
	if err := b.CheckCancellation(); err != nil {
		return nil, err
	}
	for _, work := range [...]int{1, len(key), len(replacements), len(locale)} {
		if err := b.ChargeWork(work); err != nil {
			return nil, err
		}
	}
	out, err := s.state.TranslateValue(key, replacements, locale)
	if err != nil {
		return nil, err
	}
	if err := b.CheckCancellation(); err != nil {
		return nil, err
	}
	remaining := b.RemainingOutput()
	return wrapTranslationValue(out, b, &remaining, 0)
}

func wrapTranslationValue(v any, b *budget.Budget, remaining *int, depth int) (any, error) {
	if err := b.CheckCancellation(); err != nil {
		return nil, err
	}
	if err := b.CheckDataDepth(depth); err != nil {
		return nil, err
	}
	if err := b.ChargeWork(1); err != nil {
		return nil, err
	}
	switch x := v.(type) {
	case string:
		if err := b.ChargeWork(len(x)); err != nil {
			return nil, err
		}
		if len(x) > *remaining {
			return nil, &budget.Error{Kind: budget.KindLimit, Resource: "output bytes"}
		}
		*remaining -= len(x)
		return x, b.CheckOutput(len(x))
	case translate.OrderedMap:
		src := x.Entries()
		if err := budget.CheckSlots(len(src), 64); err != nil {
			return nil, err
		}
		if err := b.CheckExpansion(len(src)); err != nil {
			return nil, err
		}
		entries := make([]collections.Entry, len(src))
		for i, e := range src {
			if err := b.ChargeWork(len(e.Key)); err != nil {
				return nil, err
			}
			if len(e.Key) > *remaining {
				return nil, &budget.Error{Kind: budget.KindLimit, Resource: "output bytes"}
			}
			*remaining -= len(e.Key)
			val, err := wrapTranslationValue(e.Value, b, remaining, depth+1)
			if err != nil {
				return nil, err
			}
			entries[i] = collections.Entry{Key: e.Key, Value: val}
		}
		return collections.New(entries, b)
	case map[string]any:
		if err := budget.CheckSlots(len(x), 64); err != nil {
			return nil, err
		}
		if err := b.ChargeExpansion(len(x)); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(x))
		for k, item := range x {
			if err := b.ChargeWork(len(k)); err != nil {
				return nil, err
			}
			if len(k) > *remaining {
				return nil, &budget.Error{Kind: budget.KindLimit, Resource: "output bytes"}
			}
			*remaining -= len(k)
			val, err := wrapTranslationValue(item, b, remaining, depth+1)
			if err != nil {
				return nil, err
			}
			out[k] = val
		}
		return out, nil
	case []any:
		if err := budget.CheckSlots(len(x), 64); err != nil {
			return nil, err
		}
		if err := b.ChargeExpansion(len(x)); err != nil {
			return nil, err
		}
		out := make([]any, len(x))
		for i, item := range x {
			val, err := wrapTranslationValue(item, b, remaining, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil
	default:
		return v, nil
	}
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
