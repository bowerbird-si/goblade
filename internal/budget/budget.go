// Package budget accounts for resources shared by one synchronous render.
package budget

import (
	"context"
	"fmt"
	"math"
)

// DefaultMaxWork is the default finite per-render aggregate work budget.
const DefaultMaxWork = 1 << 30

// Limits specifies render ceilings. Nonpositive limits use defaults unless
// UnlimitedWork is set for MaxWork.
type Limits struct {
	MaxOutputBytes, MaxIterations, MaxExpansion, MaxDepth, MaxDataDepth, MaxWork int
	UnlimitedWork                                                                bool
}

// DefaultLimits matches the public options' default configuration.
func DefaultLimits() Limits {
	return Limits{
		MaxOutputBytes: 8 << 20, MaxIterations: 100_000, MaxExpansion: 100_000,
		MaxDepth: 64, MaxDataDepth: 128, MaxWork: DefaultMaxWork,
	}
}

// Kind classifies a budget error.
type Kind uint8

const (
	KindLimit Kind = iota + 1
	KindCancelled
)

// Error describes the failed resource or cancellation.
type Error struct {
	Kind     Kind
	Resource string
	Cause    error
}

func (e *Error) Error() string {
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return fmt.Sprintf("%s limit exceeded", e.Resource)
}

func (e *Error) Unwrap() error { return e.Cause }

// Budget is render-local, not safe for concurrent use. Nil skips accounting
// except for data depth checks, which use the default.
type Budget struct {
	ctx                                                  context.Context
	limits                                               Limits
	output, retained, iterations, expansion, depth, work int
}

// New creates a budget with fresh counters.
func New(l Limits) *Budget {
	d := DefaultLimits()
	if l.MaxOutputBytes <= 0 {
		l.MaxOutputBytes = d.MaxOutputBytes
	}
	if l.MaxIterations <= 0 {
		l.MaxIterations = d.MaxIterations
	}
	if l.MaxExpansion <= 0 {
		l.MaxExpansion = d.MaxExpansion
	}
	if l.MaxDepth <= 0 {
		l.MaxDepth = d.MaxDepth
	}
	if l.MaxDataDepth <= 0 {
		l.MaxDataDepth = d.MaxDataDepth
	}
	if l.UnlimitedWork {
		l.MaxWork = 0
	} else if l.MaxWork <= 0 {
		l.MaxWork = d.MaxWork
	}
	return &Budget{limits: l}
}

func check(used, n, limit int, what string) error {
	if n < 0 || n > math.MaxInt-used || n > limit-used {
		return &Error{Kind: KindLimit, Resource: what}
	}
	return nil
}

func charge(used *int, n, limit int, what string) error {
	if err := check(*used, n, limit, what); err != nil {
		return err
	}
	*used += n
	return nil
}

// CheckOutput tests capacity without reserving it.
func (b *Budget) CheckOutput(n int) error {
	if b == nil {
		return nil
	}
	return check(b.output, n, b.limits.MaxOutputBytes, "output bytes")
}

// ChargeOutput reserves n bytes before producing them.
func (b *Budget) ChargeOutput(n int) error {
	if b == nil {
		return nil
	}
	return charge(&b.output, n, b.limits.MaxOutputBytes, "output bytes")
}

// ChargeRetainedOutput applies the output ceiling separately to saved capture
// copies. Appending a capture to its parent does not spend output bytes again.
func (b *Budget) ChargeRetainedOutput(n int) error {
	if b == nil {
		return nil
	}
	return charge(&b.retained, n, b.limits.MaxOutputBytes, "retained capture bytes")
}

// ChargeIteration counts one loop or collection iteration.
func (b *Budget) ChargeIteration() error {
	return b.ChargeIterations(1)
}

// ChargeIterations reserves a known batch of iterations before allocation.
func (b *Budget) ChargeIterations(n int) error {
	if b == nil {
		return nil
	}
	return charge(&b.iterations, n, b.limits.MaxIterations, "iterations")
}

// CheckExpansion tests construction capacity without reserving it.
func (b *Budget) CheckExpansion(n int) error {
	if b == nil {
		return nil
	}
	return check(b.expansion, n, b.limits.MaxExpansion, "expansion")
}

