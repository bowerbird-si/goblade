package goblade

import (
	"context"
	"time"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/span"
)

type preparedRender struct {
	budget         *budget.Budget
	scope, globals *eval.Scope
}

// prepareRender creates the runtime shared by every rendering entry point.
// Only the top-level bindings are snapshotted. Host values stay read-only and
// applications must not concurrently mutate their reachable data.
func prepareRender(ctx context.Context, c config, rc renderConfig, data map[string]any) (_ preparedRender, err error) {
	defer recoverRender(&err, rc.repanic)
	l := c.limits
	b := budget.New(budget.Limits{
		MaxOutputBytes: l.maxOutputBytes, MaxIterations: l.maxIterations, MaxExpansion: l.maxExpansion,
		MaxDepth: l.maxDepth, MaxDataDepth: l.maxDataDepth, MaxWork: l.maxWork,
	})
	if err := b.CheckContext(ctx); err != nil {
		return preparedRender{}, err
	}
	bindings, err := snapshotData(b, data)
	if err != nil {
		return preparedRender{}, failure("", nil, span.Span{}, err)
	}
	if err := b.ChargeWork(len(rc.shared)); err != nil {
		return preparedRender{}, failure("", nil, span.Span{}, err)
	}
	clock := c.clock
	if clock == nil {
		clock = time.Now
	}
	s := eval.NewScope(c.shared, eval.Options{
		Context: ctx, Budget: b, StrictMissingKeys: rc.strictMissingKeys,
		Namespaces: eval.NamespacesAt(clock()), Repanic: rc.repanic, WithoutDoubleEncoding: c.withoutDoubleEncoding,
	})
	if len(rc.shared) != 0 {
		s = s.Overlay(rc.shared)
	}
	return preparedRender{budget: b, scope: s.Overlay(bindings), globals: s}, nil
}

// recoverRender is deferred directly at each public rendering boundary.
// Never expose panic payloads, which may contain secrets or user methods.
func recoverRender(err *error, strict bool) {
	if p := recover(); p != nil {
		if strict {
			panic(p)
		}
		*err = &Error{Kind: ErrRender, Message: "render panicked"}
	}
}
