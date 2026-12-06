package span

import "testing"

func TestResolve(t *testing.T) {
	var m SourceMap
	id := m.Add("test.blade.html", "one\r\n\té界\rsecond\n")
	for _, tc := range []struct {
		off, line, col int
		snippet        string
	}{
		{0, 1, 1, "one\n^"}, {5, 2, 1, "\té界\n^"}, {8, 2, 3, "\té界\n\t ^"},
		{12, 3, 1, "second\n^"}, {19, 4, 1, "\n^"},
	} {
		got := m.Resolve(Span{File: id, Start: tc.off, End: tc.off})
		if got.File != "test.blade.html" || got.Line != tc.line || got.Col != tc.col || got.Snippet != tc.snippet {
			t.Errorf("%d: %+v", tc.off, got)
		}
	}
}

func TestSpanSliceAndInvalidLocation(t *testing.T) {
	var m SourceMap
	id := m.Add("x", "éx")
	if got := (Span{File: id, Start: 0, End: 2}).Slice("éx"); got != "é" {
		t.Fatal(got)
	}
	if got := (Span{File: id, Start: -1, End: 2}).Slice("éx"); got != "" {
		t.Fatal(got)
	}
	if l := m.Resolve(Span{File: id, Start: 10}); l != (Location{}) {
		t.Fatal(l)
	}
	if l := m.Resolve(Span{File: 999}); l != (Location{}) {
		t.Fatal(l)
	}
}
