package mail

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/testfixture"
	formatstr "github.com/bowerbird-si/laravel-go-format/str"
)

func TestConformance(t *testing.T) {
	file := testfixture.Path(t, "../../oxblade/conformance", "mail", "fixtures.json")
	root := filepath.Dir(file)
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var f struct {
		Markdown map[string]struct{ Input, Expected string }
		Messages map[string]struct {
			HTMLExpected string `json:"html_expected"`
			TextExpected string `json:"text_expected"`
		}
		Texts []struct{ Input, Stripped, Expected string }
	}
	if err := json.Unmarshal(read("fixtures.json"), &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Messages) != 6 || len(f.Markdown) != 10 || len(f.Texts) != 4 {
		t.Fatalf("unexpected fixture counts: %d messages, %d Markdown cases, %d text helpers", len(f.Messages), len(f.Markdown), len(f.Texts))
	}
	ctx := context.Background()
	for name, fixture := range f.Markdown {
		t.Run("markdown/"+name, func(t *testing.T) {
			got, err := Markdown(fixture.Input)
			if err != nil {
				t.Fatal(err)
			}
			checkBytes(t, got.String(), fixture.Expected)
		})
	}
	for i, fixture := range f.Texts {
		t.Run("text-helper", func(t *testing.T) {
			got, err := stripMarkup(fixture.Input)
			if err != nil {
				t.Fatal(err)
			}
			if got != fixture.Stripped {
				t.Errorf("text helper %d: strip got %q, want %q", i, got, fixture.Stripped)
			}
			checkBytes(t, normalizeText(fixture.Input), fixture.Expected)
		})
	}
	data := map[string]any{
		"body":  goblade.TrustedHTML(f.Markdown["body"].Input),
		"title": `Review "Café" & <details>`,
		"url":   "https://example.test/?q=café&view=details#section",
	}
	for name, fixture := range f.Messages {
		t.Run("message/"+name, func(t *testing.T) {
			fs := fstest.MapFS{
				name + ".blade.html": {Data: read("views/" + name + ".blade.html")},
			}
			theme := "default"
			switch name {
			case "custom-theme":
				theme = "custom"
				fs["mail/custom.blade.html"] = &fstest.MapFile{Data: read("views/mail/custom.blade.php")}
			case "message", "published-theme":
				for _, ch := range []string{"html", "text"} {
					fs["vendor/mail/"+ch+"/footer.blade.html"] = &fstest.MapFile{Data: read("overrides/" + ch + "/footer.blade.html")}
				}
				if name == "published-theme" {
					theme = "mail::themes.brand"
					fs["vendor/mail/html/themes/brand.blade.html"] = &fstest.MapFile{Data: read("overrides/html/themes/brand.blade.php")}
				}
			}
			r := NewRenderer(WithFS(fs), WithApplication("Oxblade & Co.", "http://localhost", "en_US"))
			h, txt, err := r.Render(ctx, name, data, Theme(theme))
			if err != nil {
				t.Fatal(err)
			}
			t.Run("html", func(t *testing.T) { checkBytes(t, h, fixture.HTMLExpected) })
			t.Run("text", func(t *testing.T) { checkBytes(t, txt, fixture.TextExpected) })
		})
	}
}

func TestMarkdownDifferential(t *testing.T) {
	inputsFile := testfixture.Path(t, "../../oxblade/conformance", "markdown", "inputs.json")
	root := filepath.Dir(inputsFile)
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var inputs []string
	if err := json.Unmarshal(read("inputs.json"), &inputs); err != nil {
		t.Fatal(err)
	}
	var oracle struct {
		Markdown       []string `json:"markdown"`
		InlineMarkdown []string `json:"inline_markdown"`
		Mail           []string `json:"mail"`
		MailTableCells map[string]struct {
			Input    string `json:"input"`
			Expected string `json:"expected"`
		} `json:"mail_table_cells"`
	}
	if err := json.Unmarshal(read("laravel.json"), &oracle); err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1077 || len(oracle.Markdown) != 1077 || len(oracle.InlineMarkdown) != 1077 || len(oracle.Mail) != 1076 || len(oracle.MailTableCells) != 75 {
		t.Fatalf("unexpected markdown differential counts: inputs=%d markdown=%d inline=%d mail=%d table_cells=%d",
			len(inputs), len(oracle.Markdown), len(oracle.InlineMarkdown), len(oracle.Mail), len(oracle.MailTableCells))
	}
	for i, want := range oracle.Markdown {
		got := formatstr.Markdown(inputs[i])
		if got != want {
			t.Fatalf("markdown[%d] input %q\n got: %q\nwant: %q", i, inputs[i], got, want)
		}
	}
	for i, want := range oracle.InlineMarkdown {
		got := formatstr.InlineMarkdown(inputs[i])
		if got != want {
			t.Fatalf("inline_markdown[%d] input %q\n got: %q\nwant: %q", i, inputs[i], got, want)
		}
	}
	for i, want := range oracle.Mail {
		got, err := Markdown(inputs[i])
		if err != nil {
			t.Fatalf("mail[%d] error: %v", i, err)
		}
		if got.String() != want {
			t.Fatalf("mail[%d] input %q\n got: %q\nwant: %q", i, inputs[i], got.String(), want)
		}
	}
	for name, tc := range oracle.MailTableCells {
		got, err := Markdown(tc.Input)
		if err != nil {
			t.Fatalf("mail_table_cells[%s] error: %v", name, err)
		}
		if got.String() != tc.Expected {
			t.Fatalf("mail_table_cells[%s] input %q\n got: %q\nwant: %q", name, tc.Input, got.String(), tc.Expected)
		}
	}
}

func checkBytes(t *testing.T, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	i := 0
	for i < min(len(got), len(want)) && got[i] == want[i] {
		i++
	}
	gotLine, wantLine := strings.Count(got[:i], "\n")+1, strings.Count(want[:i], "\n")+1
	t.Fatalf("byte %d (lines %d/%d)\n got: %q\nwant: %q", i, gotLine, wantLine, got[max(0, i-35):min(len(got), i+140)], want[max(0, i-35):min(len(want), i+140)])
}
