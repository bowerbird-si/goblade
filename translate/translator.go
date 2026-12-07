// Package translate provides Laravel-compatible translations from Go dictionaries.
package translate

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
)

// Entry is one ordered key/value pair inside a translated map.
type Entry struct {
	Key   string
	Value any
}

// OrderedMap preserves the dictionary key order of a translated group or nested map.
type OrderedMap struct {
	entries []Entry
}

// Entries returns a shallow copy of the ordered key/value pairs.
func (m OrderedMap) Entries() []Entry { return slices.Clone(m.entries) }

// Len returns the number of entries in the map.
func (m OrderedMap) Len() int { return len(m.entries) }

// Translator reads an immutable dictionary and can be shared across requests.
// Construct one with New or LoadDir. Its zero value has no dictionary or locale.
type Translator struct {
	files            catalog
	locale, fallback string
}

func lookupBudget(ctx context.Context) *budget.Budget {
	if b := budget.FromContext(ctx); b != nil {
		return b
	}
	limits := budget.DefaultLimits()
	limits.MaxWork = 32 << 20
	return budget.New(limits)
}

// Locale returns the translator's default locale, e.g. "nl".
func (t *Translator) Locale() string { return t.locale }

// Fallback returns the configured fallback locale, or "" when none is set.
func (t *Translator) Fallback() string { return t.fallback }

// Get returns a printable translation, e.g. Get(ctx, "messages.hello", nil, "").
// Missing and nonprintable collection lines display as the key. An empty locale
// uses the request context, then the translator default.
func (t *Translator) Get(ctx context.Context, key string, replace []Replacement, locale string) (string, error) {
	b := lookupBudget(ctx)
	line, err := t.lookup(ctx, b, key, t.resolveLocale(ctx, locale), true, true)
	if err != nil {
		return "", err
	}
	return substitute(ctx, b, printable(line, key), replace)
}

// GetValue is Get without coercing JSON scalars or collections to template text.
// A translated collection is copied and its string leaves receive replacements.
func (t *Translator) GetValue(ctx context.Context, key string, replace []Replacement, locale string) (any, error) {
	return t.getValue(ctx, key, replace, locale, false)
}

// GetOrderedValue returns a translated string for scalar/missing lines, or an
// OrderedMap / []any preserving dictionary key order for translated groups and
// nested collections with replacements applied to all string leaves.
func (t *Translator) GetOrderedValue(ctx context.Context, key string, replace []Replacement, locale string) (any, error) {
	return t.getValue(ctx, key, replace, locale, true)
}

