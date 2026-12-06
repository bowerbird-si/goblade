package mail_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/mail"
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
