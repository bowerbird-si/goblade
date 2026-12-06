package goblade_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
)

func TestStackInlineValuesEscapeUntrustedText(t *testing.T) {
	e := goblade.New()
	for name, source := range map[string]string{
		"fallback": `@stack('s', input)`,
		"push":     `@push('s', input)@stack('s')`,
		"prepend":  `@prepend('s', input)@stack('s')`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				input any
				want  string
			}{
				{"<script>alert(1)</script>", "&lt;script&gt;alert(1)&lt;/script&gt;"},
				{goblade.TrustedHTML("<b>ok</b>"), "<b>ok</b>"},
			} {
				got, err := e.RenderString(source, map[string]any{"input": tc.input})
				if err != nil || got != tc.want {
					t.Fatalf("render = %q, %v; want %q", got, err, tc.want)
				}
			}
		})
	}
}

func TestEmptyStackReplaySpendsWork(t *testing.T) {
	const source = `@foreach(i in rows)@push('s','')@prepend('s','')@endforeach()@foreach(i in passes)@stack('s', 'absent')@endforeach`
	render := func(work, passes int) (string, error) {
		return goblade.New(goblade.MaxWork(work)).RenderString(source, map[string]any{
			"rows": make([]int, 100), "passes": make([]int, passes),
		})
	}
	for _, tc := range []struct{ work, passes int }{{12000, 1}, {100000, 200}} {
		if got, err := render(tc.work, tc.passes); err != nil || got != "" {
			t.Fatalf("render with %d work and %d passes = %q, %v", tc.work, tc.passes, got, err)
		}
	}
	got, err := render(12000, 200)
	if got != "" || !errors.Is(err, goblade.ErrLimit) || !strings.Contains(err.Error(), "work limit") {
		t.Fatalf("repeated empty stack replay = %q, %v; want work limit", got, err)
	}
}

func TestNestedFragmentsReserveRetainedBytes(t *testing.T) {
	payload := strings.Repeat("x", 32<<10)
	data := map[string]any{"payload": payload}
	single := `@fragment('one'){{ payload }}@endfragment`
	e := goblade.New(goblade.MaxOutputBytes(len(payload)))
	if got, err := e.RenderString(single, data, goblade.WithFragment("one")); err != nil || got != payload {
		t.Fatalf("single capture at output limit = %d bytes, %v", len(got), err)
	}
	var open strings.Builder
	const depth = 16
	for i := range depth {
		fmt.Fprintf(&open, "@fragment('f%d')", i)
	}
	src := open.String() + "{{ payload }}" + strings.Repeat("@endfragment()", depth)
	e = goblade.New(goblade.MaxOutputBytes(2 * len(payload)))
	got, err := e.RenderString(src, data)
	if got != "" || !errors.Is(err, goblade.ErrLimit) || !strings.Contains(err.Error(), "retained capture bytes") {
		t.Fatalf("nested captures = %d bytes, %v; want retained bytes limit", len(got), err)
	}
}

func TestFinalCustomConditionCancellationDoesNotPublish(t *testing.T) {
	for _, writer := range []bool{false, true} {
		t.Run(fmt.Sprint(writer), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			called := false
			e := goblade.New(
				goblade.WithLoader(goblade.MemoryLoader(map[string]string{"page": "<p>prefix</p>@customIf()hidden @endcustomIf"})),
				goblade.WithCondition("customIf", func(*goblade.DirectiveContext) (bool, error) {
					called = true
					cancel()
					return false, nil
				}),
			)
			var out string
			var err error
			if writer {
				var buf bytes.Buffer
				err = e.RenderTo(&buf, "page", nil, goblade.WithContext(ctx))
				out = buf.String()
			} else {
				out, err = e.Render("page", nil, goblade.WithContext(ctx))
			}
			if !called || out != "" || !errors.Is(err, context.Canceled) {
				t.Fatalf("condition called = %t, render = %q, %v; want cancellation and no output", called, out, err)
			}
		})
	}
}

