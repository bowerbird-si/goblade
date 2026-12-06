package goblade_test

import (
	"fmt"

	"github.com/bowerbird-si/goblade"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	fmt.Println(goblade.Version != "")
	// Output: true
}
