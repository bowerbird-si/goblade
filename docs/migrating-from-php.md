# Migrating from PHP

Port Blade markup and directive structure first, then replace PHP expressions with Go-first equivalents. For a first pass over a view tree, use [the migration CLI](migration.md).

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

There is no PHP execution, loose equality, implicit PHP scalar coercion,
or application-wide PHP service lookup. Go maps do not preserve caller
insertion order. Use an ordered template literal or a slice of records when
order matters. Use [the adapter](laravel.md) for request facts and explicitly
register anything it should expose.

Compare rendered bytes with representative inputs before replacing a view,
including blank lines, missing fields, attribute entity handling, and nested slots.
Goblade checks supported behavior against Laravel 13.39.0 fixtures. That coverage
does not extend to all PHP Blade templates or application-specific directives.
