package goblade_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
)

func TestFiniteDefaultMaxWorkAndUnlimitedOptOut(t *testing.T) {
	if goblade.DefaultMaxWork != 1<<30 {
		t.Fatalf("DefaultMaxWork = %d, want %d", goblade.DefaultMaxWork, 1<<30)
	}

	// Default engine enforces finite DefaultMaxWork; charging DefaultMaxWork+1 via
	// a custom directive fails with ErrLimit.
	defEngine := goblade.New(goblade.WithDirectiveFunc("burn", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
		if err := ctx.ChargeWork(goblade.DefaultMaxWork); err != nil {
			return goblade.HTML{}, err
		}
		return goblade.TrustedHTML("ok"), nil
	}))
	if _, err := defEngine.RenderString("@burn", nil); !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("expected ErrLimit on default finite MaxWork, got %v", err)
	}

	// UnlimitedMaxWork() and MaxWork(0) explicitly disable work metering.
	for _, opt := range []goblade.Option{goblade.UnlimitedMaxWork(), goblade.MaxWork(0)} {
		e := goblade.New(opt, goblade.WithDirectiveFunc("burn", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
			if err := ctx.ChargeWork(goblade.DefaultMaxWork); err != nil {
				return goblade.HTML{}, err
			}
			return goblade.TrustedHTML("ok"), nil
		}))
		out, err := e.RenderString("@burn", nil)
		if err != nil || out != "ok" {
			t.Fatalf("unlimited opt-out failed: out=%q err=%v", out, err)
		}
	}

	// Explicit MaxWork(n) overrides UnlimitedMaxWork when applied later.
	e := goblade.New(goblade.UnlimitedMaxWork(), goblade.MaxWork(5))
	if _, err := e.RenderString("@for(i := 0; i < 20; i++){{ i }}@endfor", nil); !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("expected ErrLimit with explicit MaxWork(5), got %v", err)
	}
}

func TestPrefixComponentOptionsPreserveSlotsAndNewline(t *testing.T) {
	views := goblade.MemoryLoader(map[string]string{
		"components.inner": `<span>[{{ slot }}]</span>`,
	})
	e := goblade.New(
		goblade.WithLoader(views),
		goblade.WithComponentPrefixOptions("wire", func(ctx *goblade.ComponentContext) (goblade.HTML, error) {
			def, named, err := ctx.RenderSlots()
			if err != nil {
				return goblade.HTML{}, err
			}
			var parts []string
			parts = append(parts, fmt.Sprintf("default=%q", def.String()))
			names := make([]string, 0, len(named))
			for k := range named {
				names = append(names, k)
			}
			slices.Sort(names)
			for _, k := range names {
				parts = append(parts, fmt.Sprintf("%s=%q", k, fmt.Sprint(named[k])))
			}
			return goblade.TrustedHTML(strings.Join(parts, "|")), nil
		}, goblade.PreserveSlots(), goblade.PreserveClosingNewline()),
	)

	// Preserves untrimmed default body, authored kebab-case slot name, explicit
	// "slot" named slot separate from default body, nested stock component trimming,
	// and paired closing tag newline.
	src := "<wire:card>\n  body <x-inner> hi </x-inner> \n<x-slot:header-actions>  act  </x-slot><x-slot:slot>  explicit  </x-slot></wire:card>\nafter"
	out, err := e.RenderString(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `default="\n  body <span>[hi]</span> \n"|header-actions="  act  "|slot="  explicit  "` + "\nafter"
	if out != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out, want)
	}

	// Self-closing tag still follows normal Blade newline stripping.
	selfOut, err := e.RenderString("<wire:card />\nafter", nil)
	if err != nil {
		t.Fatal(err)
	}
	if selfOut != `default=""after` {
		t.Fatalf("self-closing got %q, want %q", selfOut, `default=""after`)
	}

	// CRLF closing newline preserved verbatim.
	crlfOut, err := e.RenderString("<wire:card>x</wire:card>\r\nafter", nil)
	if err != nil {
		t.Fatal(err)
	}
	if crlfOut != `default="x"`+"\r\nafter" {
		t.Fatalf("CRLF got %q", crlfOut)
	}
}

type openerInspectComponent struct {
	Summary string
}

func (c *openerInspectComponent) ShouldRender() bool { return true }
func (c *openerInspectComponent) Template() string   { return "{{ Summary }}" }
func (c *openerInspectComponent) Props() []string    { return []string{"consumed"} }
func (c *openerInspectComponent) Mount(ctx *goblade.ComponentContext) error {
	op := ctx.Opener()
	if op == nil {
		return errors.New("expected non-nil opener")
	}
	c.Summary = fmt.Sprintf("name=%s src=%s ns=%s self=%v dyn=%v",
		op.Name(), op.SourceName(), op.Namespace(), op.SelfClosing(), op.IsDynamic())
	return nil
}

