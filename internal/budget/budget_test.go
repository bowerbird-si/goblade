package budget

import (
	"context"
	"errors"
	"math"
	"testing"
)

func wantLimit(t *testing.T, err error, which string) {
	t.Helper()
	var got *Error
	if !errors.As(err, &got) || got.Kind != KindLimit || got.Resource != which {
		t.Fatalf("expected %s limit, got %v", which, err)
	}
}

func TestBoundariesAndOverflow(t *testing.T) {
	b := New(Limits{MaxWork: math.MaxInt, MaxOutputBytes: math.MaxInt, MaxExpansion: math.MaxInt, MaxIterations: math.MaxInt})
	for _, tc := range []struct {
		name   string
		charge func(int) error
	}{
		{"work", b.ChargeWork}, {"output bytes", b.ChargeOutput}, {"expansion", b.ChargeExpansion}, {"iterations", b.ChargeIterations},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantLimit(t, tc.charge(-1), tc.name)
			if err := tc.charge(math.MaxInt); err != nil {
				t.Fatal(err)
			}
			wantLimit(t, tc.charge(1), tc.name)
			if err := tc.charge(0); err != nil {
				t.Fatal(err)
			}
		})
	}
	b = New(Limits{MaxWork: 2, MaxIterations: 1})
	wantLimit(t, b.ChargeWork(3), "work")
	if err := b.ChargeWork(2); err != nil {
		t.Fatal(err)
	}
	wantLimit(t, b.ChargeWork(1), "work")
	if err := b.ChargeIteration(); err != nil {
		t.Fatal(err)
	}
	wantLimit(t, b.ChargeIteration(), "iterations")
	wantLimit(t, CheckSlots(math.MaxInt, 64), "allocation size")
}

func TestDefaultAndDisabledWork(t *testing.T) {
	d := DefaultLimits()
	want := Limits{
		MaxOutputBytes: 8 << 20, MaxIterations: 100_000, MaxExpansion: 100_000,
		MaxDepth: 64, MaxDataDepth: 128, MaxWork: DefaultMaxWork,
	}
	if d != want {
		t.Fatalf("wrong defaults %+v", d)
	}
	// Default budget enforces finite DefaultMaxWork.
	def := New(Limits{})
	if def.RemainingWork() != DefaultMaxWork {
		t.Fatalf("RemainingWork = %d, want %d", def.RemainingWork(), DefaultMaxWork)
	}
	if err := def.ChargeWork(DefaultMaxWork); err != nil {
		t.Fatal(err)
	}
	wantLimit(t, def.ChargeWork(1), "work")

	// UnlimitedWork opts out of work metering.
	b := New(Limits{UnlimitedWork: true})
	if err := b.ChargeWork(math.MaxInt); err != nil {
		t.Fatal(err)
	}
	if err := b.ChargeWork(math.MaxInt); err != nil {
		t.Fatal(err)
	}
	if err := b.ChargeWork(-1); err != nil {
		t.Fatal(err)
	}
	if b.work != 0 {
		t.Fatal("disabled work accounting changed the counter")
	}
	if err := b.CheckDataDepth(d.MaxDataDepth); err != nil {
		t.Fatal(err)
	}
	wantLimit(t, b.CheckDataDepth(d.MaxDataDepth+1), "data depth")
}

func TestDepthAndContext(t *testing.T) {
	b := New(Limits{MaxDepth: 2})
	a, err := b.EnterDepth()
	if err != nil {
		t.Fatal(err)
	}
	z, err := b.EnterDepth()
	if err != nil {
		t.Fatal(err)
	}
	if release, err := b.EnterDepth(); release != nil {
		t.Fatal("failed frame returned a release")
	} else {
		wantLimit(t, err, "render depth")
	}
	z()
	z()
	next, err := b.EnterDepth()
	if err != nil {
		t.Fatal(err)
	}
	next()
	a()
	if b.depth != 0 {
		t.Fatalf("unbalanced depth: %d", b.depth)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err = b.CheckContext(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	err = b.CheckContext(ctx)
	var typed *Error
	if !errors.As(err, &typed) || typed.Kind != KindCancelled || !errors.Is(err, context.Canceled) {
		t.Fatalf("bad cancellation: %v", err)
	}
	if err = b.CheckContext(context.Background()); err != nil {
		t.Fatal(err)
	}
}