// ChargeExpansion counts an expansion before building it.
func (b *Budget) ChargeExpansion(n int) error {
	if b == nil {
		return nil
	}
	return charge(&b.expansion, n, b.limits.MaxExpansion, "expansion")
}

// PushDepth reserves a render frame without allocating a release closure.
// Pair every nil error return with a matching PopDepth call.
func (b *Budget) PushDepth() error {
	if b == nil {
		return nil
	}
	return charge(&b.depth, 1, b.limits.MaxDepth, "render depth")
}

// PopDepth releases one frame reserved by PushDepth.
func (b *Budget) PopDepth() {
	if b != nil && b.depth > 0 {
		b.depth--
	}
}

// EnterDepth reserves a render frame. Defer the returned release.
func (b *Budget) EnterDepth() (func(), error) {
	if b == nil {
		return noop, nil
	}
	if err := charge(&b.depth, 1, b.limits.MaxDepth, "render depth"); err != nil {
		return nil, err
	}
	done := false
	return func() {
		if !done {
			done = true
			b.depth--
		}
	}, nil
}

func noop() {}

// CheckDataDepth rejects traversals beyond the configured nesting.
func (b *Budget) CheckDataDepth(n int) error {
	maximum := DefaultLimits().MaxDataDepth
	if b != nil {
		maximum = b.limits.MaxDataDepth
	}
	return check(0, n, maximum, "data depth")
}

// DataDepth returns the configured maximum data nesting.
func (b *Budget) DataDepth() int {
	if b == nil {
		return DefaultLimits().MaxDataDepth
	}
	return b.limits.MaxDataDepth
}

// ChargeWork counts units when work metering is enabled (finite DefaultMaxWork by default).
func (b *Budget) ChargeWork(units int) error {
	if b == nil || b.limits.MaxWork <= 0 {
		return nil
	}
	return charge(&b.work, units, b.limits.MaxWork, "work")
}

// SetContext binds the render context for operations that only receive its budget.
func (b *Budget) SetContext(ctx context.Context) { b.ctx = ctx }

// CheckCancellation checks the context bound to this render.
func (b *Budget) CheckCancellation() error {
	if b == nil {
		return nil
	}
	return b.CheckContext(b.ctx)
}

// CheckContext checks cancellation without waiting.
func (b *Budget) CheckContext(ctx context.Context) error {
	if ctx != nil {
		select {
		case <-ctx.Done():
			return &Error{Kind: KindCancelled, Cause: ctx.Err()}
		default:
		}
	}
	return nil
}

// CheckSlots rejects an unrepresentable allocation size before make or Grow.
// footprint is a conservative byte estimate per slot for the requested buffer.
func CheckSlots(n, footprint int) error {
	if footprint <= 0 || n < 0 || n > math.MaxInt/footprint {
		return &Error{Kind: KindLimit, Resource: "allocation size"}
	}
	return nil
}

// RemainingOutput reports intermediate output headroom without spending it.
func (b *Budget) RemainingOutput() int {
	if b == nil {
		return math.MaxInt
	}
	return b.limits.MaxOutputBytes - b.output
}

// RemainingExpansion reports the number of entries still allowed.
func (b *Budget) RemainingExpansion() int {
	if b == nil {
		return math.MaxInt
	}
	return b.limits.MaxExpansion - b.expansion
}

// RemainingWork reports work headroom, or MaxInt when metering is off.
func (b *Budget) RemainingWork() int {
	if b == nil || b.limits.MaxWork <= 0 {
		return math.MaxInt
	}
	return b.limits.MaxWork - b.work
}

type contextKey struct{}

// WithRenderBudget makes the current render budget available to internal
// subsystems that are called through a public context-taking interface.
func WithRenderBudget(ctx context.Context, b *Budget) context.Context {
	return context.WithValue(ctx, contextKey{}, b)
}

// FromContext returns the shared render budget, or nil outside a render.
func FromContext(ctx context.Context) *Budget {
	if ctx == nil {
		return nil
	}
	b, _ := ctx.Value(contextKey{}).(*Budget)
	return b
}
