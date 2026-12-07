package mail_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/mail"
	"github.com/bowerbird-si/goblade/translate"
)

func TestPublishedCSSAndBounds(t *testing.T) {
	files := fstest.MapFS{
		"note.blade.html": {Data: []byte(`<x-mail::layout>
<x-slot:head>
<style>@media screen { p { color: red } }
main p { color: blue; padding: 2px; }
</style>
</x-slot:head>
<main><p id="chosen" style="padding: 4px">Status</p></main>
</x-mail::layout>`)},
		"vendor/mail/html/themes/brand.css": {Data: []byte(`/* no external stylesheet requests */ @import url("https://example.test/no-fetch.css");
main > p:last-of-type { color: gray !important; }
#chosen { color: black; padding: 8px !important; }
@media print { p { color: red; } }`)},
		"vendor/mail/html/themes/oversized.css": {Data: []byte(strings.Repeat("x", 257<<10))},
	}
	ctx := context.Background()
	r := mail.NewRenderer(mail.WithFS(files), mail.WithDefaultTheme("brand"))
	out, err := r.RenderHTML(ctx, "note", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `id="chosen" style="color: gray !important; padding: 4px;"`) ||
		!strings.Contains(out, `@media screen { p { color: red } }`) ||
		strings.Contains(out, "no-fetch") || strings.Contains(out, "@media print") {
		t.Fatalf("unexpected theme result: %s", out)
	}
	for _, name := range []string{"../brand", "/brand", "mail::themes....brand", "missing"} {
		if _, err := r.RenderHTML(ctx, "note", nil, mail.Theme(name)); !errors.Is(err, mail.ErrTheme) {
			t.Errorf("theme %q: expected ErrTheme, got %v", name, err)
		}
	}
	if _, err := r.RenderHTML(ctx, "note", nil, mail.Theme("oversized")); !errors.Is(err, goblade.ErrLimit) {
		t.Errorf("oversized CSS: expected ErrLimit, got %v", err)
	}
	if _, err := mail.Markdown(strings.Repeat("x", (1<<20)+1)); !errors.Is(err, goblade.ErrLimit) {
		t.Errorf("oversized Markdown: expected ErrLimit, got %v", err)
	}
}

