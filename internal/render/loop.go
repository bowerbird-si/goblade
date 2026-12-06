package render

// Loop describes foreach metadata when a template reads its loop binding.
type Loop struct {
	Index, Iteration, Remaining, Count, Depth int
	First, Last, Even, Odd                    bool
	Parent                                    *Loop
}

func isLoop(x any) bool {
	_, ok := x.(*Loop)
	return ok
}

func makeLoop(i, n int, x any) any {
	parent, _ := x.(*Loop)
	depth := 1
	if parent != nil {
		depth = parent.Depth + 1
	}
	return &Loop{Index: i, Iteration: i + 1, Remaining: n - i - 1, Count: n, Depth: depth,
		First: i == 0, Last: i == n-1, Even: i%2 == 1, Odd: i%2 == 0, Parent: parent}
}

// EnterLoop installs a lazy loop binding on the frame's new iteration scope.
func (f *Frame) EnterLoop(index, count int) {
	f.Loop = f.Scope.EnterLoop(index, count, f.Scope.EnclosingLoop(f.Loop, isLoop), makeLoop)
}
