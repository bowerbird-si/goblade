package goblade

import (
	"testing"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/render"
)

func TestCompiledRuntimeTextOpPreserveSlots(t *testing.T) {
	ops := []ir.Op{
		{Kind: ir.Text, Text: " ", Synthetic: true},
		{Kind: ir.Text, Text: "body", Synthetic: false},
	}
	runWith := func(preserve bool) string {
		t.Helper()
		b := budget.New(budget.DefaultLimits())
		out := render.NewOutput(b)
		defer out.Close()
		rt := &CompiledRuntime{
			v:     &viewRun{session: &session{b: b}},
			ops:   ops,
			frame: render.Frame{Output: out, PreserveSlots: preserve},
		}
		if err := rt.TextOp(0, " "); err != nil {
			t.Fatal(err)
		}
		if err := rt.TextOp(1, "body"); err != nil {
			t.Fatal(err)
		}
		cap, err := out.Capture()
		if err != nil {
			t.Fatal(err)
		}
		return cap.Text
	}

	if got := runWith(false); got != " body" {
		t.Fatalf("PreserveSlots=false got %q, want %q", got, " body")
	}
	if got := runWith(true); got != "body" {
		t.Fatalf("PreserveSlots=true got %q, want %q", got, "body")
	}
}
