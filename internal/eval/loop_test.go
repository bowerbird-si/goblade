package eval

import "testing"

func TestLoopMetadataMaterializesOnlyOnLookup(t *testing.T) {
	type metadata struct {
		i, n   int
		parent *metadata
	}
	calls := 0
	factory := func(i, n int, p any) any {
		calls++
		parent, _ := p.(*metadata)
		return &metadata{i, n, parent}
	}
	isMeta := func(x any) bool { _, ok := x.(*metadata); return ok }
	root := NewScope(nil, Options{})
	first := root.Child()
	parent := first.EnterLoop(0, 2, LoopRef{}, factory)
	child := first.Child()
	child.EnterLoop(3, 4, child.EnclosingLoop(parent, isMeta), factory)
	if calls != 0 {
		t.Fatal("metadata allocated before lookup")
	}
	raw, ok := child.Lookup("loop")
	loop, valid := raw.Unwrap().(*metadata)
	if calls != 2 || !ok || !valid || loop.i != 3 || loop.n != 4 || loop.parent.i != 0 || loop.parent.n != 2 {
		t.Fatalf("unexpected metadata: %#v (factory calls %d)", loop, calls)
	}
	next := root.Child()
	next.EnterLoop(1, 2, LoopRef{}, factory)
	next.Unbind("loop")
	if _, ok := next.Lookup("loop"); ok || calls != 2 {
		t.Fatal("unset loop materialized metadata")
	}
}
