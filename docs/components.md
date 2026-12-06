# Components and slots

An anonymous component is a Blade view under the loader's components directory.

Save the component in `components/panel.blade.html`.

```blade
@props({tone: 'neutral'})
<section {{ attributes.Merge({class: 'panel'}) }}>
    <h2>{{ heading }}</h2>
    <div>{{ slot }}</div>
    <small>{{ tone }}</small>
</section>
```

Call it from another view.

```blade
<x-panel tone="info" class="summary" :title="summary">
    <x-slot:heading>{{ title }}</x-slot:heading>
    <p>{{ body }}</p>
</x-panel>
```

A plain attribute is literal, and a `:` prefix evaluates a Go-first expression.
`@props` declares inputs and removes them from the attribute bag. Use
`@aware({tone: 'neutral'})` when a nested component needs an explicitly
supplied parent prop. The default body is `slot`, and named slots are
available by name. Both contain rendered markup, so ordinary echoes
preserve the markup while data inside the slot escapes at its original echo.

`attributes.Merge({class: 'panel'})` adds defaults. The bag's explicit
values normally win, with special composition for class, style and
prepended defaults. In Go, use `InsertBound` for dynamic input and
`RenderHTML` when you need serialization errors. `HTML` returns empty
markup on error. Do not write `String()` directly into a tag. Attributes
are safely quoted, but names such as event handlers and values such as URLs
still require application policy.

Use `<x-dynamic-component :component="name"/>` with names chosen from
an application allow-list. Go applications can register a class component with
`WithComponent`, or a component family with `WithComponentPrefix` and,
optionally, `WithTagNamespace`. These hooks receive rendered slots and
request-local state. They do not execute PHP component classes.
