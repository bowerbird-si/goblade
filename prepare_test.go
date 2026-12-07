package goblade

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/expr"
	"github.com/bowerbird-si/goblade/internal/span"
)

func TestPrepareRenderSharedState(t *testing.T) {
	data := map[string]any{"name": "JANE"}
	c := config{limits: defaultLimits()}
	c.limits.maxOutputBytes = 8
	a, err := prepareRender(context.Background(), c, renderConfig{strictMissingKeys: true}, data)
	if err != nil {
		t.Fatal(err)
	}
	b, err := prepareRender(context.Background(), c, renderConfig{}, data)
	if err != nil {
		t.Fatal(err)
	}
	data["name"] = "changed"
	src, want := `php.strtolower(name)`, "jane"
	if len(eval.DefaultNamespaces()) == 0 {
		src, want = `name`, "JANE"
	}
	x, diagnostics := expr.Parse(src, span.Span{File: 1, End: len(src)}, 0)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if got, err := a.scope.Child().Echo(x, false); got != want || err != nil || a.budget.RemainingOutput() != 4 {
		t.Fatalf("first render: %q, %v, %d bytes left", got, err, a.budget.RemainingOutput())
	}
	if got, err := b.scope.Echo(x, false); got != want || err != nil || b.budget.RemainingOutput() != 4 {
		t.Fatalf("second render: %q, %v, %d bytes left", got, err, b.budget.RemainingOutput())
	}
	missing, _ := expr.Parse("missing", span.Span{File: 1, End: 7}, 0)
	if _, err := a.scope.EvalWithRecover(missing); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("strict render: %v", err)
	}
	if _, err := b.scope.EvalWithRecover(missing); err != nil {
		t.Fatalf("lenient render: %v", err)
	}
}

func TestPrepareRenderLimitsAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p, err := prepareRender(ctx, config{}, renderConfig{}, nil); p.scope != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preparation: %#v, %v", p, err)
	}
	c := config{limits: defaultLimits()}
	c.limits.maxWork = 1
	if p, err := prepareRender(context.Background(), c, renderConfig{}, map[string]any{"a": 1, "b": 2}); p.scope != nil || !errors.Is(err, ErrLimit) {
		t.Fatalf("over-budget preparation: %#v, %v", p, err)
	}
}

func TestRecoverRender(t *testing.T) {
	invoke := func(strict bool) (err error) {
		defer recoverRender(&err, strict)
		panic("private data")
	}
	err := invoke(false)
	var e *Error
	if !errors.Is(err, ErrRender) || !errors.As(err, &e) || strings.Contains(err.Error(), "private data") {
		t.Fatalf("unexpected panic error: %v", err)
	}
	defer func() {
		if recovered := recover(); recovered != "private data" {
			t.Errorf("strict recover returned payload %v", recovered)
		}
	}()
	_ = invoke(true)
}

func TestPrepareRenderArrGetClosureDefault(t *testing.T) {
	p, err := prepareRender(context.Background(), config{}, renderConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{
		`arr.get({x:{y:"yes"}}, "x.missing", func() => "fallback")`: "fallback",
		`arr.get({x:{y:"yes"}}, "x.y", func() => 1 / 0)`:            "yes",
	} {
		x, ds := expr.Parse(src, span.Span{File: 1, End: len(src)}, 0)
		if len(ds) != 0 {
			t.Fatal(ds)
		}
		if got, err := p.scope.Echo(x, false); err != nil || got != want {
			t.Fatalf("%s = %q, %v, want %q", src, got, err, want)
		}
	}
}
