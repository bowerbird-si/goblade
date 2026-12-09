package goblade

import (
	"context"
	"slices"
	"time"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/span"
	"github.com/bowerbird-si/goblade/translate"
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
		MaxDepth: l.maxDepth, MaxDataDepth: l.maxDataDepth, MaxWork: l.maxWork, UnlimitedWork: l.unlimitedWork,
	})
	if err := b.CheckContext(ctx); err != nil {
		return preparedRender{}, err
	}
	var bindings map[string]any
	if len(data) != 0 {
		bindings, err = snapshotData(b, data)
		if err != nil {
			return preparedRender{}, failure("", nil, span.Span{}, err)
		}
	}
	if err := b.ChargeWork(len(rc.shared)); err != nil {
		return preparedRender{}, failure("", nil, span.Span{}, err)
	}
	clock := c.clock
	if clock == nil {
		clock = time.Now
	}
	tr := c.translator
	if tr == nil {
		tr = defaultTranslator
	}
	locale := rc.locale
	if locale == "" || locale == "0" {
		locale = translate.LocaleFromContext(ctx)
	}
	if locale == "" || locale == "0" {
		locale = c.locale
	}
	tx := budget.WithRenderBudget(ctx, b)
	lookup := func(key string, count any, pairs []translate.Replacement, explicit string, choice bool) (string, error) {
		at := explicit
		if at == "" || at == "0" {
			at = locale
		}
		// Isolate the render's block replacement state from a host adapter.
		pairs = slices.Clone(pairs)
		if choice {
			return tr.Choice(tx, key, count, pairs, at)
		}
		return tr.Get(tx, key, pairs, at)
	}
	type orderedValueTranslator interface {
		GetOrderedValue(ctx context.Context, key string, replace []translate.Replacement, locale string) (any, error)
	}
	type valueTranslator interface {
		GetValue(ctx context.Context, key string, replace []translate.Replacement, locale string) (any, error)
	}
	lookupValue := func(key string, pairs []translate.Replacement, explicit string) (any, error) {
		at := explicit
		if at == "" || at == "0" {
			at = locale
		}
		pairs = slices.Clone(pairs)
		if ov, ok := tr.(orderedValueTranslator); ok {
			return ov.GetOrderedValue(tx, key, pairs, at)
		}
		if vt, ok := tr.(valueTranslator); ok {
			return vt.GetValue(tx, key, pairs, at)
		}
		return tr.Get(tx, key, pairs, at)
	}
	s := eval.NewScope(c.shared, eval.Options{
		Context: ctx, Budget: b, StrictMissingKeys: rc.strictMissingKeys,
		Translate: lookup, TranslateValue: lookupValue, Clock: clock(), BuiltinNamespaces: true, Repanic: rc.repanic, WithoutDoubleEncoding: c.withoutDoubleEncoding,
	})
	if len(rc.shared) != 0 {
		s = s.Overlay(rc.shared)
	}
	if rc.localeShare != "" {
		s = s.Overlay(map[string]any{rc.localeShare: locale})
	}
	scope := s
	if len(bindings) != 0 {
		scope = s.Overlay(bindings)
	}
	return preparedRender{budget: b, scope: scope, globals: s}, nil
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
