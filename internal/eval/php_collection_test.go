//go:build !goblade_no_format

package eval_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
)

func TestPHPCollectionHandlesParity(t *testing.T) {
	t.Run("shared_across_include_aware_each", func(t *testing.T) {
		views := goblade.MemoryLoader(map[string]string{
			"inc_child":         `@code(bag[0]['x'] = 7){{ bag[0]['x'] }}`,
			"inc_page":          `@let(c := php.collect({x: 1}))@include('inc_child', {bag: [c]})|{{ c['x'] }}`,
			"components.outer":  `@props(['bag'])<x-middle />`,
			"components.middle": `<x-inner />`,
			"components.inner":  `@aware(['bag'])@code(bag[0]['x'] = 7){{ bag[0]['x'] }}`,
			"aware_page":        `@let(c := php.collect({x: 1}))<x-outer :bag="[c]" />|{{ c['x'] }}`,
			"each_child":        `@code(bag[0]['x'] = 7){{ bag[0]['x'] }}`,
			"each_page":         `@let(c := php.collect({x: 1}))@each('each_child', [[c]], 'bag')|{{ c['x'] }}`,
		})
		e := goblade.New(goblade.WithLoader(views))
		for _, view := range []string{"inc_page", "aware_page", "each_page"} {
			got, err := e.Render(view, nil)
			if err != nil || got != "7|7" {
				t.Fatalf("%s: got=%q err=%v, want 7|7", view, got, err)
			}
		}
	})

	t.Run("mutating_vs_pure_and_identity", func(t *testing.T) {
		e := goblade.New()
		src := `@code
c := php.collect({a: 1})
alias := c
same := c.put('b', 2)
pure := c.map(func(v) => v * 10)
copied := php.collect(c)
copied.push(99)
@endcode
` +
			`@bool(php.strict_eq(c, alias))|` +
			`@bool(php.strict_eq(c, same))|` +
			`@bool(php.strict_eq(c, copied))|` +
			`@bool(php.strict_eq(c, {a: 1, b: 2}))|` +
			`@bool(php.loose_eq(c, php.collect({b: 2, a: 1})))|` +
			`@bool(php.loose_eq(php.collection_empty(), true))|` +
			`@bool(php.loose_eq(php.collection_empty(), []))|` +
			`@bool(php.is_array(c))|` +
			`{{ php.echo(c) }}|{{ php.echo(pure) }}`
		got, err := e.RenderString(src, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := `true|true|false|false|true|true|false|false|{&quot;a&quot;:1,&quot;b&quot;:2}|{&quot;a&quot;:10,&quot;b&quot;:20}`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("all_preserves_inner_handles_toArray_detaches", func(t *testing.T) {
		e := goblade.New()
		src := `@code
inner := php.collect({x: 1})
a := php.collect([inner]).all()
a[0]['x'] = 5
@endcode{{ inner['x'] }}`
		got, err := e.RenderString(src, nil)
		if err != nil || got != "5" {
			t.Fatalf("all() write: got=%q err=%v", got, err)
		}

		// toArray() converts inner handles to plain arrays, so indirect write fails.
		detached := `@code
inner := php.collect({x: 1})
a := php.collect([inner]).toArray()
a[0]['x'] = 9
@endcode`
		if _, err := e.RenderString(detached, nil); err == nil {
			t.Fatal("expected error writing to plain array returned by toArray()")
		}
	})

	t.Run("indirect_modification_of_plain_array_fails", func(t *testing.T) {
		e := goblade.New()
		src := `@code
c := php.collect({sub: {k: 1}})
c['sub']['k'] = 9
@endcode`
		_, err := e.RenderString(src, nil)
		if err == nil || !strings.Contains(err.Error(), "indirect modification") {
			t.Fatalf("expected indirect modification error, got %v", err)
		}
	})

	t.Run("reentrant_closure_mutation_safe", func(t *testing.T) {
		e := goblade.New()
		src := `@code
c := php.collect([1, 2])
res := c.map(func(v) => (func() {
    c.put('extra', 9)
    return v + 1
})())
@endcode{{ php.echo(res) }}|{{ c['extra'] }}`
		got, err := e.RenderString(src, nil)
		if err != nil || got != `[2,3]|9` {
			t.Fatalf("reentrant map: got=%q err=%v", got, err)
		}
	})

	t.Run("self_cycle_bounded_without_panic", func(t *testing.T) {
		e := goblade.New(goblade.MaxDataDepth(8), goblade.MaxWork(50_000))
		for _, op := range []string{
			`{{ php.echo(c) }}`,
			`{{ php.json_encode(c) }}`,
			`@let(x := c.toArray())`,
			`@code
d := php.collect({})
d['self'] = d
@endcode
@bool(php.loose_eq(c, d))`,
		} {
			src := "@code\nc := php.collect({})\nc['self'] = c\n@endcode\n" + op
			_, err := e.RenderString(src, nil)
			if err == nil {
				t.Fatalf("expected error on cyclic handle for %s", op)
			}
			if !errors.Is(err, goblade.ErrRender) && !errors.Is(err, goblade.ErrType) && !errors.Is(err, goblade.ErrLimit) {
				t.Fatalf("unexpected error type for %s: %v", op, err)
			}
		}
	})

	t.Run("caller_go_slice_never_mutated", func(t *testing.T) {
		e := goblade.New()
		caller := []int{1, 2, 3}
		_, err := e.RenderString(`@code(xs[0] = 99)`, map[string]any{"xs": caller})
		if err == nil {
			t.Fatal("expected error writing to caller Go slice")
		}
		if caller[0] != 1 {
			t.Fatalf("caller slice mutated: %v", caller)
		}
	})
}
