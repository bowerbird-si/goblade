package eval

import (
	"reflect"
	"testing"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

func TestCompiledLookupDeclinesAddressableAggregates(t *testing.T) {
	type row struct{ Padding [1 << 20]byte }
	for _, rows := range []any{make([]row, 1), make([][1 << 20]byte, 1)} {
		b := budget.New(budget.Limits{MaxWork: 1})
		outer := NewScope(map[string]any{"item": "shadowed"}, Options{Budget: b})
		s := outer.Child()
		v, ok, err := value.GetIndex(value.Wrap(rows), value.Wrap(0), nil)
		if err != nil || !ok {
			t.Fatalf("read aggregate from slice: %v", err)
		}
		s.Bind("item", v)
		if got, ok := s.CompiledLookup("item"); ok || got != nil {
			t.Fatalf("%T: returned an unmetered aggregate or outer binding", rows)
		}
		ptr, borrowed, ok := s.CompiledFieldReceiver("item")
		if !ok || !borrowed || ptr != reflect.ValueOf(rows).Index(0).Addr().Interface() {
			t.Fatalf("%T: field probe did not borrow aggregate address", rows)
		}
		if !s.HasBinding("item") || b.RemainingWork() != 1 {
			t.Fatalf("%T: probing changed lexical presence or budget", rows)
		}
		if _, err := v.Snapshot(b); err == nil {
			t.Fatalf("%T: tight work budget must reject a real copy", rows)
		}
	}
}
