package bladetransform

import "strings"

// Edit replaces a half-open range of source bytes.
type Edit struct {
	Start, End int
	Text       string
}

// Apply applies sorted, disjoint edits to source.
func Apply(source string, edits []Edit) string {
	if len(edits) == 0 {
		return source
	}
	var out strings.Builder
	end := 0
	for _, e := range edits {
		out.WriteString(source[end:e.Start])
		out.WriteString(e.Text)
		end = e.End
	}
	out.WriteString(source[end:])
	return out.String()
}
