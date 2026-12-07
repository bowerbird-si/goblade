# Translations

Load JSON dictionaries or literal messages in Goblade templates to select plural forms, fill placeholders, and switch locales per request.

## Add a dictionary

Pass the translator from `github.com/bowerbird-si/goblade/translate` to
`goblade.WithTranslator`. For example, put greetings and plural messages in
`lang/en/messages.json`.

```json
{
  "greeting": "<b>Hello, :Name!</b>",
  "items": "{0} No items|{1} One item|[2,*] :count items"
}
```

Add the Dutch greeting in `lang/nl/messages.json`.

```json
{
  "greeting": "<b>Hallo, :Name!</b>"
}
```

At startup, call `translate.LoadDir("lang", "en", "en")` and handle its error
before constructing the engine. A missing directory is an empty dictionary.
An unreadable, malformed, or oversized dictionary returns an error. The loader
snapshots regular files within the root, skips symlinks, and never opens
dictionary files during rendering.

| File relative to the language directory | Lookup |
| --- | --- |
| `nl.json` | `__('Welcome back')` |
| `nl/messages.json` | `__('messages.greeting')` |
| `nl/auth/passwords.json` | `__('auth/passwords.reset')` |
| `vendor/shop/nl/messages.json` | `__('shop::messages.checkout')` |

Group keys support nested maps and zero-based list indexes. A literal group
item such as `"account.name"` wins over walking the nested path. When a key
resolves to a group or nested object/list, `trans()` and `__()` return an
ordered collection or slice preserving the dictionary's JSON key order with
placeholders applied to every string leaf:

```blade
<ul>
@foreach(code, label in trans('settings.language_select', {code: 'iso'}))
    <li>{{ code }}={{ label }}</li>
@endforeach
</ul>
```

In Go code, call `GetValue` for a plain `map[string]any`/`[]any` copy, or
`GetOrderedValue` to preserve JSON object key order in a `translate.OrderedMap`.
Raw `@lang` and `@choice` directives always render printable text (falling back
to the key for non-scalar collections).

For tests or dictionaries already held in Go, call
`translate.New("en", "en", files)` with a `translate.MemoryLoader`. Its map
keys are the same relative paths from the table. Values are Go maps or slices
with JSON-compatible contents.

## Escape translations by default

`__()`, `trans()`, and `trans_choice()` return ordinary strings for leaf messages, while `trans()` and `__()` return ordered maps or slices when a group key resolves to a nested collection. A `{{ ... }}` echo HTML-escapes the entire scalar result, including placeholders.

```blade
{{ __('messages.greeting', {name: name}) }}
<p>@lang('messages.greeting', {name: name})</p>
{{ trans_choice('messages.items', items) }}
```

With a Dutch request, `name = "guest"`, and `items = 2`, the echo produces
`&lt;b&gt;Hallo, Guest!&lt;/b&gt;`, the paragraph contains real bold markup,
and the plural echo says `2 items`.

**`@lang` and `@choice` output raw, unescaped text**, including any
placeholder values. Use ordinary echoes for user data. Reserve the raw
directives for reviewed markup and trusted replacements, and avoid using
them inside HTML attributes. HTML escaping alone does not validate URL schemes.

`@lang` also captures everything through `@endlang`, trims the rendered
body, and uses that text as the key. Write `@lang({name: name})` to pass
replacements to the block. The directives consume one immediately adjacent
line ending like Blade. As in Blade, a nested translation block replaces
the outer block's active replacements.

## Placeholders and plural forms

The replacement `{name: 'guest'}` yields `guest` for `:name`, `Guest` for
`:Name`, and `GUEST` for `:NAME`. Unicode casing follows PHP. Numbers and
booleans use PHP display conventions. A longer matching key wins, and inserted
values are never searched for more placeholders.

Use `trans_choice(key, count, replacements, locale)` or the raw
`@choice(key, count, replacements, locale)`. The last two arguments are
optional. An exact condition such as `{0}` or an inclusive range such as
`[2,*]` takes precedence over the locale's plural rules. The translator
sets `:count` unless you supply a non-nil `count` replacement. You can
pass a number or a list or map to count.

## Locales and fallback

Give a helper or directive a locale as its last argument for one lookup.
Otherwise the engine uses `goblade.WithRenderLocale`, the request locale
from `translate.WithLocale(ctx, "nl")`, the engine's `goblade.WithLocale`,
or the translator's default, in that order. Pass the request context
to the engine with `goblade.WithContext(ctx)`. This does not mutate the
shared translator or affect other requests.

The locale's flat JSON dictionary is checked first. Group lookup then tries
the full locale, the language prefix (for example `fr` for `fr_CA`), and
the configured fallback. A normal lookup does not search the fallback's
flat JSON file. Plural lookup can restart at the fallback locale, which
uses that locale's flat JSON and plural rules. A missing key is used as the
message itself, so literal messages work without any files or configuration.