func (t *Translator) getValue(ctx context.Context, key string, replace []Replacement, locale string, ordered bool) (any, error) {
	b := lookupBudget(ctx)
	line, err := t.lookup(ctx, b, key, t.resolveLocale(ctx, locale), true, true)
	if err != nil {
		return nil, err
	}
	if !line.found || line.json && !truthy(line.v) {
		return substitute(ctx, b, key, replace)
	}
	if ordered && collectionLen(line.v) == 0 {
		return substitute(ctx, b, printable(line, key), replace)
	}
	remaining := b.RemainingOutput()
	var copyValue func(any, int) (any, error)
	copyValue = func(v any, depth int) (any, error) {
		if err := step(ctx, b, 1); err != nil {
			return nil, err
		}
		if err := b.CheckDataDepth(depth); err != nil {
			return nil, err
		}
		switch x := v.(type) {
		case string:
			s, err := substituteWithin(ctx, b, x, replace, nil, remaining)
			remaining -= len(s)
			return s, err
		case *orderedObject:
			if err := b.ChargeExpansion(len(x.entries)); err != nil {
				return nil, err
			}
			if ordered {
				out := make([]Entry, len(x.entries))
				for i, e := range x.entries {
					if err := step(ctx, b, len(e.Key)); err != nil {
						return nil, err
					}
					if err := checkOutput(len(e.Key), remaining); err != nil {
						return nil, err
					}
					remaining -= len(e.Key)
					elem, err := copyValue(e.Value, depth+1)
					if err != nil {
						return nil, err
					}
					out[i] = Entry{Key: e.Key, Value: elem}
				}
				return OrderedMap{entries: out}, nil
			}
			out := make(map[string]any, len(x.entries))
			for _, e := range x.entries {
				if err := step(ctx, b, len(e.Key)); err != nil {
					return nil, err
				}
				if err := checkOutput(len(e.Key), remaining); err != nil {
					return nil, err
				}
				remaining -= len(e.Key)
				elem, err := copyValue(e.Value, depth+1)
				if err != nil {
					return nil, err
				}
				out[e.Key] = elem
			}
			return out, nil
		case map[string]any:
			if err := b.ChargeExpansion(len(x)); err != nil {
				return nil, err
			}
			out := make(map[string]any, len(x))
			for k, item := range x {
				if err := step(ctx, b, len(k)); err != nil {
					return nil, err
				}
				if err := checkOutput(len(k), remaining); err != nil {
					return nil, err
				}
				remaining -= len(k)
				elem, err := copyValue(item, depth+1)
				if err != nil {
					return nil, err
				}
				out[k] = elem
			}
			return out, nil
		case []any:
			if err := b.ChargeExpansion(len(x)); err != nil {
				return nil, err
			}
			out := make([]any, len(x))
			for i, item := range x {
				elem, err := copyValue(item, depth+1)
				if err != nil {
					return nil, err
				}
				out[i] = elem
			}
			return out, nil
		case json.Number:
			n, _ := numFromString(string(x))
			if n.IsInt() {
				return n.Int64(), nil
			}
			return n.Float64(), nil
		default:
			return x, nil
		}
	}
	if line.json && len(replace) > 0 && collectionLen(line.v) == 0 {
		return substitute(ctx, b, printable(line, key), replace)
	}
	return copyValue(line.v, 0)
}

// Choice selects a plural translation, e.g. Choice(ctx, "one|:count items", 2, nil, "").
// Numeric types and countable values are accepted. Missing or nil count
// replacements receive the number automatically.
func (t *Translator) Choice(ctx context.Context, key string, count any, replace []Replacement, locale string) (string, error) {
	b := lookupBudget(ctx)
	if err := step(ctx, b, len(locale)); err != nil {
		return "", err
	}
	if r := reflect.ValueOf(count); r.Kind() == reflect.String {
		if err := step(ctx, b, r.Len()); err != nil {
			return "", err
		}
	}
	n, err := countNumber(count)
	if err != nil {
		return "", err
	}
	primary := t.resolveLocale(ctx, locale)
	selector := primary
	line, err := t.lookup(ctx, b, key, primary, false, false)
	if err != nil {
		return "", err
	}
	if !exists(line, key) {
		selector = prefix(primary)
		if selector != "" {
			line, err = t.lookupGroup(ctx, b, key, selector, false, false)
			if err != nil {
				return "", err
			}
		}
		// Laravel first checks the requested locale, then starts a new
		// lookup at the fallback (including its JSON file). With no
		// fallback, it gets the default line but selects with locale "".
		if selector == "" || !exists(line, key) {
			selector = t.fallback
			at := selector
			if at == "" {
				at = t.locale
			}
			line, err = t.lookup(ctx, b, key, at, true, true)
			if err != nil {
				return "", err
			}
		}
	}
	text := printable(line, key)
	if err := step(ctx, b, len(text)); err != nil {
		return "", err
	}
	var display any = n
	if r := reflect.ValueOf(count); r.Kind() == reflect.String {
		if _, countable := count.(interface{ Len() int }); !countable {
			display = r.String()
		}
	}
	return substituteWithin(ctx, b, choose(text, n, selector), replace, display, b.RemainingOutput())
}

// Has reports whether Get can find a line, including group fallbacks.
func (t *Translator) Has(ctx context.Context, key, locale string) (bool, error) {
	line, err := t.lookup(ctx, lookupBudget(ctx), key, t.resolveLocale(ctx, locale), true, true)
	return exists(line, key), err
}

// HasForLocale reports whether the exact locale has a line, without fallbacks.
func (t *Translator) HasForLocale(ctx context.Context, key, locale string) (bool, error) {
	line, err := t.lookup(ctx, lookupBudget(ctx), key, t.resolveLocale(ctx, locale), false, false)
	return exists(line, key), err
}

