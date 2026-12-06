# Expressions and syntax

Blade tags use Go-first expressions with a small set of conveniences for view data.

```blade
<h1>{{ user?.Name ?? 'Guest' }}</h1>
@if(active)
    {{ number.currency(total, 'USD') }}
@endif
@foreach(index, row in rows)
    <p>{{ index }}. {{ row.Title }}</p>
@endforeach
```

- `{{ expr }}` and `{{{ expr }}}` escape HTML text. `{!! expr !!}` emits raw
  output. `{{-- comment --}}` removes a comment. `@{{ expr }}`, `@@if`, and
  `@verbatim … @endverbatim` preserve literal template syntax.
- Use `user.Name` for an exported Go field and `data['name']` for a map key.
  Names and `blade` field aliases are case-sensitive. `blade:"-"` hides a field.
- Conditions require a boolean. Typed numeric values follow Go's conversion
  rules rather than PHP coercion. Single quotes delimit strings, not runes.
- `?.` avoids dereferencing a nil receiver. `??` supplies a fallback for nil
  or missing data, not for zero, false, or an empty string. `ok ? yes : no`
  chooses one of two compatible branches.
- `[a, b]` creates a list, `{label: value, [key]: other}` an ordered map, and
  `1..3` an inclusive range. `@foreach(value in rows)` binds values.
  `@foreach(key, value in rows)` also binds the key. Supported Go maps
  iterate in sorted key order.
- Use `@let(name := expression)` or `@code … @endcode` for local computation.
  Assignment works on render-local bindings, not caller maps, slices or structs.
  This is a bounded statement subset, not arbitrary Go or PHP execution.

Use `arr.get(data, 'label')`, `collect(rows).count()`, and
`collection.times(3, func(n) => n * 2)` for collection operations.
`str`, `number`, and `carbon` expose selected helpers from
[laravel-go-format](https://github.com/bowerbird-si/laravel-go-format).
For example, `str.slug('Account Details')` returns `account-details`.

Unknown directive names remain literal. Recognized directives that require
an adapter are not standalone features. Whitespace is significant. Most
whole-tag directives consume a directly adjacent newline and slot content is
trimmed. Keep whitespace in snapshot tests when migrating byte-sensitive views.
