package goblade_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/lexer"
)

type mutatingUser struct {
	Name  string
	Calls int
}

func (u *mutatingUser) LabelAndBump() string {
	u.Calls++
	u.Name = "MUTATED"
	return u.Name
}

type hugeValueTranslator struct {
	items []any
}

func (h hugeValueTranslator) Get(_ context.Context, key string, _ []goblade.Replacement, _ string) (string, error) {
	return key, nil
}

func (h hugeValueTranslator) Choice(_ context.Context, key string, _ any, _ []goblade.Replacement, _ string) (string, error) {
	return key, nil
}

func (h hugeValueTranslator) GetValue(_ context.Context, _ string, _ []goblade.Replacement, _ string) (any, error) {
	return h.items, nil
}

func TestReviewHardeningRegressions(t *testing.T) {
	t.Parallel()

	t.Run("lexer_linear_time_unclosed_quotes", func(t *testing.T) {
		start := time.Now()
		for _, src := range []string{
			"@code " + strings.Repeat(`\"`, 100_000) + "{{----}}",
			"<?php " + strings.Repeat(`\"`, 100_000),
			strings.Repeat(`<x-a "`, 40_000),
		} {
			stripped, _, _ := lexer.StripComments(1, src, lexer.TemplateMode, 4<<20)
			_ = lexer.Lex(1, stripped, nil, lexer.TemplateMode, 4<<20)
		}
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Fatalf("lexer took too long on unclosed quotes: %v", elapsed)
		}
	})

	t.Run("section_append_bounded_single_render", func(t *testing.T) {
		e := goblade.New(goblade.MaxOutputBytes(4096))
		src := `@for(i := 0; i < 100; i++)@section('s'){{ chunk }}@append @endfor`
		_, err := e.RenderString(src, map[string]any{"chunk": strings.Repeat("a", 200)})
		if !errors.Is(err, goblade.ErrLimit) {
			t.Fatalf("expected ErrLimit on repeated @append, got %v", err)
		}
	})

	t.Run("shared_sections_bounded_and_concurrent", func(t *testing.T) {
		views := goblade.MemoryLoader(map[string]string{
			"append": `@section('s'){{ chunk }}@append`,
		})
		e := goblade.New(goblade.WithLoader(views), goblade.MaxOutputBytes(1024))
		state := goblade.NewRenderState(goblade.WithSharedSections())
		chunk := strings.Repeat("x", 300)
		var hitLimit bool
		for range 10 {
			_, err := e.Render("append", map[string]any{"chunk": chunk}, goblade.WithRenderState(state))
			if errors.Is(err, goblade.ErrLimit) {
				hitLimit = true
				break
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		}
		if !hitLimit {
			t.Fatal("expected shared sections to hit ErrLimit across renders")
		}

		// Concurrent appends on shared state must remain race-free and lose no updates.
		state2 := goblade.NewRenderState(goblade.WithSharedSections())
		e2 := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
			"inc":  `@section('log'){{ 'A' }}@append`,
			"show": `@yield('log')`,
		})))
		var wg sync.WaitGroup
		for range 16 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := e2.Render("inc", nil, goblade.WithRenderState(state2)); err != nil {
					t.Errorf("concurrent append error: %v", err)
				}
			}()
		}
		wg.Wait()
		got, err := e2.Render("show", nil, goblade.WithRenderState(state2))
		if err != nil {
			t.Fatal(err)
		}
		if got != strings.Repeat("A", 16) {
			t.Fatalf("lost concurrent shared section update: got len=%d (%q)", len(got), got)
		}
	})

	t.Run("pointer_receiver_does_not_mutate_host_slice", func(t *testing.T) {
		users := []mutatingUser{{Name: "Alice", Calls: 0}, {Name: "Bob", Calls: 0}}
		e := goblade.New()
		got, err := e.RenderString(`@foreach(u in users){{ u.LabelAndBump() }};@endforeach`, map[string]any{"users": users})
		if err != nil {
			t.Fatal(err)
		}
		if got != "MUTATED;MUTATED;" {
			t.Fatalf("got %q, want MUTATED;MUTATED;", got)
		}
		if users[0].Name != "Alice" || users[0].Calls != 0 || users[1].Name != "Bob" || users[1].Calls != 0 {
			t.Fatalf("host slice was mutated: %+v", users)
		}
	})

	t.Run("duplicate_key_object_literal_charged", func(t *testing.T) {
		e := goblade.New(goblade.MaxExpansion(50))
		entries := strings.TrimSuffix(strings.Repeat(`'a': 1,`, 20), ",")
		src := `@for(i := 0; i < 10; i++)@let(m := {` + entries + `})@endfor`
		_, err := e.RenderString(src, nil)
		if !errors.Is(err, goblade.ErrLimit) {
			t.Fatalf("expected ErrLimit on duplicate-key object literal loop, got %v", err)
		}
	})

	t.Run("custom_value_translator_budgeted", func(t *testing.T) {
		items := make([]any, 100)
		for i := range items {
			items[i] = "item"
		}
		e := goblade.New(
			goblade.WithTranslator(hugeValueTranslator{items: items}),
			goblade.MaxExpansion(20),
		)
		_, err := e.RenderString(`@foreach(v in trans('big')){{ v }}@endforeach`, nil)
		if !errors.Is(err, goblade.ErrLimit) {
			t.Fatalf("expected ErrLimit on huge custom ValueTranslator result, got %v", err)
		}
	})

	t.Run("echo_source_transform_intermediate_limit", func(t *testing.T) {
		e := goblade.New(
			goblade.MaxSourceBytes(128),
			goblade.WithEchoSourceTransform(func(expr string) (string, error) {
				return "'" + strings.Repeat("a", 500) + "'", nil
			}),
			goblade.WithEchoSourceTransform(func(expr string) (string, error) {
				return "'small'", nil
			}),
		)
		_, err := e.RenderString(`{{ x }}`, nil)
		if !errors.Is(err, goblade.ErrLimit) {
			t.Fatalf("expected ErrLimit on intermediate echo transform expansion, got %v", err)
		}
	})

	t.Run("inline_markdown_blocks_unsafe_links_and_supports_policy", func(t *testing.T) {
		if !formatBridgeEnabled {
			t.Skip("requires default formatting namespaces")
		}
		e := goblade.New()
		got, err := e.RenderString(`{!! str.inlineMarkdown('[click](javascript:alert(1))') !!}|{!! str.inlineMarkdown('<b>x</b>', 'escape') !!}`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "javascript:") || strings.Contains(got, "<b>") {
			t.Fatalf("unsafe inlineMarkdown output: %q", got)
		}
		if !strings.Contains(got, "&lt;b&gt;x&lt;/b&gt;") {
			t.Fatalf("expected escaped HTML policy in inlineMarkdown, got %q", got)
		}
	})
}
