package render

import (
	"errors"
	"reflect"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/span"
	"github.com/bowerbird-si/goblade/internal/value"
)

type transfer struct {
	depth int
	next  bool
}

func (t transfer) Error() string { return "template control transfer" }

func IsTransfer(err error) bool { _, ok := err.(transfer); return ok }

func cross(err error) (stop bool, rest error) {
	t, ok := err.(transfer)
	if !ok {
		return false, err
	}
	if t.depth > 1 {
		t.depth--
		return false, t
	}
	return !t.next, nil
}

type Loop struct {
	Index, Iteration, Remaining, Count, Depth int
	First, Last, Even, Odd                    bool
	Parent                                    *Loop
}

type Frame struct {
	Scope  *eval.Scope
	Output *Output
	Loop   *Loop
}

type Machine struct {
	Repanic  bool
	Budget   *budget.Budget
	Dispatch func(*ir.Op, Frame) error
	Test     func(*ir.Op, Frame) (bool, error)
	Locate   func(span.Span, error) error
	Complete func(*Output) bool
}

func (m Machine) Run(ops []ir.Op, f Frame) error {
	for i := range ops {
		if m.Complete(f.Output) {
			return nil
		}
		op := &ops[i]
		err := m.Budget.CheckCancellation()
		if err == nil {
			err = m.Budget.ChargeWork(1)
		}
		if err == nil {
			err = m.guardedStep(op, f)
		}
		if err != nil {
			if IsTransfer(err) {
				return err
			}
			return m.Locate(op.Open, err)
		}
	}
	return nil
}

func (m Machine) guardedStep(op *ir.Op, f Frame) (err error) {
	defer func() {
		if p := recover(); p != nil {
			if m.Repanic {
				panic(p)
			}
			err = errors.New("render callback panicked")
		}
	}()
	return m.step(op, f)
}

func (m Machine) step(op *ir.Op, f Frame) error {
	s := f.Scope
	switch op.Kind {
	case ir.Text:
		return f.Output.WriteText(op.Text)
	case ir.Echo:
		var text string
		var err error
		if op.Name == "triple" {
			text, err = s.EchoTriple(op.Args[0])
		} else {
			text, err = s.Echo(op.Args[0], op.Name == "raw")
		}
		if err != nil {
			return err
		}
		return f.Output.WriteCharged(text)
	case ir.Code:
		return s.Exec(op.Steps)
	case ir.Conditional:
		ok, err := m.Test(op, f)
		if err != nil {
			return err
		}
		f.Scope = s.Child()
		if ok {
			return m.Run(op.Body, f)
		}
		for _, branch := range op.Branches {
			if branch.Name == "else" {
				return m.Run(branch.Body, f)
			}
			var ok bool
			var err error
			if branch.Name == "elseif" {
				ok, err = s.Test(branch.Args[0])
			} else {
				alternative := *op
				alternative.Name, alternative.Args, alternative.Open = branch.Name, branch.Args, branch.Span
				ok, err = m.Test(&alternative, f)
			}
			if err != nil {
				return err
			}
			if ok {
				return m.Run(branch.Body, f)
			}
		}
		return nil
	case ir.Switch:
		x, err := s.EvalWithRecover(op.Args[0])
		if err != nil {
			return err
		}
		match, fallback := -1, -1
		for i, a := range op.Branches {
			if a.Name == "default" {
				fallback = i
				continue
			}
			for _, operand := range a.Args {
				ok, err := s.Matches(x, operand)
				if err != nil {
					return err
				}
				if ok {
					match = i
					break
				}
			}
			if match >= 0 {
				break
			}
		}
		if match < 0 {
			match = fallback
		}
		if match < 0 {
			return nil
		}
		f.Scope = s.Child()
		for _, a := range op.Branches[match:] {
			err := m.Run(a.Body, f)
			if IsTransfer(err) {
				_, rest := cross(err)
				return rest
			}
			if err != nil {
				return err
			}
			if m.Complete(f.Output) {
				break
			}
		}
		return nil
	case ir.Transfer:
		if len(op.Args) != 0 && op.TransferDepth == 0 {
			ok, err := s.Test(op.Args[0])
			if err != nil || !ok {
				return err
			}
		}
		return transfer{depth: max(1, op.TransferDepth), next: op.Name == "continue"}
	case ir.Loop:
		return m.loop(op, f)
	default:
		return m.Dispatch(op, f)
	}
}

