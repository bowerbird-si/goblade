# Components and slots

Build reusable UI elements with anonymous Blade views or Go-backed `Component` types, passing typed props, merged HTML attributes, and named slots.

## Anonymous components

Place a template under the loader's `components/` directory, such as `components/panel.blade.html`:

```blade
@props({tone: 'neutral'})
<section {{ attributes.Merge({class: 'panel'}) }}>
    <h2>{{ heading }}</h2>
    <div>{{ slot }}</div>
    <small>{{ tone }}</small>
</section>
```

Invoke it from any view using `<x-panel>`:

```blade
<x-panel tone="info" class="summary" :title="summary">
    <x-slot:heading>{{ title }}</x-slot:heading>
    <p>{{ body }}</p>
</x-panel>
```

- Plain attributes (`tone="info"`) pass literal strings (interpolations like `id="row-{{ id }}"` are supported).
- Bound attributes (`:title="summary"`) evaluate a Go-first expression; shorthand `:$title` binds `title`.
- Dotted subdirectories map to dotted tag names: `components/forms/input.blade.html` is `<x-forms.input />`, and `components/card/index.blade.html` resolves for `<x-card>`.
- Override stock or package components without editing them by layering a higher-priority loader with `WithPrependedLoader`.

## `@props`, `@aware`, and slots

- `@props({tone: 'neutral', size: 'md'})` declares component props with defaults and removes those keys from `attributes`. Camel-case and kebab-case prop names match automatically (for example `maxWidth` matches `max-width`).
- `@aware({tone: 'neutral'})` reads an ancestor component's explicitly supplied prop, falling back to the given default when absent.
- The component's body is exposed as `slot` (a `goblade.Slot`), and `<x-slot:heading>` or `<x-slot name="heading">` exposes named slots (`heading`). Both hold already-rendered markup, so `{{ slot }}` and `{{ heading }}` emit the markup intact while inner echoes escape at their own sites.
- Named slots also carry their own `attributes` bag (`heading.Attributes()`).

## Working with `AttributeBag`

Inside templates, `attributes` is a `goblade.AttributeBag`:

| Method | Behavior |
| --- | --- |
| `attributes.Merge({class: 'panel'})` | Adds defaults; merges `class` and `style`, lets explicit caller values win for other attributes. |
| `attributes.Class(['panel', {'active': on}])` | Appends conditional CSS classes. |
| `attributes.Style({'display: none': hidden})` | Appends conditional inline styles. |
| `attributes.Only('id', 'class')` / `Except('class')` | Filters attributes by variadic attribute names. |
| `attributes.WhereStartsWith('data-')` / `WhereDoesntStartWith('x-')` | Filters attributes by one or more prefixes. |
| `attributes.Get('id')` / `Has('id')` / `HasAny('id', 'name')` / `Missing('id')` / `First()` | Inspects individual attribute values (`attributes.Get('id') ?? 'fallback'` for a default). |
| `attributes.IsEmpty()` / `IsNotEmpty()` / `All()` | Reports whether the bag renders empty or returns ordered entries. |

In Go code, construct and serialize bags with `NewAttributeBag`, `Merge` (with `bag.Prepends(value)` when a default should prepend rather than yield to a caller attribute), `InsertBound`, and `RenderHTML` (which returns serialization errors; `HTML()` returns empty markup on error):

```go
bag, _ := goblade.NewAttributeBag(
	goblade.Attribute{Name: "class", Value: "active"},
	goblade.Attribute{Name: "data-controller", Value: "modal"},
)
bag, _ = bag.Merge(goblade.Attributes{
	{Name: "class", Value: "card"},
	{Name: "data-controller", Value: bag.Prepends("base")},
}, true)
bag, _ = bag.InsertBound("title", `"Go" & Blade`)
markup, err := bag.RenderHTML()
// markup: class="card active" data-controller="base modal" title="&quot;Go&quot; &amp; Blade"
```

Do not interpolate `bag.String()` directly into an HTML tag, and validate application-controlled URL or event-handler attribute names separately (see [Security and limits](security.md)).

## Dynamic and Go-backed components

- Use `<x-dynamic-component :component="name" />` only with component names selected from an application allow-list.
- Register Go-backed class components with `WithComponent(name, factory)`. A `goblade.Component` must implement `ShouldRender() bool` and provide either `View() string` (a view name in the loader) or `Template() string` (inline Blade source). Optional `Mount(*ComponentContext) error` runs before `ShouldRender`, and `WithAttributes(AttributeBag)` receives unconsumed attributes.
- Register component families with `WithComponentPrefix(prefix, factory)` and custom tag prefixes such as `<ui:panel>` with `WithTagNamespace("ui", "ui")`.

```go
type Alert struct {
	Tone    string
	Message string
	Visible bool
}

func (a Alert) ShouldRender() bool { return a.Visible }
func (a Alert) Template() string {
	return `<div {{ attributes.Except('tone', 'message').Merge({class: 'alert-' + Tone}) }}>{{ Message }}</div>`
}

engine := goblade.New(
	goblade.WithComponent("alert", func(ctx *goblade.ComponentContext) (goblade.Component, error) {
		return Alert{
			Tone:    fmt.Sprint(ctx.Props["tone"]),
			Message: fmt.Sprint(ctx.Props["message"]),
			Visible: ctx.Props["message"] != nil,
		}, nil
	}),
)
```

Go component factories receive a `*goblade.ComponentContext` containing resolved props, attributes, slots, opener metadata (`ctx.Opener()` returning `*ComponentOpener` with `Name()`, `SourceName()`, `Namespace()`, `SelfClosing()`, `IsDynamic()`), forwarded attribute key availability (`ctx.ForwardedKeys()`), and the request `context.Context`. Goblade never executes PHP component classes.

### Prefix component options and opener metadata

For component libraries that forward raw markup or inspect authored tag names, register a prefix handler with `WithComponentPrefixOptions` and opt into `PreserveSlots()` (keeps authored slot names, preserves untrimmed slot bytes, distinguishes explicit `<x-slot:slot>` from the default body, and omits synthetic inter-slot spaces) and `PreserveClosingNewline()` (restores the line ending stripped after a paired closing tag):

```go
engine := goblade.New(
	goblade.WithComponentPrefixOptions("ui", func(ctx *goblade.ComponentContext) (goblade.HTML, error) {
		body, _, err := ctx.RenderSlots()
		if err != nil {
			return goblade.HTML{}, err
		}
		tag := ""
		if op := ctx.Opener(); op != nil {
			tag = op.SourceName()
		}
		return goblade.TrustedHTML(`<div data-tag="` + html.EscapeString(tag) + `">` + body.String() + `</div>`), nil
	}, goblade.PreserveSlots(), goblade.PreserveClosingNewline()),
)
```

Precompilers that need the engine's finalized tag namespace registrations can use `WithPrecompilerContext`, whose `PrecompilerContext` exposes `TagNamespaces()` and `TagNamespace(ns)`.
