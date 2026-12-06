package goblade

import "github.com/bowerbird-si/goblade/internal/render"

// Loop describes the current foreach iteration. For example, loop.First is
// true for the first item, and loop.Parent points to the enclosing foreach.
type Loop = render.Loop
