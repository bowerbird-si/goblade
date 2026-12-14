package mail_test

import (
	"context"
	"fmt"
	"strings"
	"testing/fstest"
	"time"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/mail"
	lmail "go.laravel.com/mail"
)

func ExampleMarkdown() {
	html, err := mail.Markdown("Hello **Blade** mail.")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(html)
	// Output:
	// <p>Hello <strong>Blade</strong> mail.</p>
}

func ExampleNewRenderer() {
	renderer := mail.NewRenderer(
		mail.WithApplication("Acme", "https://example.test", "en"),
		mail.WithLoader(goblade.MemoryLoader(map[string]string{
			"emails.welcome": `<x-mail::message># Welcome, {{ name }}

Thanks for signing up.

<x-mail::button url="https://example.test/start">Get Started</x-mail::button>
</x-mail::message>`,
		})),
	)
	htmlBody, textBody, err := renderer.Render(context.Background(), "emails.welcome", map[string]any{
		"name": "Reader",
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(strings.Contains(htmlBody, "Welcome, Reader"))
	fmt.Println(strings.Contains(textBody, "Get Started: https://example.test/start"))
	// Output:
	// true
	// true
}

func ExampleRenderer_Render() {
	renderer := mail.NewRenderer(mail.WithLoader(goblade.MemoryLoader(map[string]string{
		"receipt": `<x-mail::message># Receipt {{ order }}</x-mail::message>`,
	})))
	htmlBody, textBody, err := renderer.Render(context.Background(), "receipt", nil,
		mail.Theme("default"),
		mail.BladeOptions(goblade.WithRenderShare("order", "A-001")),
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(htmlBody, "Receipt A-001"))
	fmt.Println(strings.Contains(textBody, "Receipt A-001"))
	// Output:
	// true
	// true
}

func ExampleRenderer_RenderMessage() {
	renderer := mail.NewRenderer(
		mail.WithApplication("Supply Store", "https://example.test", "en"),
		mail.WithDefaultTheme("brand"),
		mail.WithClock(func() time.Time { return time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC) }),
		mail.WithRights("Supply Store receipt."),
		mail.WithFS(fstest.MapFS{
			"vendor/mail/html/themes/brand.css": {Data: []byte("h1 { color: #222; }")},
		}),
		mail.WithLoader(goblade.MemoryLoader(map[string]string{
			"receipt": `<x-mail::message># Receipt {{ order }}</x-mail::message>`,
		})),
		mail.WithBladeOptions(goblade.WithStrictMissingKeys(true)),
	)
	message, err := renderer.RenderMessage(context.Background(), lmail.Message{Subject: "Order confirmed"}, "receipt",
		map[string]any{"order": "A-001"})
	if err != nil {
		panic(err)
	}
	fmt.Println(message.Subject)
	fmt.Println(strings.Contains(message.HTML, "Supply Store"), strings.Contains(message.HTML, "color: #222"))
	fmt.Println(strings.Contains(message.Text, "Receipt A-001"), strings.Contains(message.Text, "Supply Store receipt."))
	fmt.Println(strings.Contains(message.Text, "2026"))
	// Output:
	// Order confirmed
	// true true
	// true true
	// true
}
