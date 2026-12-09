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

type Frame struct {
	Scope         *eval.Scope
	Output        *Output
	Loop          eval.LoopRef
	PreserveSlots bool
}

type Machine struct {
	Repanic   bool
	Budget    *budget.Budget
	Dispatch  func(*ir.Op, Frame) error
	Test      func(*ir.Op, Frame) (bool, error)
	Locate    func(span.Span, error) error
	Complete  func(*Output) bool
	Generated func([]ir.Op, Frame) (bool, error)
}

func (m Machine) Run(ops []ir.Op, f Frame) error {
	if m.Generated != nil && len(ops) != 0 {
		if handled, err := m.Generated(ops, f); handled {
			return err
		}
	}
	for i := range ops {
		if m.Complete(f.Output) {
			return nil
		}
		if err := m.RunOp(&ops[i], f); err != nil {
			return err
		}
	}
	return nil
}

// RunOp executes one pre-parsed operation without re-entering the block dispatcher.
func (m Machine) RunOp(op *ir.Op, f Frame) error {
	err := m.Budget.CheckCancellation()
	if err == nil {
		err = m.Budget.ChargeWork(1)
	}
	if err == nil {
		err = m.guardedStep(op, f)
	}
	if err != nil && !IsTransfer(err) {
		return m.Locate(op.Open, err)
	}
	return err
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
		if op.Synthetic && f.PreserveSlots {
			return nil
		}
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
	s := f.Scope
	parent := s.EnclosingLoop(f.Loop, isLoop)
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
	return m.iterateEntries(op, f, iterable, parent, bindings, init, nil, nil)
}

// Foreach dispatches the same iteration semantics with preselected generated
// entry points for the iteration and empty bodies.
func (m Machine) Foreach(op *ir.Op, f Frame, body, empty func(Frame) error) error {
	parent := f.Scope.EnclosingLoop(f.Loop, isLoop)
	iterable, err := f.Scope.EvalWithRecover(op.Args[0])
	if err != nil {
		return err
	}
	return m.iterateEntries(op, f, iterable, parent, op.Bindings, nil, body, empty)
}

func (m Machine) iterateEntries(op *ir.Op, f Frame, iterable value.Value, parent eval.LoopRef, bindings []string, init *ast.Stmt, body, empty func(Frame) error) error {
	s := f.Scope
	entries, err := value.Iter(iterable, m.Budget)
	if err != nil {
		return err
	}
	if len(entries) == 0 && len(op.Branches) != 0 {
		f.Scope = s.Child()
		if empty != nil {
			return empty(f)
		}
		return m.Run(op.Branches[0].Body, f)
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
			f.Loop = f.Scope.EnterLoop(i, len(entries), parent, makeLoop)
			if len(bindings) == 2 {
				f.Scope.Bind(bindings[0], entry.Key)
			}
			f.Scope.Bind(bindings[len(bindings)-1], entry.Value)
		} else if init != nil {
			if err := f.Scope.BindRange(init, entry); err != nil {
				return err
			}
		}
		var result error
		if body != nil {
			result = body(f)
		} else {
			result = m.Run(op.Body, f)
		}
		stop, err := cross(result)
		if err != nil {
			return err
		}
		if stop || m.Complete(f.Output) {
			break
		}
	}
	return nil
}
