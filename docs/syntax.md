# Expressions and syntax

Blade tags use Go-first expressions with a small set of conveniences for view data, null safety, collections, and formatting.

```blade
<h1>{{ user?.Name ?? 'Guest' }}</h1>
@if(active)
    {{ number.currency(total, 'USD') }}
@endif
@foreach(index, row in rows)
    <p>{{ index }}. {{ row.Title }}</p>
@endforeach
```

## Echoes, raw output, comments, and escaping

- `{{ expr }}` and `{{{ expr }}}` HTML-escape text and both quote characters (`"`, `'`).
- `{!! expr !!}` emits raw, unescaped output. Reserve it for reviewed markup or sanitized `goblade.HTML` values.
- `{{-- comment --}}` strips a Blade comment before directives and echoes are parsed.
- `@{{ expr }}`, `@@if`, and `@verbatim … @endverbatim` preserve literal Blade syntax for front-end frameworks.

```blade
{{-- Stripped before rendering --}}
<p title="{{ label }}">{{ title }}</p>
<div class="prose">{!! trustedBody !!}</div>

@verbatim
    <div x-text="{{ clientExpression }}">@@if(js)</div>
@endverbatim
```

## Go structs, methods, maps, and slices

Field lookup and `blade` struct tags are case-sensitive. Use dot access for exported Go fields or methods, and bracket indexing for map keys or slice indices. Tag a field `blade:"-"` to hide it from templates.

```go
type Member struct {
	Name   string
	Handle string `blade:"handle"`
	Secret string `blade:"-"`
}

func (m Member) Badge(prefix string) string {
	return prefix + ":" + m.Handle
}
```

```blade
<p>{{ member.Name }} ({{ member.handle }})</p>
<p>{{ member.Badge('dev') }}</p>
<p>{{ labels['role'] }} — {{ tags[0] }}</p>
```

- Calling an exported method passes `context.Context` automatically when the method's first parameter is `context.Context`.
- Supported Go maps iterate in sorted key order so template output stays deterministic across runs.
- Missing keys evaluate to `nil` by default, or return `goblade.ErrMissingKey` when `WithStrictMissingKeys(true)` / `StrictMissingKeys(true)` is set.

## Booleans, numbers, and null safety

Conditions require a real `bool`. Typed Go numbers follow Go's numeric rules instead of PHP coercion. Single quotes delimit string literals (not Go runes).

```blade
{{-- Explicit boolean checks --}}
@if(count > 0 && name != '')
    <p>{{ count }} items for {{ name }}</p>
@endif

{{-- Optional chaining (?.) and null coalescing (??) --}}
<p>{{ order?.Customer?.Name ?? 'Walk-in' }}</p>

{{-- Ternary for zero values (0, false, '') because ?? only replaces nil/missing --}}
<p>{{ label != '' ? label : 'Untitled' }}</p>
```

- `?.` short-circuits to `nil` when the receiver is `nil` or missing.
- `??` falls back only for `nil` or a missing key, never for `0`, `false`, or `''`.
- `cond ? yes : no` evaluates only the selected arm at runtime (`goblade check` verifies both arms).
- Concatenate strings with `+` (`first + ' ' + last`), not PHP's `.`.

## Literals, ranges, and loops

- `[a, b]` builds a list, `{label: value, [key]: other}` builds an ordered map, and `1..3` builds an inclusive integer range.
- `@foreach(value in rows)` binds each value; `@foreach(key, value in rows)` binds key and value.
- `@forelse(item in items) … @empty … @endforelse` handles empty collections inline.
- Inside `@foreach` and `@forelse`, `loop` exposes `Index`, `Iteration`, `First`, `Last`, `Count`, `Remaining`, `Even`, `Odd`, `Depth`, and `Parent`.

```blade
@let(badges := {new: 'New', sale: 'On sale'})
<ul>
@foreach(code, text in badges)
    <li class="{{ loop.First ? 'lead' : 'item' }}">{{ loop.Iteration }}. {{ code }}: {{ text }}</li>
@endforeach
</ul>

@for(n := 1; n <= 3; n++)
    <span>{{ n }}</span>
@endfor
```

## Collections and formatting helpers

Built-in `arr`, `collect`, and `collection` helpers work on slices, ordered maps, and Go maps. `str`, `number`, and `carbon` expose selected helpers from [laravel-go-format](https://github.com/bowerbird-si/laravel-go-format) (omit with `-tags goblade_no_format` if unused; see [Dependencies and binary footprint](dependencies.md)).

```blade
<p>{{ str.slug('Account Details') }}</p>
<p>{{ number.currency(1250, 'USD') }}</p>
<p>{{ carbon.format(carbon.parse('2026-06-15'), 'Y-m-d') }}</p>
<p>{{ arr.get(profile, 'contact.city', 'Unknown') }}</p>
<p>{{ collect(items).pluck('Name').join(', ') }}</p>
<p>{{ collection.times(3, func(n) => n * 2).join('-') }}</p>
```

## Local bindings with `@let` and `@code`

Use `@let(name := expr)` or `@code … @endcode` for small view-local calculations. Assignments modify render-local bindings only and never mutate caller structs, maps, or slices.

```blade
@let(subtotal := price * qty)
@code
    tax := subtotal / 10
    grandTotal := subtotal + tax
@endcode
<p>Total: {{ grandTotal }}</p>
```

`@code` is a bounded statement subset, not arbitrary Go or PHP execution. Move database queries, I/O, and domain logic into Go handlers or exported view-model methods.

## Whitespace and unknown directives

Unknown directive names remain literal in the rendered HTML. Recognized directives that require an adapter (such as `@csrf` or `@error`) are not standalone features. Whitespace is significant: most whole-tag directives consume one directly adjacent newline, and component slot content is trimmed. Keep whitespace in snapshot tests when migrating byte-sensitive views.

## Next steps

- [Directives](directives.md) — layouts, stacks, fragments, regions, and custom directives.
- [Components and slots](components.md) — anonymous components, `@props`, `@aware`, and `AttributeBag`.
- [Static checking](checker.md) — type-check expressions and Go method calls in CI with `goblade check`.
- [Migrating from PHP](migrating-from-php.md) — side-by-side PHP Blade to Goblade mapping.
