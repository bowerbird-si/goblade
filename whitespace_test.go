package goblade

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/testfixture"
)

// Reuse the pinned Laravel output without copying expected bytes. Only the
// PHP variable sigil changes in this fixture family.
func TestLaravelWhitespace(t *testing.T) {
	root := testfixture.Path(t, "../oxblade/conformance", "cases", "whitespace")
	dirs, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		t.Run(d.Name(), func(t *testing.T) {
			dir := filepath.Join(root, d.Name())
			read := func(name string) string {
				t.Helper()
				content, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				return string(content)
			}
			var data map[string]any
			if err := json.Unmarshal([]byte(read("data.json")), &data); err != nil {
				t.Fatal(err)
			}
			for k, x := range data {
				if html, ok := x.(map[string]any); ok {
					if s, ok := html["$html"].(string); ok {
						data[k] = TrustedHTML(s)
					}
				}
			}
			views := map[string]string{"page": strings.ReplaceAll(read("template.blade.php"), "$", "")}
			basedir := filepath.Join(dir, "views")
			if _, err := os.Stat(basedir); err == nil {
				err = filepath.WalkDir(basedir, func(p string, d fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if d.IsDir() || !strings.HasSuffix(p, ".blade.php") {
						return nil
					}
					rel, err := filepath.Rel(dir, p)
					if err != nil {
						return err
					}
					key := strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(rel), "views/"), ".blade.php")
					views[strings.ReplaceAll(key, "/", ".")] = strings.ReplaceAll(read(rel), "$", "")
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			got, err := New(WithLoader(MemoryLoader(views))).Render("page", data)
			want := read("expected.html")
			if err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
		})
	}
}