func TestStockButtonEscapesAttributesAndBlocksUnsafeURL(t *testing.T) {
	r := mail.NewRenderer(mail.WithFS(fstest.MapFS{
		"buttons.blade.html": {Data: []byte(`<x-mail::layout>
<x-mail::button :url="url" :color="color">{{ label }}</x-mail::button>
</x-mail::layout>`)},
	}))
	ctx := context.Background()
	out, err := r.RenderHTML(ctx, "buttons", map[string]any{
		"url": "java\nscript:doSomething()", "color": `blue" title="fake`, "label": "<not markup>",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "doSomething") || strings.Contains(out, ` title="fake"`) ||
		!strings.Contains(out, `href=""`) || !strings.Contains(out, `&lt;not markup&gt;`) {
		t.Fatalf("unescaped or unsafe button: %s", out)
	}
}

func TestStockLinkCanonicalizesBeforeEscaping(t *testing.T) {
	for _, tt := range []struct {
		name string
		opts []goblade.Option
	}{
		{"default", nil},
		{"without double encoding", []goblade.Option{goblade.WithoutDoubleEncoding()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := mail.NewRenderer(mail.WithLoader(goblade.MemoryLoader(map[string]string{
				"button": `<x-mail::button :url="url">Button</x-mail::button>`,
				"header": `<x-mail::header :url="url">Header</x-mail::header>`,
			})), mail.WithBladeOptions(tt.opts...))
			for _, view := range []string{"button", "header"} {
				t.Run(view, func(t *testing.T) {
					for _, link := range []struct{ raw, href string }{
						{"https://example.test/?a=1&not=2", "https://example.test/?a=1&amp;not=2"},
						{"https://example.test/?a=1&amp;b=2", "https://example.test/?a=1&amp;amp;b=2"},
						{"https&#58;//example.test", "https&amp;#58;//example.test"},
						{"java&#115;cript:", ""},
						{"javascript&#58;alert(1)", ""},
						{"vbscript&#58;", ""},
						{"data&colon;", ""},
						{"java&#9;script:", ""},
					} {
						got, err := r.RenderHTML(t.Context(), view, map[string]any{"url": link.raw})
						if err != nil || !strings.Contains(got, `href="`+link.href+`"`) {
							t.Errorf("link %q: want href %q, got %v in %s", link.raw, link.href, err, got)
						}
					}
				})
			}
		})
	}
}

func TestEffectiveLocaleAndRights(t *testing.T) {
	const defaultRights = "All rights reserved."
	tr, err := translate.New("en", "", translate.MemoryLoader{
		"fr_CA.json": map[string]any{"Body": "Message CA", defaultRights: "Droits CA."},
		"nl.json":    map[string]any{"Body": "Bericht", defaultRights: "Alle rechten voorbehouden."},
		"de.json":    map[string]any{"Body": "Nachricht", defaultRights: "Alle Rechte vorbehalten."},
	})
	if err != nil {
		t.Fatal(err)
	}
	base := []mail.Option{
		mail.WithApplication("Store", "https://example.test", "fr_CA"),
		mail.WithBladeOptions(goblade.WithTranslator(tr)),
		mail.WithLoader(goblade.MemoryLoader(map[string]string{
			"note": `<x-mail::message>{{ __('Body') }}</x-mail::message>`,
		})),
	}
	for _, tt := range []struct {
		name, context, locale, lang, body, rights string
		override                                  *string
	}{
		{"application", "", "", "fr-CA", "Message CA", "Droits CA.", nil},
		{"context", "nl", "", "nl", "Bericht", "Alle rechten voorbehouden.", nil},
		{"render option wins", "nl", "de", "de", "Nachricht", "Alle Rechte vorbehalten.", nil},
		{"literal override", "nl", "", "nl", "Bericht", defaultRights, new(defaultRights)},
		{"empty override", "nl", "", "nl", "Bericht", "", new("")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]mail.Option(nil), base...)
			if tt.override != nil {
				opts = append(opts, mail.WithRights(*tt.override))
			}
			r := mail.NewRenderer(opts...)
			ctx := translate.WithLocale(t.Context(), tt.context)
			h, text, err := r.Render(ctx, "note", nil, mail.BladeOptions(goblade.WithRenderLocale(tt.locale)))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(h, `lang="`+tt.lang+`"`) || !strings.Contains(h, tt.body) || !strings.Contains(text, tt.body) {
				t.Fatalf("expected both channels in %q, got %q and %q", tt.lang, h, text)
			}
			if tt.rights != "" {
				if !strings.Contains(h, tt.rights) || !strings.Contains(text, tt.rights) {
					t.Fatalf("missing rights %q in %q or %q", tt.rights, h, text)
				}
			} else if strings.Contains(h, "rechten") || strings.Contains(text, "rechten") ||
				strings.Contains(h, defaultRights) || strings.Contains(text, defaultRights) {
				t.Fatal("empty override did not suppress the default rights text")
			}
		})
	}
}

func TestMarkdownReferenceAmplificationFastFail(t *testing.T) {
	t.Parallel()
	src := "[a]: https://example.test/" + strings.Repeat("p", 128<<10) + "\n\n" + strings.Repeat("[a] ", 20_000)
	start := time.Now()
	_, err := mail.Markdown(src)
	if !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("expected ErrLimit, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Markdown reference amplification took too long: %v", elapsed)
	}
}

func TestRendererRespectsStricterCallerOutputLimit(t *testing.T) {
	t.Parallel()
	r := mail.NewRenderer(
		mail.WithLoader(goblade.MemoryLoader(map[string]string{
			"big": `<x-mail::message>` + strings.Repeat("hello ", 100) + `</x-mail::message>`,
		})),
		mail.WithBladeOptions(goblade.MaxOutputBytes(64)),
	)
	if _, _, err := r.Render(t.Context(), "big", nil); !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("expected ErrLimit from stricter caller MaxOutputBytes, got %v", err)
	}
}