type result struct {
	v           any
	json, found bool
}

func exists(r result, key string) bool {
	s, text := r.v.(string)
	return r.found && (r.json || !text || s != key)
}

func printable(r result, key string) string {
	if !r.found || r.json && !truthy(r.v) {
		return key
	}
	switch x := r.v.(type) {
	case string:
		return x
	case json.Number:
		n, _ := numFromString(string(x))
		return echoNumber(n)
	case bool:
		return echoBool(x)
	default:
		return key
	}
}

func truthy(v any) bool {
	switch x := v.(type) {
	case json.Number:
		n, _ := numFromString(string(x))
		return n.Float64() != 0
	case *orderedObject, map[string]any, []any:
		return collectionLen(x) != 0
	default:
		return boolval(x)
	}
}

func collectionLen(v any) int {
	switch x := v.(type) {
	case *orderedObject:
		return len(x.entries)
	case map[string]any:
		return len(x)
	case []any:
		return len(x)
	}
	return 0
}

func (t *Translator) resolveLocale(ctx context.Context, locale string) string {
	if locale == "" || locale == "0" {
		locale = LocaleFromContext(ctx)
		if locale == "" || locale == "0" {
			locale = t.locale
		}
	}
	return locale
}

func prefix(locale string) string {
	i := strings.IndexAny(locale, "_-")
	if i < 1 || i == len(locale)-1 {
		return ""
	}
	for _, c := range locale[:i] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return ""
		}
	}
	return locale[:i]
}

func (t *Translator) lookup(ctx context.Context, b *budget.Budget, key, locale string, usePrefix, fallback bool) (result, error) {
	if err := step(ctx, b, len(key)); err != nil {
		return result{}, err
	}
	if err := step(ctx, b, len(locale)); err != nil {
		return result{}, err
	}
	if line, _ := item(t.files[catalogKey{locale, "*", "*"}], key); line != nil {
		return result{line, true, true}, nil
	}
	return t.lookupGroup(ctx, b, key, locale, usePrefix, fallback)
}

func (t *Translator) lookupGroup(ctx context.Context, b *budget.Budget, key, locale string, usePrefix, fallback bool) (result, error) {
	ns, group, parts := splitKey(key)
	locales := [3]string{locale}
	if usePrefix {
		locales[1] = prefix(locale)
	}
	if fallback {
		locales[2] = t.fallback
	}
	for i, at := range locales {
		if i > 0 && (at == "" || at == "0" || at == locale || i == 2 && at == locales[1]) {
			continue
		}
		if err := step(ctx, b, len(at)); err != nil {
			return result{}, err
		}
		base := t.files[catalogKey{at, ns, group}]
		line := base
		if parts != nil {
			var exact bool
			line, exact = item(base, *parts)
			if !exact && strings.Contains(*parts, ".") {
				line = base
				for p := range strings.SplitSeq(*parts, ".") {
					if err := step(ctx, b, len(p)); err != nil {
						return result{}, err
					}
					line, _ = item(line, p)
					if line == nil {
						break
					}
				}
			}
		}
		if _, ok := line.(string); ok || collectionLen(line) > 0 {
			return result{line, false, true}, nil
		}
	}
	return result{}, nil
}

func splitKey(key string) (ns, group string, parts *string) {
	ns = "*"
	if name, rest, ok := strings.Cut(key, "::"); ok {
		ns = name
		key, _, _ = strings.Cut(rest, "::")
	}
	if group, item, ok := strings.Cut(key, "."); ok {
		return ns, group, &item
	}
	return ns, key, nil
}

func item(v any, key string) (any, bool) {
	switch x := v.(type) {
	case *orderedObject:
		if idx, ok := x.index[key]; ok {
			return x.entries[idx].Value, true
		}
	case map[string]any:
		item, ok := x[key]
		return item, ok
	case []any:
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(x) && strconv.Itoa(i) == key {
			return x[i], true
		}
	}
	return nil, false
}

func step(ctx context.Context, b *budget.Budget, size int) error {
	if err := b.CheckContext(ctx); err != nil {
		return err
	}
	if err := b.ChargeWork(1); err != nil {
		return err
	}
	return b.ChargeWork(size)
}
