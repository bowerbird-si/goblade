package goblade_test

import (
	"fmt"

	"github.com/bowerbird-si/goblade"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	views := goblade.MemoryLoader(map[string]string{
		"welcome": "<p>Hello {{ name }}</p>",
	})
	engine := goblade.New(goblade.WithLoader(views))
	output, err := engine.Render("welcome", map[string]any{"name": "Jane & Sam"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <p>Hello Jane &amp; Sam</p>
}
