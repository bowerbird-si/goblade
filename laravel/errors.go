package laravel

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/bowerbird-si/goblade"
	"go.laravel.com/session"
	"go.laravel.com/validation"
)

// ErrorBag is an owned, read-only view of validation messages. For example,
// bag.Bag("login").First("email") returns its first email message.
type ErrorBag struct {
	fields *indexedErrors
	named  map[string]*indexedErrors
}

// Bag selects a named bag, for example bag.Bag("login"). An absent bag is empty.
func (b ErrorBag) Bag(name string) ErrorBag {
	return ErrorBag{fields: b.named[cmp.Or(name, session.DefaultBag)], named: b.named}
}

// Any reports whether there is at least one message, for example errors.Any().
func (b ErrorBag) Any() bool { return b.Count() != 0 }

// Has reports whether each supplied field has a message, for example b.Has("email").
func (b ErrorBag) Has(fields ...string) bool {
	if len(fields) == 0 {
		return false
	}
	for _, field := range fields {
		if len(b.fields.messages(field)) == 0 {
			return false
		}
	}
	return true
}

// First returns the first matching message or "" (for example b.First("email")).
// With no field, it returns the first message in declaration order.
func (b ErrorBag) First(fields ...string) string {
	if len(fields) > 0 {
		if found := b.fields.messages(fields[0]); len(found) > 0 {
			return found[0]
		}
		return ""
	}
	if b.fields == nil {
		return ""
	}
	for _, field := range b.fields.fields {
		if len(field.Messages) > 0 {
			return field.Messages[0]
		}
	}
	return ""
}

// Get returns an owned slice of messages for a field, for example b.Get("email").
func (b ErrorBag) Get(field string) []string { return slices.Clone(b.fields.messages(field)) }

// All returns all messages in declaration order, for example for a summary.
func (b ErrorBag) All() []string {
	var out []string
	if b.fields == nil {
		return nil
	}
	for _, field := range b.fields.fields {
		out = append(out, field.Messages...)
	}
	return out
}

// Count returns the number of messages, not the number of fields.
func (b ErrorBag) Count() int {
	if b.fields == nil {
		return 0
	}
	return b.fields.count
}

// IsEmpty reports whether there are no messages, for example b.IsEmpty().
func (b ErrorBag) IsEmpty() bool { return !b.Any() }

// IsNotEmpty reports whether there are messages, for example b.IsNotEmpty().
func (b ErrorBag) IsNotEmpty() bool { return b.Any() }

func (b ErrorBag) helpers() map[string]any {
	return map[string]any{
		"any": b.Any, "has": b.Has, "first": b.First, "get": b.Get, "all": b.All,
		"count": b.Count, "isEmpty": b.IsEmpty, "isNotEmpty": b.IsNotEmpty,
		"bag":    func(name string) map[string]any { return b.Bag(name).helpers() },
		"getBag": func(name string) map[string]any { return b.Bag(name).helpers() },
	}
}

func (b ErrorBag) bindings() map[string]any {
	m := b.helpers()
	for name := range b.named {
		if _, exists := m[name]; !exists {
			m[name] = b.Bag(name).helpers()
		}
	}
	return m
}

// indexedErrors owns the ordered fields and maintains direct field lookup.
type indexedErrors struct {
	fields validation.Errors
	index  map[string]int
	count  int
}

func (e *indexedErrors) messages(key string) []string {
	if e != nil {
		if i, ok := e.index[key]; ok {
			return e.fields[i].Messages
		}
	}
	return nil
}

// These ceilings apply across all flashed and inline bags for one render.
// Count source records as well as messages so repeated or empty fields cannot
// avoid the bound. Strings are immutable, so the builder only copies headers.
const (
	maxErrorBags     = 128
	maxErrorFields   = 4096
	maxErrorMessages = 16384
	maxErrorBytes    = 4 << 20
)

type errorSet struct {
	bags                    map[string]*indexedErrors
	fields, messages, bytes int
}

func (set *errorSet) chargeBytes(n int) error {
	if n > maxErrorBytes-set.bytes {
		return fmt.Errorf("%w: validation error bytes", goblade.ErrLimit)
	}
	set.bytes += n
	return nil
}

func (set *errorSet) merge(ctx context.Context, name string, fields validation.Errors) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(fields) > maxErrorFields-set.fields {
		return fmt.Errorf("%w: validation error fields", goblade.ErrLimit)
	}
	if err := set.chargeBytes(len(name)); err != nil {
		return err
	}
	dst := set.bags[name]
	if dst == nil {
		if len(set.bags) >= maxErrorBags {
			return fmt.Errorf("%w: validation error bags", goblade.ErrLimit)
		}
		if set.bags == nil {
			set.bags = make(map[string]*indexedErrors)
		}
		dst = &indexedErrors{index: make(map[string]int)}
		set.bags[name] = dst
	}
	set.fields += len(fields)
	for _, field := range fields {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := set.chargeBytes(len(field.Field)); err != nil {
			return err
		}
		if len(field.Messages) == 0 {
			continue
		}
		if len(field.Messages) > maxErrorMessages-set.messages {
			return fmt.Errorf("%w: validation error messages", goblade.ErrLimit)
		}
		i, ok := dst.index[field.Field]
		if !ok {
			i = len(dst.fields)
			dst.index[field.Field] = i
			dst.fields = append(dst.fields, validation.FieldError{Field: field.Field})
		}
		for _, message := range field.Messages {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := set.chargeBytes(len(message)); err != nil {
				return err
			}
			dst.fields[i].Messages = append(dst.fields[i].Messages, message)
			dst.count++
			set.messages++
		}
	}
	return nil
}

func errorsFor(ctx context.Context, s *session.Session, in map[string]*indexedErrors) (ErrorBag, error) {
	if err := ctx.Err(); err != nil {
		return ErrorBag{}, err
	}
	var set errorSet
	if s != nil {
		for name, fields := range s.ErrorBags() {
			if err := set.merge(ctx, name, fields); err != nil {
				return ErrorBag{}, err
			}
		}
	}
	for name, bag := range in {
		if err := set.merge(ctx, name, bag.fields); err != nil {
			return ErrorBag{}, err
		}
	}
	return ErrorBag{named: set.bags, fields: set.bags[session.DefaultBag]}, ctx.Err()
}