func (m Machine) loop(op *ir.Op, f Frame) error {
	s := f.Scope
	if op.Name == "foreach" || op.Name == "forelse" || op.Name == "for" && op.Steps[0].Op == "range" {
		return m.iterate(op, f)
	}
	var test = op.Args
	var forHeader = op.Name == "for"
	if forHeader {
		s = s.Child()
		q := op.Steps[0]
		test = nil
		if q.Test != nil {
			test = append(test, q.Test)
		}
		if q.Init != nil {
			if err := s.Exec([]*ast.Stmt{q.Init}); err != nil {
				return err
			}
		}
	}
	for !m.Complete(f.Output) {
		if err := m.Budget.CheckCancellation(); err != nil {
			return err
		}
		if len(test) != 0 {
			ok, err := s.Test(test[0])
			if err != nil || !ok {
				return err
			}
		}
		if err := m.Budget.ChargeIteration(); err != nil {
			return err
		}
		if err := m.Budget.ChargeWork(1); err != nil {
			return err
		}
		f.Scope = s.Child()
		stop, err := cross(m.Run(op.Body, f))
		if err != nil {
			return err
		}
		if stop {
			break
		}
		if m.Complete(f.Output) {
			break
		}
		if forHeader {
			s, err = s.NextIteration()
			if err != nil {
				return err
			}
			if post := op.Steps[0].Post; post != nil {
				if err := s.Exec([]*ast.Stmt{post}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (m Machine) iterate(op *ir.Op, f Frame) error {
	s, parent := f.Scope, f.Loop
	if x, ok := s.Lookup("loop"); ok {
		if p, ok := x.Unwrap().(*Loop); ok {
			parent = p
		}
	}
	bindings, args := op.Bindings, op.Args
	var init *ast.Stmt
	if op.Name == "for" {
		q := op.Steps[0]
		args, init = q.Right, q.Init
		if init != nil {
			args = init.Right
		}
	}
	iterable, err := s.EvalWithRecover(args[0])
	if err != nil {
		return err
	}
	if op.Name == "for" && iterable.Kind() == value.KindString {
		for i, r := range reflect.ValueOf(iterable.Unwrap()).String() {
			if err = m.Budget.CheckCancellation(); err != nil {
				return err
			}
			if err = m.Budget.ChargeIteration(); err != nil {
				return err
			}
			if err = m.Budget.ChargeWork(1); err != nil {
				return err
			}
			f.Scope = s.Child()
			if init != nil {
				if err = f.Scope.BindRange(init, value.Entry{Key: value.Wrap(i), Value: value.Wrap(r)}); err != nil {
					return err
				}
			}
			stop, err := cross(m.Run(op.Body, f))
			if err != nil {
				return err
			}
			if stop || m.Complete(f.Output) {
				break
			}
		}
		return nil
	}
	entries, err := value.Iter(iterable, m.Budget)
	if err != nil {
		return err
	}
	if len(entries) == 0 && len(op.Branches) != 0 {
		f.Scope = s.Child()
		return m.Run(op.Branches[0].Body, f)
	}
	depth := 1
	if parent != nil {
		depth = parent.Depth + 1
	}
	for i, entry := range entries {
		if err := m.Budget.CheckCancellation(); err != nil {
			return err
		}
		if err := m.Budget.ChargeWork(1); err != nil {
			return err
		}
		f.Scope = s.Child()
		if op.Name != "for" {
			f.Loop = &Loop{Index: i, Iteration: i + 1, Remaining: len(entries) - i - 1, Count: len(entries), Depth: depth,
				First: i == 0, Last: i == len(entries)-1, Even: i%2 == 1, Odd: i%2 == 0, Parent: parent}
			f.Scope.Bind("loop", value.Wrap(f.Loop))
			if len(bindings) == 2 {
				f.Scope.Bind(bindings[0], entry.Key)
			}
			f.Scope.Bind(bindings[len(bindings)-1], entry.Value)
		} else if init != nil {
			if err := f.Scope.BindRange(init, entry); err != nil {
				return err
			}
		}
		stop, err := cross(m.Run(op.Body, f))
		if err != nil {
			return err
		}
		if stop || m.Complete(f.Output) {
			break
		}
	}
	return nil
}
