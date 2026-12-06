package eval_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/expr"
	"github.com/bowerbird-si/goblade/internal/span"
	"github.com/bowerbird-si/goblade/internal/value"
)

func TestLoopAndClosureLimits(t *testing.T) {
	infinite := statements(t, "for {}")
	for _, tc := range []struct {
		name   string
		limits budget.Limits
		ctx    context.Context
		kind   error
	}{
		{"iterations", budget.Limits{MaxIterations: 4}, context.Background(), goblade.ErrLimit},
		{"work", budget.Limits{MaxWork: 4}, context.Background(), goblade.ErrLimit},
		{"cancelled", budget.Limits{}, cancelled(), context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := eval.NewScope(nil, eval.Options{Budget: budget.New(tc.limits), Context: tc.ctx, Repanic: true})
			err := s.Exec(infinite)
			var at *eval.Error
			if !errors.Is(err, tc.kind) || !errors.As(err, &at) || at.Span != infinite[0].Span {
				t.Fatalf("got %v at %+v, want %v", err, at, tc.kind)
			}
			if tc.kind == goblade.ErrLimit && !strings.Contains(err.Error(), tc.name) {
				t.Fatalf("incorrect resource: %v", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := eval.NewScope(map[string]any{"cancel": func() bool { cancel(); return true }}, eval.Options{Context: ctx, Repanic: true})
	if err := s.Exec(statements(t, "for cancel() {}")); !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-loop cancellation: %v", err)
	}
	s = eval.NewScope(nil, eval.Options{Budget: budget.New(budget.Limits{MaxDepth: 8}), Repanic: true})
	if err := s.Exec(statements(t, "recur := func() => recur()")); err != nil {
		t.Fatal(err)
	}
	e := fails(t, s, "recur()", goblade.ErrLimit)
	if !strings.Contains(e.Error(), "render depth") {
		t.Fatal(e)
	}
	want(t, s, "(func() => 5)()", 5)
	s = eval.NewScope(nil, eval.Options{Budget: budget.New(budget.Limits{MaxDepth: 1000, MaxWork: 100}), Repanic: true})
	if err := s.Exec(statements(t, "recur := func() => recur()")); err != nil {
		t.Fatal(err)
	}
	e = fails(t, s, "recur()", goblade.ErrLimit)
	if !strings.Contains(e.Error(), "work") {
		t.Fatal(e)
	}
}

func cancelled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestLargeLiteralAndRangeReservation(t *testing.T) {
	const n = 200_000
	// Build syntax outside the measurement window, as compilation does.
	item := &ast.Expr{Kind: ast.Literal, Value: "1", Span: span.Span{File: 1, End: 1}}
	args := make([]*ast.Expr, n)
	entries := make([]ast.Entry, n)
	for i := range args {
		args[i] = item
		entries[i] = ast.Entry{Key: item, Value: item, Computed: true}
	}
	for name, x := range map[string]*ast.Expr{
		"list":  {Kind: ast.List, Args: args, Span: item.Span},
		"map":   {Kind: ast.Map, Entries: entries, Span: item.Span},
		"range": parse(t, "range(1,90000)"),
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := 0; i < 4; i++ {
				b := budget.New(budget.Limits{MaxWork: 32})
				s := eval.NewScope(nil, eval.Options{Budget: b, Repanic: true})
				_, err := s.EvalWithRecover(x)
				if !errors.Is(err, goblade.ErrLimit) || !strings.Contains(err.Error(), "work") {
					t.Fatalf("got %v, want work limit", err)
				}
			}
			runtime.ReadMemStats(&after)
			if a := after.TotalAlloc - before.TotalAlloc; a >= 512<<10 {
				t.Fatalf("allocated %d bytes before rejecting", a)
			}
		})
	}
}

func TestCyclicAndUntrustedValues(t *testing.T) {
	m := map[string]any{}
	m["m"] = m
	a := []any{nil}
	a[0] = a
	var x any
	x = &x
	s := scope(map[string]any{
		"m": m, "a": a, "p": x, "notComparable": struct{ Dynamic any }{a},
		"host": goblade.TrustedHTML("<em>ok</em>"), "text": "<em>no</em>",
	})
	for _, src := range []string{"m == m", "a == a", "notComparable == notComparable", "json(m)", "js(a)", "json(p)", "p.Name"} {
		t.Run(src, func(t *testing.T) { fails(t, s, src, goblade.ErrRender) })
	}
	for _, src := range []string{"m", "a", "p"} {
		if _, err := s.Echo(parse(t, src), false); !errors.Is(err, goblade.ErrRender) {
			t.Fatalf("echo %s: %v", src, err)
		}
	}
	for _, tc := range []struct{ expr, out string }{
		{"host", "<em>ok</em>"}, {"text", "&lt;em&gt;no&lt;/em&gt;"},
		{"'<em>' + 'no</em>'", "&lt;em&gt;no&lt;/em&gt;"}, {"string(host)", "&lt;em&gt;ok&lt;/em&gt;"},
	} {
		out, err := s.Echo(parse(t, tc.expr), false)
		if out != tc.out || err != nil {
			t.Fatalf("%s: %s (%v)", tc.expr, out, err)
		}
	}
	if raw, err := s.Echo(parse(t, "text"), true); raw != "<em>no</em>" || err != nil {
		t.Fatalf("raw echo: %q, %v", raw, err)
	}
}

func TestRecoverBoundaryPreservesSpanAndDepth(t *testing.T) {
	secret := "do not format this payload"
	f := func(context.Context, *budget.Budget, []value.Value) (value.Value, error) { panic(secret) }
	opts := eval.Options{Budget: budget.New(budget.Limits{MaxDepth: 1}), Namespaces: map[string]eval.Namespace{"test": {"boom": f}}}
	s := eval.NewScope(nil, opts)
	e := fails(t, s, "1 + test.boom()", goblade.ErrRender)
	if e.Span.Start != 4 || e.Span.End != 15 || strings.Contains(e.Error(), secret) {
		t.Fatalf("unexpected recovered error: %+v at %+v", e, e.Span)
	}
	want(t, s, "(func() => 1)()", 1)
	if err := s.Exec(statements(t, "if true { test.boom() }")); !errors.Is(err, goblade.ErrRender) {
		t.Fatalf("statement panic: %v", err)
	}
	opts.Repanic, opts.Budget = true, nil
	s = eval.NewScope(nil, opts)
	ex := parse(t, "test.boom()")
	defer func() {
		if got := recover(); got != secret {
			t.Fatalf("repanic payload %v", got)
		}
	}()
	_, _ = s.EvalWithRecover(ex)
}

func TestIndependentRendersShareReadOnlyRegistrationsAndAST(t *testing.T) {
	ex := parse(t, "test.double(user.Name) + ':' + string(f())")
	code := statements(t, "n := 0; f := func() { n++; return n }")
	data := map[string]any{"user": &example{Name: "Jane Van Placeholder"}}
	ns := map[string]eval.Namespace{"test": {"double": func(_ context.Context, b *budget.Budget, a []value.Value) (value.Value, error) {
		return value.Add(a[0], a[0], b)
	}}}
	for i := 0; i < 24; i++ {
		t.Run("render", func(t *testing.T) {
			t.Parallel()
			s := eval.NewScope(data, eval.Options{Namespaces: ns, Repanic: true})
			if err := s.Exec(code); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"Jane Van PlaceholderJane Van Placeholder:1", "Jane Van PlaceholderJane Van Placeholder:2"} {
				out, err := s.EvalWithRecover(ex)
				if out.Unwrap() != want || err != nil {
					t.Fatalf("%q %v", out.Unwrap(), err)
				}
			}
		})
	}
}