func TestComponentOpenerAndForwardedKeys(t *testing.T) {
	var seenPrefixOpener *goblade.ComponentOpener
	var seenPrefixKeys goblade.ForwardedKeys
	e := goblade.New(
		goblade.WithComponent("box", func(ctx *goblade.ComponentContext) (goblade.Component, error) {
			return &openerInspectComponent{}, nil
		}),
		goblade.WithTagNamespace("ui", "widget"),
		goblade.WithComponentPrefix("widget", func(ctx *goblade.ComponentContext) (goblade.HTML, error) {
			seenPrefixOpener = ctx.Opener()
			seenPrefixKeys = ctx.ForwardedKeys()
			return goblade.TrustedHTML("[" + ctx.Name + ":" + strings.Join(seenPrefixKeys.Keys(), ",") + "]"), nil
		}),
	)

	// Class component invoked via <x-box />.
	out, err := e.RenderString(`<x-box />`, nil)
	if err != nil || out != "name=box src=box ns= self=true dyn=false" {
		t.Fatalf("x-box: out=%q err=%v", out, err)
	}

	// Class component invoked via <x-dynamic-component>.
	out, err = e.RenderString(`<x-dynamic-component component="box"></x-dynamic-component>`, nil)
	if err != nil || out != "name=box src=dynamic-component ns= self=false dyn=true" {
		t.Fatalf("dynamic box: out=%q err=%v", out, err)
	}

	// Prefix component invoked via aliased namespace <ui:counter> with spread AttributeBag.
	bag, err := goblade.NewAttributeBag(
		goblade.Attribute{Name: "data-id", Value: "42"},
		goblade.Attribute{Name: "class", Value: "from-bag"},
	)
	if err != nil {
		t.Fatal(err)
	}
	out, err = e.RenderString(`<ui:counter {{ bag }} class="override" title="explicit" />`, map[string]any{"bag": bag})
	if err != nil {
		t.Fatal(err)
	}
	if out != "[counter:data-id]" {
		t.Fatalf("ui:counter out=%q, want [counter:data-id]", out)
	}
	if seenPrefixOpener == nil {
		t.Fatal("expected non-nil prefix opener")
	}
	if seenPrefixOpener.Name() != "widget-counter" ||
		seenPrefixOpener.SourceName() != "counter" ||
		seenPrefixOpener.Namespace() != "ui" ||
		!seenPrefixOpener.SelfClosing() ||
		seenPrefixOpener.IsDynamic() {
		t.Fatalf("unexpected opener: %+v", *seenPrefixOpener)
	}
	if !seenPrefixKeys.Available() || !seenPrefixKeys.Contains("data-id") || seenPrefixKeys.Contains("class") || seenPrefixKeys.Contains("title") {
		t.Fatalf("unexpected forwarded keys: available=%v keys=%v", seenPrefixKeys.Available(), seenPrefixKeys.Keys())
	}

	// Dynamic invocation to prefix component with spread bag.
	out, err = e.RenderString(`<x-dynamic-component component="widget-counter" {{ bag }} />`, map[string]any{"bag": bag})
	if err != nil || out != "[counter:class,data-id]" {
		t.Fatalf("dynamic prefix: out=%q err=%v", out, err)
	}
	if !seenPrefixOpener.IsDynamic() || seenPrefixOpener.SourceName() != "dynamic-component" || seenPrefixOpener.Namespace() != "" {
		t.Fatalf("unexpected dynamic prefix opener: %+v", *seenPrefixOpener)
	}
}

func TestWithPrecompilerContextSeesFinalTagNamespaces(t *testing.T) {
	var observed map[string]string
	var wirePrefix string
	var wireOK bool
	var leaked bool
	e := goblade.New(
		// Registered BEFORE tag namespaces and prefixes; must still see finalized map.
		goblade.WithPrecompilerContext(func(src goblade.Source, ctx goblade.PrecompilerContext) (string, error) {
			m := ctx.TagNamespaces()
			if _, exists := m["tampered"]; exists {
				leaked = true
			}
			observed = m
			wirePrefix, wireOK = ctx.TagNamespace("wire")
			// Mutating the returned map must not affect engine state on subsequent compiles.
			if m != nil {
				m["tampered"] = "bad"
			}
			return strings.ReplaceAll(src.Text, "[[wire]]", wirePrefix), nil
		}),
		goblade.WithTagNamespace("wire", "livewire"),
		goblade.WithComponentPrefix("flux", func(ctx *goblade.ComponentContext) (goblade.HTML, error) {
			return goblade.TrustedHTML("ok"), nil
		}),
	)

	out, err := e.RenderString("prefix=[[wire]]", nil)
	if err != nil || out != "prefix=livewire" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if !wireOK || wirePrefix != "livewire" || observed["flux"] != "flux" {
		t.Fatalf("unexpected namespaces: wire=(%q,%v) observed=%v", wirePrefix, wireOK, observed)
	}
	// Second compile with different source must not observe prior mutation.
	if _, err := e.RenderString("second=[[wire]]", nil); err != nil {
		t.Fatal(err)
	}
	if leaked {
		t.Fatal("mutation of TagNamespaces() map leaked into subsequent compile")
	}
}

type mountForwardedComponent struct {
	Title string
	Saw   string
}

func (c *mountForwardedComponent) ShouldRender() bool { return true }
func (c *mountForwardedComponent) Template() string   { return "{{ Title }}|{{ Saw }}" }
func (c *mountForwardedComponent) Mount(ctx *goblade.ComponentContext) error {
	fk := ctx.ForwardedKeys()
	c.Saw = fmt.Sprintf("avail=%v,title=%v,id=%v", fk.Available(), fk.Contains("title"), fk.Contains("id"))
	return nil
}

func TestClassComponentMountForwardedKeysExcludesBoundProps(t *testing.T) {
	e := goblade.New(
		goblade.WithComponent("card", func(*goblade.ComponentContext) (goblade.Component, error) {
			return &mountForwardedComponent{}, nil
		}),
	)
	bag, err := goblade.NewAttributeBag(
		goblade.Attribute{Name: "title", Value: "Hello"},
		goblade.Attribute{Name: "id", Value: "c1"},
	)
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.RenderString(`<x-card {{ bag }} />`, map[string]any{"bag": bag})
	if err != nil {
		t.Fatal(err)
	}
	want := "Hello|avail=true,title=false,id=true"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
