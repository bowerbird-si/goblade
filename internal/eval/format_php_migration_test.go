//go:build !goblade_no_format

package eval

import (
	"errors"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

func TestStrictPHPEqualityUsesSharedBudget(t *testing.T) {
	left := value.Wrap(map[string]any{"x": [2]any{int64(1), []any{true}}})
	right := value.Wrap(map[string]any{"x": []any{1, []any{true}}})
	s := strictPHP{b: budget.New(budget.Limits{}), left: map[arrayRef]bool{}, right: map[arrayRef]bool{}}
	if got, err := s.equal(left, right, 0); err != nil || !got {
		t.Fatalf("nested map and sequence equality: %v, %v", got, err)
	}
	for _, tc := range []struct {
		limits   budget.Limits
		resource string
	}{
		{budget.Limits{MaxWork: 3}, "work"},
		{budget.Limits{MaxIterations: 2}, "iterations"},
		{budget.Limits{MaxDataDepth: 1}, "data depth"},
	} {
		s.b = budget.New(tc.limits)
		_, err := s.equal(left, right, 0)
		var limit *budget.Error
		if !errors.As(err, &limit) || limit.Resource != tc.resource {
			t.Fatalf("wanted %s limit, got %v", tc.resource, err)
		}
	}
	a := []any{nil}
	a[0] = a
	s.b = budget.New(budget.Limits{})
	if _, err := s.equal(value.Wrap(a), value.Wrap(a), 0); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}
