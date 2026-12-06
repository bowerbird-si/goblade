package translate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/translate"
)

func TestDictionaryAndLocale(t *testing.T) {
	messages := map[string]any{
		"welcome": "Bonjour, :Name", "items": "un|plusieurs", "nested": []any{"zéro", "un"},
		"exact.key": nil, "exact": map[string]any{"key": "should not win"},
	}
	tr, err := translate.New("en", "en", translate.MemoryLoader{
		"en.json":                         map[string]any{"Welcome": "Welcome!"},
		"en/messages.json":                map[string]any{"fallback": "English"},
		"fr.json":                         map[string]any{"Welcome": "Bienvenue"},
		"fr/messages.json":                messages,
		"vendor/shop/fr/messages.json":    map[string]any{"checkout": "Payer"},
		"vendor/shop/fr_CA/messages.json": map[string]any{"regional": "Régional"},
	})
	if err != nil {
		t.Fatal(err)
	}
	messages["welcome"] = "mutated"
	ctx := translate.WithLocale(t.Context(), "fr_CA")
	if translate.LocaleFromContext(ctx) != "fr_CA" || translate.LocaleFromContext(t.Context()) != "" {
		t.Fatal("locale context lost")
	}
	for key, want := range map[string]string{
		"Welcome": "Welcome", "messages.welcome": "Bonjour, Guest", "messages.fallback": "English",
		"messages.nested.1": "un", "messages.nested.01": "messages.nested.01",
		"messages.exact.key": "messages.exact.key", "shop::messages.checkout": "Payer",
		"shop::messages.regional": "Régional",
	} {
		got, err := tr.Get(ctx, key, []translate.Replacement{{Key: "name", Value: "guest"}}, "")
		if err != nil || got != want {
			t.Errorf("Get(%q) = %q, %v; want %q", key, got, err, want)
		}
	}
	got, err := tr.Choice(ctx, "messages.items", 0, nil, "")
	if err != nil || got != "un" {
		t.Errorf("prefix plural rule = %q, %v; want un", got, err)
	}
	has, err := tr.Has(ctx, "messages.welcome", "")
	if err != nil || !has {
		t.Errorf("Has = %t, %v; want true", has, err)
	}
	has, err = tr.HasForLocale(ctx, "messages.welcome", "")
	if err != nil || has {
		t.Errorf("HasForLocale = %t, %v; want false", has, err)
	}
	v, err := tr.GetValue(ctx, "messages.nested", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	list := v.([]any)
	list[1] = "changed"
	got, err = tr.Get(ctx, "messages.nested.1", nil, "")
	if err != nil || got != "un" {
		t.Fatalf("GetValue returned aliased data: %q, %v", got, err)
	}
}

func TestDirectoryConfinementAndLimits(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "lang")
	if err := os.MkdirAll(filepath.Join(root, "en"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "en", "messages.json"), `{"ok":"local"}`)
	outside := filepath.Join(parent, "secret.json")
	write(outside, `{"private":"outside"}`)
	if err := os.Symlink(outside, filepath.Join(root, "en", "escape.json")); err != nil {
		t.Logf("symlink not available: %v", err)
	}
	if err := os.Symlink(parent, filepath.Join(root, "outside")); err != nil {
		t.Logf("directory symlink not available: %v", err)
	}
	tr, err := translate.LoadDir(root, "en", "")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"messages.ok": "local", "escape.private": "escape.private", "../secret.private": "../secret.private"} {
		got, err := tr.Get(t.Context(), key, nil, "")
		if err != nil || got != want {
			t.Errorf("Get(%q) = %q, %v; want %q", key, got, err, want)
		}
	}
	bad := filepath.Join(root, "en", "oversize.json")
	write(bad, strings.Repeat(" ", 2<<20+1))
	if _, err := translate.LoadDir(root, "en", ""); err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Fatalf("oversize source error = %v", err)
	}
	write(bad, `{} {}`)
	if _, err := translate.LoadDir(root, "en", ""); err == nil || !strings.Contains(err.Error(), "trailing data") {
		t.Fatalf("trailing data error = %v", err)
	}
	if _, err := translate.New("en", "", translate.MemoryLoader{"../escape.json": map[string]any{}}); err == nil {
		t.Fatal("memory loader accepted traversal")
	}
}
