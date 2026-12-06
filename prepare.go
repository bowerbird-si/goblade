package goblade

import (
	"context"
	"maps"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
)

type preparedRender struct {
	budget *budget.Budget
	scope  *eval.Scope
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
	if err := budget.CheckSlots(len(data), 64); err != nil {
		return preparedRender{}, &Error{Kind: ErrLimit, Message: err.Error()}
	}
	if err := b.ChargeWork(len(data)); err != nil {
		return preparedRender{}, &Error{Kind: ErrLimit, Message: err.Error()}
	}
	s := eval.NewScope(maps.Clone(data), eval.Options{
		Context: ctx, Budget: b, StrictMissingKeys: rc.strictMissingKeys,
		Namespaces: eval.DefaultNamespaces(), Repanic: rc.repanic,
	})
	return preparedRender{budget: b, scope: s}, nil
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
