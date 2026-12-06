package mail_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bowerbird-si/goblade/mail"
	"go.laravel.com/config"
	lmail "go.laravel.com/mail"
)

type recordingTransport struct{ sent *lmail.Email }

func (t *recordingTransport) Send(_ context.Context, email *lmail.Email) error {
	t.sent = email
	return nil
}

func TestRenderMessageSendAndQueue(t *testing.T) {
	ctx := context.Background()
	r := mail.NewRenderer(mail.WithFS(fstest.MapFS{
		"mail/receipt.blade.html": {Data: []byte(`<x-mail::message>
## Order ready

<x-mail::button :url="url">Open order</x-mail::button>
</x-mail::message>`)},
	}))
	base := lmail.Message{
		Subject:  "Order ready",
		To:       []lmail.Address{{Email: "buyer@example.test"}},
		View:     "must-not-render",
		TextView: "must-not-render-either",
		HTML:     "<b>stale</b>",
		Text:     "stale",
	}
	data := map[string]any{"url": "https://example.test/orders/42?from=mail&signed=yes"}
	wantHTML, wantText, err := r.Render(ctx, "mail.receipt", data)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := r.RenderMessage(ctx, base, "mail.receipt", data)
	if err != nil {
		t.Fatal(err)
	}
	if msg.View != "" || msg.TextView != "" || msg.Subject != base.Subject || msg.To[0] != base.To[0] {
		t.Fatalf("view fields or envelope were not preserved as expected: %+v", msg)
	}
	if !strings.Contains(wantHTML, `<h2 `) || !strings.Contains(wantText, "## Order ready") ||
		!strings.Contains(wantText, "Open order: https://example.test/orders/42?from=mail&signed=yes") {
		t.Fatal("fixtures must distinguish the Blade text body from stripped HTML")
	}
	assertBodies := func(email *lmail.Email) {
		t.Helper()
		if email == nil || email.HTML != wantHTML || email.Text != wantText {
			t.Fatal("Laravel did not retain both rendered bodies verbatim")
		}
	}
	outbox := &recordingTransport{}
	var queued *lmail.Email
	cfg := config.Default()
	cfg.Mail.Mailer = "record"
	cfg.Mail.FromAddress = "store@example.test"
	mailer, err := lmail.New(lmail.Options{
		Config: cfg, Transports: map[string]lmail.Transport{"record": outbox},
		Queue: func(_ context.Context, email lmail.QueuedEmail, payload []byte) error {
			assertBodies(email.Email)
			return json.Unmarshal(payload, &queued)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := mailer.Send(ctx, msg); err != nil {
		t.Fatal(err)
	}
	assertBodies(outbox.sent)
	if err := mailer.Queue(ctx, msg); err != nil {
		t.Fatal(err)
	}
	assertBodies(queued)
}

func TestRenderMessageRejectsFrameworkFallback(t *testing.T) {
	r := mail.NewRenderer(mail.WithFS(fstest.MapFS{"empty.blade.html": {Data: []byte(`<x-mail::layout></x-mail::layout>`)}}))
	ctx := context.Background()
	h, txt, err := r.Render(ctx, "empty", nil)
	if err != nil || h == "" || txt != "" {
		t.Fatalf("unexpected render: HTML=%d bytes, text=%q, error=%v", len(h), txt, err)
	}
	base := lmail.Message{Subject: "Keep subject", Text: "keep existing body"}
	got, err := r.RenderMessage(ctx, base, "empty", nil)
	if !errors.Is(err, mail.ErrEmptyText) || got.Text != base.Text || got.Subject != base.Subject {
		t.Fatalf("expected unchanged message and ErrEmptyText, got %+v and %v", got, err)
	}
}
