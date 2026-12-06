package render

import (
	"context"
	"errors"
	"testing"

	"github.com/bowerbird-si/goblade/internal/budget"
)

func TestCaptureParentOffsetsAndBudget(t *testing.T) {
	b := budget.New(budget.Limits{MaxOutputBytes: 15})
	out := NewOutput(b)
	if err := out.WriteText("A"); err != nil {
		t.Fatal(err)
	}
	if err := out.Parent(); err != nil {
		t.Fatal(err)
	}
	if err := out.WriteText("[raw @parent]"); err != nil {
		t.Fatal(err)
	}
	c, err := out.Capture()
	out.Close()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Substitute(b, c, Capture{Text: "P"})
	if err != nil || got.Text != "AP[raw @parent]" || len(got.Parents) != 0 || b.RemainingOutput() != 0 {
		t.Fatalf("%#v, %v, %d bytes left", got, err, b.RemainingOutput())
	}
}

func TestCaptureIsOwnedAfterPoolReuse(t *testing.T) {
	b := budget.New(budget.Limits{})
	out := NewOutput(b)
	if err := out.WriteText("first"); err != nil {
		t.Fatal(err)
	}
	first, err := out.Capture()
	out.Close()
	if err != nil {
		t.Fatal(err)
	}
	out = NewOutput(b)
	defer out.Close()
	if err = out.WriteText("other"); err != nil {
		t.Fatal(err)
	}
	if first.Text != "first" {
		t.Fatalf("capture changed to %q", first.Text)
	}
}

func TestEmptyReplayChecksCancellation(t *testing.T) {
	b := budget.New(budget.Limits{})
	ctx, cancel := context.WithCancel(context.Background())
	b.SetContext(ctx)
	cancel()
	out := NewOutput(b)
	defer out.Close()
	if err := out.Append(Capture{}, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("empty replay error = %v; want cancellation", err)
	}
}
