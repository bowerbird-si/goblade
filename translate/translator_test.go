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

func TestStandaloneTranslationLimits(t *testing.T) {
	// Each leaf fits individually but the third cannot fit the collection's
	// remaining output allowance. Standalone Get and Choice also cap output.
	const pattern = ":value:value:value"
	pairs := []translate.Replacement{{Key: "value", Value: strings.Repeat("x", 1<<20)}}
	var deep any = "leaf"
	for range 150 {
		deep = map[string]any{"child": []any{deep}}
	}
	large := make([]any, 100_001)
	tr, err := translate.New("en", "", translate.MemoryLoader{
		"en/messages.json": map[string]any{
			"nested":   []any{pattern, map[string]any{"leaf": pattern}, pattern},
			"deep":     deep,
			"large":    large,
			"expanded": strings.Repeat(":value", 9),
			"choice":   "one|" + strings.Repeat(":value", 9),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tr.Get(t.Context(), "messages.nested.0", pairs, ""); err != nil || len(got) != 3<<20 {
		t.Fatalf("individual leaf: %d bytes, %v", len(got), err)
	}
	for _, tt := range []struct{ key, limit string }{
		{"nested", "output bytes"}, {"deep", "data depth"}, {"large", "expansion"},
	} {
		got, err := tr.GetValue(t.Context(), "messages."+tt.key, pairs, "")
		if got != nil || err == nil || !strings.Contains(err.Error(), tt.limit+" limit") {
			t.Errorf("%s: got value of type %T and error %v, want nil and %s limit", tt.key, got, err, tt.limit)
		}
	}
	got, err := tr.Get(t.Context(), "messages.expanded", pairs, "")
	if got != "" || err == nil || !strings.Contains(err.Error(), "output bytes limit") {
		t.Errorf("Get: got %d bytes and %v, want output byte limit", len(got), err)
	}
	got, err = tr.Choice(t.Context(), "messages.choice", 2, pairs, "")
	if got != "" || err == nil || !strings.Contains(err.Error(), "output bytes limit") {
		t.Errorf("Choice: got %d bytes and %v, want output byte limit", len(got), err)
	}
}

func TestChoicePreservesNumericStringCount(t *testing.T) {
	tr, err := translate.New("en", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		count any
		want  string
	}{
		{"02", "02 items"},
		{[]string{"a", "b"}, "2 items"},
	} {
		got, err := tr.Choice(t.Context(), "{1} :count item|{2} :count items|[3,*] many", tt.count, nil, "")
		if err != nil || got != tt.want {
			t.Errorf("Choice for %v = %q, %v; want %q", tt.count, got, err, tt.want)
		}
	}
}
