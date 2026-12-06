# Markdown mail

Render separate HTML and plain-text mail bodies with Laravel-style Markdown components, then send or queue the finished message through Laravel for Go.

## Render a template

Save `resources/blade/mail/receipt.blade.html` with the following content.

```blade
<x-mail::message>
## Order ready

<x-mail::button :url="url">Open order</x-mail::button>
</x-mail::message>
```

Open your template root once, then reuse the renderer. Keep the root open
for the renderer's lifetime.

```go
root, err := os.OpenRoot("resources/blade")
if err != nil {
    return err
}
defer root.Close()

renderer := mail.NewRenderer(
    mail.WithFS(root.FS()),
    mail.WithApplication("Store", "https://example.test", "en"),
)
data := map[string]any{"url": "https://example.test/orders/42"}
htmlBody, textBody, err := renderer.Render(ctx, "mail.receipt", data)
```

Import `github.com/bowerbird-si/goblade/mail` as `mail`. Pass a map, a struct,
or a pointer to a struct. Use `RenderHTML` or `RenderText` to render only one channel.
The text channel keeps Markdown formatting, so a heading begins with `##`
rather than becoming text extracted from an HTML heading.

Set the application locale with `mail.WithApplication`. A request locale
set by `translate.WithLocale` takes precedence, and
`mail.BladeOptions(goblade.WithRenderLocale("nl"))` overrides both. The
same locale controls translation in both channels and the HTML language tag.
The stock footer translates `All rights reserved.` unless you set your own
line with `mail.WithRights`. The override is not translated.

## Override components and themes

Both channels include `message`, `layout`, `header`, `footer`, `button`,
`panel`, `table`, and `subcopy`. Copy the component you want to replace to
`resources/blade/vendor/mail/html/<component>.blade.html` or
`resources/blade/vendor/mail/text/<component>.blade.html`. The channels resolve
overrides independently. Use a named `head` slot with the HTML layout for
message-specific styles.

Choose a named theme with `mail.WithDefaultTheme("brand")` or pass
`mail.Theme("brand")` to an individual render. For a plain name, an application
template such as `resources/blade/mail/brand.blade.html` is tried first.
The renderer then looks for `vendor/mail/html/themes/brand.css` or
`vendor/mail/html/themes/brand.blade.html` inside the configured Blade root.
Use `mail.Theme("mail::themes.brand")` to select the published theme directly.
An invalid or unavailable theme returns `mail.ErrTheme`.

The inliner applies supported CSS selectors by specificity and source order.
Existing inline declarations win, including when a stylesheet uses `!important`.
Media rules in the HTML's `<style>` blocks stay there. Theme at-rules do not
become inline styles. The inliner never fetches stylesheets or URLs.
This is a server-side CSS inliner, not a browser layout engine.

## Send or queue

Use the same rendered message with either Laravel for Go path. In this example
`mailer` is your configured `*lmail.Mailer` and `lmail` is the import alias for
`go.laravel.com/mail`. Use the recipient address from your application.

```go
base := lmail.Message{
    Subject: "Order ready",
    To: []lmail.Address{{Email: recipient}},
}
message, err := renderer.RenderMessage(ctx, base, "mail.receipt", data)
if err != nil {
    return err
}
return mailer.Send(ctx, message) // Or mailer.Queue(ctx, message).
```

`RenderMessage` preserves the envelope and attachments, fills `HTML` and
`Text`, and clears `View` and `TextView`. Laravel for Go can then send both
bodies directly, or serialize them into the queued email. Configure
`lmail.Options.Queue` when constructing a standalone mailer for the queue path.

An empty text channel is valid for `Render` and `RenderText`. For
`RenderMessage`, add a nonempty plain-text body to the template. Otherwise
`mail.ErrEmptyText` prevents Laravel for Go from replacing that body with
stripped HTML.

## Input boundaries

Use trusted templates, CSS, and raw Markdown. Like Laravel, the Markdown
renderer preserves raw HTML, so it is not an HTML sanitizer. Use escaped
Blade bindings for ordinary values and never pass untrusted markup as
`goblade.TrustedHTML`. Mail bounds input and output and returns
`goblade.ErrLimit` for exceeded budgets.

Stock HTML buttons and headers decode HTML entities in the supplied URL,
reject unsafe schemes and control characters, and escape the resulting URL for
the attribute. Unlike the Laravel fixture that double-escapes a literal
`&amp;` in a button URL, the stock button emits a single escaped ampersand.

The stock templates and default theme are adapted from Illuminate Mail.
See the upstream MIT notice in [NOTICE](../NOTICE).