func TestConditionalIncludeRequiresConditionAndView(t *testing.T) {
	for _, name := range []string{"includeWhen", "includeUnless"} {
		for _, args := range []string{"", "()", "(true)", "(true,'page',{},0)"} {
			t.Run(name+args, func(t *testing.T) {
				_, err := goblade.New().RenderString("p\n  @"+name+args, nil)
				var diag *goblade.Error
				if !errors.Is(err, goblade.ErrSyntax) || !errors.As(err, &diag) || diag.Line != 2 || diag.Col != 3 {
					t.Fatalf("got %#v; want syntax error at opener (2:3)", err)
				}
			})
		}
	}
}

func TestPrecompilerRunsForLoadedAndInlineSource(t *testing.T) {
	e := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{"parent": "@include('child')", "child": "PLACEHOLDER"})),
		goblade.WithPrecompiler(func(s goblade.Source) (string, error) {
			return strings.ReplaceAll(s.Text, "PLACEHOLDER", "{{ name }}"), nil
		}),
	)
	data := map[string]any{"name": "<Ada>"}
	for i := 0; i < 2; i++ {
		if got, err := e.Render("parent", data); err != nil || got != "&lt;Ada&gt;" {
			t.Fatalf("loaded render = %q, %v", got, err)
		}
	}
	if got, err := e.RenderString("PLACEHOLDER", data); err != nil || got != "&lt;Ada&gt;" {
		t.Fatalf("inline render = %q, %v", got, err)
	}
}

func TestPrecompilerRespectsSourceLimits(t *testing.T) {
	calls := 0
	e := goblade.New(goblade.MaxSourceBytes(16), goblade.WithPrecompiler(func(s goblade.Source) (string, error) {
		calls++
		return strings.Repeat(s.Text, 17), nil
	}))
	for i, src := range []string{strings.Repeat("a", 17), "a"} {
		if got, err := e.RenderString(src, nil); got != "" || !errors.Is(err, goblade.ErrLimit) || calls != i {
			t.Fatalf("render = %q, %v, %d hook calls; want limit and %d calls", got, err, calls, i)
		}
	}
}

func TestDirectiveEntriesPreserveLiteralOrder(t *testing.T) {
	var saved *goblade.DirectiveContext
	e := goblade.New(goblade.WithDirectiveFunc("ordered", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
		saved = ctx
		entries, err := ctx.Entries(0)
		if err != nil {
			return goblade.HTML{}, err
		}
		want := []goblade.OrderedEntry{{Key: "z", Value: "last"}, {Key: "a", Value: "first"}}
		if !reflect.DeepEqual(entries, want) {
			return goblade.HTML{}, fmt.Errorf("entries = %#v; want %#v", entries, want)
		}
		return goblade.TrustedHTML("ok"), nil
	}))
	if got, err := e.RenderString(`@ordered({z:'last',a:'first'})`, nil); err != nil || got != "ok" {
		t.Fatalf("ordered literal render = %q, %v", got, err)
	}
	if _, err := saved.Entries(0); err == nil {
		t.Fatal("Entries succeeded after the callback expired")
	}
	if _, err := e.RenderString(`@ordered('not an ordered value')`, nil); !errors.Is(err, goblade.ErrType) {
		t.Fatalf("unordered value error = %v; want type error", err)
	}
}

func TestAttributeBagIterationAndJSON(t *testing.T) {
	const src = `@foreach(k, v in attributes){{ k }}={{ v }};@endforeach()@json(attributes)`
	views := goblade.MemoryLoader(map[string]string{
		"page": `<x-panel id="first" class="existing"/>`, "components.panel": src,
	})
	e := goblade.New(goblade.WithLoader(views))
	want := `id=first;class=existing;{"id":"first","class":"existing"}`
	if got, err := e.Render("page", nil); err != nil || got != want {
		t.Fatalf("attribute iteration and JSON = %q, %v; want %q", got, err, want)
	}
	e = goblade.New(goblade.WithLoader(views), goblade.MaxIterations(1))
	if _, err := e.Render("page", nil); !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("attribute iteration budget = %v; want limit error", err)
	}
}
