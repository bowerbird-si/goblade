package mail_test

import (
	"context"
	"fmt"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/mail"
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
