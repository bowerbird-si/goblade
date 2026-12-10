# Migrating from PHP

Manual syntax and semantic guide for porting PHP Blade templates to Goblade's Go-first expressions and directives.

To batch-convert an existing Laravel `resources/views/` tree or `lang/` directory automatically, use `goblade migrate`, `goblade lang`, and `goblade report` in the [Migration CLI guide](migration.md) (exercised across 7,003 views from 63 real-world Laravel projects with zero panics or compile failures; see [the corpus results](migration.md#real-world-corpus-results)).

## Before and after

PHP Blade (`resources/views/account.blade.php`):

```blade
<h1>{{ $user?->name ?? 'Guest' }}</h1>
@if($orderCount)
    <ul>
    @foreach($orders as $index => $order)
        <li>{{ $index . ': ' . Str::slug($order->title) }}</li>
    @endforeach
    </ul>
@endif
```

Goblade (`resources/blade/account.blade.html`):

```blade
<h1>{{ user?.Name ?? 'Guest' }}</h1>
@if(orderCount > 0)
    <ul>
    @foreach(index, order in orders)
        <li>{{ index }}: {{ str.slug(order.Title) }}</li>
    @endforeach
    </ul>
@endif
```

## Expression and directive mapping

| PHP Blade | Goblade |
| --- | --- |
| `{{ $user->name }}` | `{{ user.Name }}` with an exported Go field, or `{{ user['name'] }}` with a map. |
| `{{ $user?->name ?? 'Guest' }}` | `{{ user?.Name ?? 'Guest' }}` with a Go field. |
| `@foreach($rows as $key => $row)` | `@foreach(key, row in rows)` |
| `@for($i = 0; $i < 5; $i++)` | `@for(i := 0; i < 5; i++)` |
| `@if($count)` | `@if(count > 0)` when the test means a positive count. |
| `@php($label = 'New')` | `@let(label := 'New')`. Move service calls and complex logic into Go. |
| `{{ Str::slug($title) }}` | `{{ str.slug(title) }}` |
| `{{ $a . $b }}` | `{{ a + b }}` for strings. |
| `@props(['tone' => 'neutral'])` | `@props({tone: 'neutral'})` |
| PHP component class | A Go component registered with `WithComponent`, or an anonymous view. |
| `lang/en/messages.php` | Export static PHP arrays to JSON with `goblade lang`. |

## Component props and local variables

PHP Blade (`resources/views/components/alert.blade.php`):

```blade
@props(['tone' => 'info', 'dismissible' => false])
@php($prefix = strtoupper($tone))
<div {{ $attributes->merge(['class' => 'alert-' . $tone]) }}>
    <strong>{{ $prefix }}</strong>: {{ $slot }}
</div>
```

Goblade (`resources/blade/components/alert.blade.html`):

```blade
@props({tone: 'info', dismissible: false})
@let(prefix := str.upper(tone))
<div {{ attributes.Merge({class: 'alert-' + tone}) }}>
    <strong>{{ prefix }}</strong>: {{ slot }}
</div>
```

## Key semantic differences

There is no PHP execution, loose equality, implicit PHP scalar coercion,
or application-wide PHP service lookup. Go maps do not preserve caller
insertion order. Use an ordered template literal or a slice of records when
order matters. Use [the adapter](laravel.md) for request facts and explicitly
register anything it should expose.

Compare rendered bytes with representative inputs before replacing a view,
including blank lines, missing fields, attribute entity handling, and nested slots.
Goblade checks supported behavior against Laravel 13.39.0 fixtures. That coverage
does not extend to all PHP Blade templates or application-specific directives.

## Next steps

- [Migration CLI](migration.md) — batch-convert `.blade.php` trees, replay Git diffs, export PHP language files, and inspect corpus coverage.
- [Expressions and syntax](syntax.md) — full Go-first expression grammar, collections, and formatting helpers.
- [Laravel for Go](laravel.md) — request-scoped directives, fragments, and `bladetest`.
- [Static checking](checker.md) — type-check converted views against your Go structs in CI.
- [Troubleshooting](troubleshooting.md) — fixes for `ErrType`, `ErrMissingKey`, `??`, and migration CLI pitfalls.
