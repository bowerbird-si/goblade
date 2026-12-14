//go:build !goblade_no_format

package goblade_test

import (
	"fmt"
	"time"

	"github.com/bowerbird-si/goblade"
)

func ExampleWithClock() {
	engine := goblade.New(goblade.WithClock(func() time.Time {
		return time.Date(2026, time.December, 14, 9, 0, 0, 0, time.UTC)
	}))
	out, err := engine.RenderString(`{{ carbon.format(carbon.now(), 'Y-m-d') }}`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: 2026-12-14
}
