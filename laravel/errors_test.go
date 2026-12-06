package laravel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"go.laravel.com/session"
	"go.laravel.com/validation"
)

func TestErrorSetLimits(t *testing.T) {
	for _, tc := range []struct {
		name string
		test func(context.Context, *errorSet) error
	}{
		{"fields", func(ctx context.Context, set *errorSet) error {
			return set.merge(ctx, "login", make(validation.Errors, maxErrorFields+1))
		}},
		{"messages", func(ctx context.Context, set *errorSet) error {
			return set.merge(ctx, "login", validation.Errors{{Field: "one", Messages: make([]string, maxErrorMessages+1)}})
		}},
		{"bytes", func(ctx context.Context, set *errorSet) error {
			return set.merge(ctx, "login", validation.Errors{{Field: "one", Messages: []string{strings.Repeat("x", maxErrorBytes)}}})
		}},
		{"bags", func(ctx context.Context, set *errorSet) error {
			for i := 0; i <= maxErrorBags; i++ {
				if err := set.merge(ctx, strconv.Itoa(i), nil); err != nil {
					return err
				}
			}
			return nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var set errorSet
			if err := tc.test(t.Context(), &set); !errors.Is(err, goblade.ErrLimit) || !strings.Contains(err.Error(), tc.name) {
				t.Fatalf("error limit = %v", err)
			}
		})
	}
}

func TestErrorsForPreservesOrderOwnershipAndLimitsCombinedBags(t *testing.T) {
	s := session.New("", nil)
	flashed := validation.Errors{
		{Field: "email", Messages: []string{"flashed"}},
		{Field: "name", Messages: []string{"first name"}},
	}
	s.FlashErrors("", flashed)
	inline := validation.Errors{
		{Field: "email", Messages: []string{"inline"}},
		{Field: "address", Messages: []string{"inline address"}},
	}
	var set errorSet
	if err := set.merge(t.Context(), session.DefaultBag, inline); err != nil {
		t.Fatal(err)
	}
	inline[0].Messages[0] = "changed"
	bag, err := errorsFor(t.Context(), s, set.bags)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"flashed", "inline", "first name", "inline address"}
	if got := bag.All(); !slices.Equal(got, want) || bag.Count() != len(want) || bag.First() != want[0] {
		t.Fatalf("merged errors = %q, count %d", got, bag.Count())
	}
	copied := bag.Get("email")
	copied[0] = "changed"
	if got := bag.First("email"); got != "flashed" || !bag.Has("email", "address") {
		t.Fatalf("indexed email = %q", got)
	}
	if len(s.Errors("").Messages("email")) != 1 {
		t.Fatal("inline messages leaked into the session")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := errorsFor(canceled, s, set.bags); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preparation = %v", err)
	}

	s.FlashErrors("other", distinctFields(maxErrorFields-1))
	if _, err := errorsFor(t.Context(), s, set.bags); !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("combined bags should exceed field limit: %v", err)
	}
}

func distinctFields(n int) validation.Errors {
	fields := make(validation.Errors, n)
	for i := range fields {
		fields[i] = validation.FieldError{Field: strconv.Itoa(i), Messages: []string{"invalid"}}
	}
	return fields
}

func TestErrorSetIndexesDistinctFields(t *testing.T) {
	for _, n := range []int{32, maxErrorFields / 2} {
		var set errorSet
		fields := distinctFields(n)
		for range 2 {
			if err := set.merge(t.Context(), "login", fields); err != nil {
				t.Fatal(err)
			}
		}
		got := set.bags["login"]
		if len(got.index) != n || len(got.fields) != n || got.count != 2*n {
			t.Fatalf("n=%d: index=%d, fields=%d, messages=%d", n, len(got.index), len(got.fields), got.count)
		}
		for i, field := range fields {
			if got.index[field.Field] != i || len(got.messages(field.Field)) != 2 {
				t.Fatalf("field %s is not indexed at position %d", field.Field, i)
			}
		}
	}
}

func BenchmarkErrorSetDistinctFields(b *testing.B) {
	for _, n := range []int{256, 1024, 4096} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			fields := distinctFields(n)
			ctx := b.Context()
			for b.Loop() {
				var set errorSet
				if err := set.merge(ctx, "login", fields); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
