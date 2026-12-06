package goblade

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestEngineAnonymousAndLegacyComponents(t *testing.T) {
	e := New(WithLoader(MemoryLoader(map[string]string{
		"components.forms.input": `@props({inputLabel:'fallback'})<label {{ attributes }}>{{ inputLabel }}({{ heading.Attributes() }}:{{ heading }}):{{ slot }}</label>`,
		"pkg::box.index":         `<b>{{ slot }}</b>`,
		"components.outer":       `@props({tone:'outer-default'})[{{ tone }}:{{ slot }}]`,
		"components.middle":      `@props({tone:'middle-default'})({{ tone }}:{{ slot }})`,
		"components.leaf":        `@aware({tone:'leaf-default'}){{ tone ?? 'null' }}`,
		"card":                   `<h2>{{ caption }}:{{ heading }}</h2><p>{{ slot }}</p><footer {{ footer.Attributes() }}>{{ footer }}</footer>`,
		"components.forward":     `<x-final {{ attributes }} />`,
		"components.final":       `[{{ attributes }}]`,
	})))
	for _, tc := range []struct{ name, src, want string }{
		{"dynamic-and-named-slot", `<x-dynamic-component :component="target" input-label="A & B" :title="title"><x-slot :name="heading" class="head"> <i>{{ heading }}</i> </x-slot> Body </x-dynamic-component>`,
			`<label title="&quot;x&quot;">A &amp; B(class="head":<i>heading</i>):Body</label>`},
		{"namespace-index", `<x-pkg::box> box </x-pkg::box>`, `<b>box</b>`},
		{"aware", `<x-outer tone="outer"><x-middle tone="middle"><x-leaf /></x-middle><x-middle><x-leaf /></x-middle><x-middle :tone="nil"><x-leaf /></x-middle></x-outer><x-outer><x-leaf /></x-outer>`,
			`[outer:(middle:middle)(middle-default:outer)(middle-default:null)][outer-default:leaf-default]`},
		{"legacy", `@componentFirst(['missing','card'],{caption:'Title'})
@slot('heading','<i>Text</i>')
@slot('footer',nil,{class:'muted'})<b>Footer</b>@endslot
Main
@endcomponent`, `<h2>Title:&lt;i&gt;Text&lt;/i&gt;</h2><p>Main</p><footer class="muted"><b>Footer</b></footer>`},
		{"forwarded-attribute-bag", `<x-forward :title="title" wire:click="go" />`, `[title="&quot;x&quot;" wire:click="go"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := e.RenderString(tc.src, map[string]any{"target": "forms.input", "title": `"x"`, "heading": "heading"})
			if err != nil || out != tc.want {
				t.Fatalf("%q, %v; want %q", out, err, tc.want)
			}
		})
	}
}

type sampleComponent struct {
	Label  string
	Hidden bool
	Body   string `blade:"-"`
}

func (c *sampleComponent) ShouldRender() bool { return !c.Hidden }
func (c *sampleComponent) Template() string   { return c.Body }
func (c *sampleComponent) Text() string       { return strings.ToUpper(c.Label) }
func (c *sampleComponent) Mount(ctx *ComponentContext) error {
	if c.Label != "" && c.Label != ctx.Props["label"] {
		return fmt.Errorf("mount did not see bound props")
	}
	return nil
}
func (c *sampleComponent) WithAttributes(a AttributeBag) AttributeBag {
	b, err := a.InsertLiteral("data-example", "yes")
	if err != nil {
		panic(err)
	}
	return b
}

func TestEngineClassComponentSkipsSlots(t *testing.T) {
	e := New(WithComponent("badge", func(*ComponentContext) (Component, error) {
		return &sampleComponent{Body: `<b {{ attributes }}>{{ Text() }}:{{ heading }}:{{ slot }}</b>`}, nil
	}))
	data := map[string]any{"panic": func() { panic("slot ran") }}
	src := `<x-badge :hidden="true"><x-slot:heading>{{ panic() }}</x-slot:heading>@push('audit')NO @endpush</x-badge><x-badge label="ok" id="a"><x-slot:heading>{{ component.Text() }}</x-slot:heading> BODY </x-badge>@stack('audit')`
	out, err := e.RenderString(src, data)
	if err != nil || out != `<b id="a" data-example="yes">OK:OK:BODY</b>` {
		t.Fatalf("%q, %v", out, err)
	}
}

func TestRendererSlotContent(t *testing.T) {
	e := New(WithLoader(MemoryLoader(map[string]string{
		"components.x": `@bool(slot.IsEmpty())|@bool(slot.HasActualContent())|@bool(note.HasActualContent())|{{ note.HTML() }}`,
	})))
	out, err := e.RenderString(`<x-x><!-- hello --><x-slot:note> <!-- note --> <b>ok</b> </x-slot:note></x-x>`, nil)
	if err != nil || out != "false|false|true|<!-- note --> <b>ok</b>" {
		t.Fatalf("%q, %v", out, err)
	}
}

func TestTopLevelSlotCompilesAndFailsAtRender(t *testing.T) {
	e := New(WithLoader(MemoryLoader(map[string]string{
		"page": `<x-slot:title>Admin</x-slot><p>Body</p>`,
	})))
	_, err := e.Render("page", nil)
	if errors.Is(err, ErrSyntax) || !errors.Is(err, ErrRender) {
		t.Fatalf("expected compile success and ErrRender outside a component invocation, got %v", err)
	}
}
