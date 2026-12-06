package translate

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/php"
	"github.com/bowerbird-si/laravel-go-format/str"
)

// Replacement is one ordered placeholder value, e.g. Replacement{"name", "Ana"}.
// Values can be strings, numbers, booleans, nil, or fmt.Stringer implementations.
type Replacement struct {
	Key   string
	Value any
}

func substitute(ctx context.Context, b *budget.Budget, line string, pairs []Replacement) (string, error) {
	return substituteWithin(ctx, b, line, pairs, nil, b.RemainingOutput())
}

func checkOutput(size, limit int) error {
	if size > limit {
		return &budget.Error{Kind: budget.KindLimit, Resource: "output bytes"}
	}
	return nil
}

func substituteWithin(ctx context.Context, b *budget.Budget, line string, pairs []Replacement, count any, limit int) (string, error) {
	if err := step(ctx, b, len(line)); err != nil {
		return "", err
	}
	if len(pairs) == 0 && count == nil || !strings.Contains(line, ":") {
		return checkedLine(line, limit)
	}
	if err := b.ChargeExpansion(len(pairs)); err != nil {
		return "", err
	}
	// PHP array assignment preserves the first position and the last value.
	order := make([]string, 0, len(pairs))
	values := make(map[string]any, len(pairs))
	for _, pair := range pairs {
		if err := step(ctx, b, len(pair.Key)); err != nil {
			return "", err
		}
		if _, ok := values[pair.Key]; !ok {
			order = append(order, pair.Key)
		}
		values[pair.Key] = pair.Value
	}
	if count != nil && values["count"] == nil {
		if _, ok := values["count"]; !ok {
			order = append(order, "count")
		}
		values["count"] = count
	}
	m := matcher{{}}
	for _, key := range order {
		if len(key) > len(line) && len(key)/4 > len(line) {
			continue // Even full Unicode casing cannot contract this to a match.
		}
		text, err := replacementText(values[key])
		if err != nil {
			return "", err
		}
		if err := step(ctx, b, len(text)); err != nil {
			return "", err
		}
		// Case the value only if its spelling actually matches the message.
		for casing, name := range []string{str.Ucfirst(key), str.Upper(key), key} {
			if len(name) < len(line) {
				if err := m.insert(b, name, text, casing); err != nil {
					return "", err
				}
			}
		}
	}
	return m.apply(ctx, b, line, limit)
}

func replacementText(v any) (string, error) {
	r := reflect.ValueOf(v)
	if r.Kind() == reflect.Pointer && r.IsNil() {
		return "", nil
	}
	switch x := v.(type) {
	case nil:
		return "", nil
	case format.PhpNumber:
		return php.Echo(x), nil
	case fmt.Stringer:
		return x.String(), nil
	case error:
		return x.Error(), nil
	}
	switch r.Kind() {
	case reflect.String:
		return r.String(), nil
	case reflect.Bool:
		return php.Echo(r.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return php.Echo(r.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return php.Echo(format.Uint64(r.Uint())), nil
	case reflect.Float32, reflect.Float64:
		return php.Echo(r.Float()), nil
	}
	return "", fmt.Errorf("translation replacement is not displayable")
}

type matchState struct {
	next          map[byte]int
	fail, longest int
	size, casing  int
	text          string
}

type matcher []matchState

// A reverse Aho-Corasick matcher finds the longest placeholder starting at
// each colon in one pass, even for heavily overlapping colon-containing keys.
func (m *matcher) insert(b *budget.Budget, key, text string, casing int) error {
	if err := b.ChargeWork(len(key) + 1); err != nil {
		return err
	}
	state := 0
	for i := len(key); i >= 0; i-- {
		ch := byte(':')
		if i > 0 {
			ch = key[i-1]
		}
		next := (*m)[state].next[ch]
		if next == 0 {
			if len(*m) == 1<<16 {
				return &budget.Error{Kind: budget.KindLimit, Resource: "translation matcher"}
			}
			if (*m)[state].next == nil {
				(*m)[state].next = make(map[byte]int)
			}
			next = len(*m)
			(*m)[state].next[ch] = next
			*m = append(*m, matchState{})
		}
		state = next
	}
	s := &(*m)[state]
	s.longest, s.size, s.casing, s.text = state, len(key)+1, casing, text
	return nil
}

func (m matcher) advance(at int, ch byte) int {
	for {
		if to := m[at].next[ch]; to != 0 || at == 0 {
			return to
		}
		at = m[at].fail
	}
}

func (m matcher) apply(ctx context.Context, b *budget.Budget, line string, limit int) (string, error) {
	if len(m) == 1 {
		return checkedLine(line, limit)
	}
	queue := make([]int, 0, len(m)-1)
	for _, state := range m[0].next {
		queue = append(queue, state)
	}
	for i := 0; i < len(queue); i++ {
		state := queue[i]
		for ch, child := range m[state].next {
			fail := m.advance(m[state].fail, ch)
			m[child].fail = fail
			if m[child].longest == 0 {
				m[child].longest = m[fail].longest
			}
			queue = append(queue, child)
		}
	}
	type hit struct{ offset, state int }
	var hits []hit
	for i, at := len(line)-1, 0; i >= 0; i-- {
		if i&4095 == 0 {
			if err := b.CheckContext(ctx); err != nil {
				return "", err
			}
		}
		at = m.advance(at, line[i])
		if terminal := m[at].longest; terminal != 0 {
			if err := b.ChargeExpansion(1); err != nil {
				return "", err
			}
			hits = append(hits, hit{i, terminal})
		}
	}
	if len(hits) == 0 {
		return checkedLine(line, limit)
	}
	var out strings.Builder
	write := func(s string) error {
		if err := checkOutput(len(s), limit-out.Len()); err != nil {
			return err
		}
		if err := b.ChargeWork(len(s)); err != nil {
			return err
		}
		out.WriteString(s)
		return nil
	}
	copied := 0
	cased := make(map[int]string)
	for i := len(hits) - 1; i >= 0; i-- {
		h := hits[i]
		if h.offset < copied {
			continue
		}
		if err := write(line[copied:h.offset]); err != nil {
			return "", err
		}
		s := m[h.state]
		text, ok := cased[h.state]
		if !ok {
			text = s.text
			// A Unicode case mapping emits at least one byte per rune.
			// Avoid casing values that cannot fit even with maximal contraction.
			if len(text)/4 > limit-out.Len() {
				return "", &budget.Error{Kind: budget.KindLimit, Resource: "output bytes"}
			}
			switch s.casing {
			case 0:
				text = str.Ucfirst(text)
			case 1:
				text = str.Upper(text)
			}
			cased[h.state] = text
		}
		if err := write(text); err != nil {
			return "", err
		}
		copied = h.offset + s.size
	}
	if err := write(line[copied:]); err != nil {
		return "", err
	}
	return out.String(), nil
}

func checkedLine(line string, limit int) (string, error) {
	if err := checkOutput(len(line), limit); err != nil {
		return "", err
	}
	return line, nil
}