func TestDeterministicIterationAndReadOnlyAliases(t *testing.T) {
	input := map[string]int{"b": 2, "c": 3, "a": 1}
	s := scope(map[string]any{"input": input})
	code := statements(t, `
out := ''
key := ''
item := 0
for key, item = range input {
	switch item {
	case 2: continue
	default: out += key
	}
}
alias := input
`)
	if err := s.Exec(code); err != nil {
		t.Fatal(err)
	}
	want(t, s, "out", "ac")
	want(t, s, "key", "c")
	want(t, s, "item", 3)
	if err := s.Exec(statements(t, "alias['a']++")); !errors.Is(err, goblade.ErrType) || input["a"] != 1 {
		t.Fatalf("alias write not rejected: %v, %v", err, input)
	}
}

func FuzzEvaluator(f *testing.F) {
	for _, src := range []string{"1+2*3", "10/0", "1.foo", "json([1,2])", "x?.x ?? 0", "func() { return }()", "[0][9]", "1e9999*1e9999", "range(0,'2.5')"} {
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 4096 {
			t.Skip()
		}
		x, diags := expr.Parse(src, span.Span{File: 1, End: len(src)}, 64)
		if len(diags) != 0 {
			return
		}
		s := eval.NewScope(nil, eval.Options{Repanic: true, Budget: budget.New(budget.Limits{MaxWork: 1024, MaxDepth: 8})})
		_, _ = s.EvalWithRecover(x)
	})
}

func TestSharedIterationAndOutputAccounting(t *testing.T) {
	t.Run("range snapshot and body", func(t *testing.T) {
		b := budget.New(budget.Limits{MaxIterations: 5})
		s := eval.NewScope(nil, eval.Options{Budget: b, Repanic: true})
		err := s.Exec(statements(t, "visited := 0; for range [1,2,3] { visited++ }"))
		if !errors.Is(err, goblade.ErrLimit) {
			t.Fatalf("snapshot and body should share iterations: %v", err)
		}
		want(t, s, "visited", 2)
	})
	t.Run("escape intermediate", func(t *testing.T) {
		b := budget.New(budget.Limits{MaxOutputBytes: 4})
		s := eval.NewScope(nil, eval.Options{Budget: b, Repanic: true})
		if out, err := s.Echo(parse(t, "e('<')"), true); out != "&lt;" || err != nil {
			t.Fatalf("escaped intermediate was not reserved once: %q, %v", out, err)
		}
		if _, err := s.Echo(parse(t, "'x'"), true); !errors.Is(err, goblade.ErrLimit) {
			t.Fatalf("subsequent echo: %v", err)
		}
	})
}
