package conformance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/testfixture"
	"github.com/bowerbird-si/goblade/translate"
)

type fixture struct {
	id, dir string
	sources map[string]string // relative Go candidate path -> logical view name
}

type outcome struct {
	executed, html, expectedError, adapter, m5, diverged int
}

func TestConformance(t *testing.T) {
	root := testfixture.Path(t, "../../oxblade/conformance", "cases")
	cases := discoverCases(t, root)
	exceptions := readManifest(t, "divergences.toml")
	for id := range exceptions {
		if _, ok := cases[id]; !ok {
			t.Errorf("manifest entry %q has no oracle case", id)
		}
	}
	overlays := findOverlays(t, cases, exceptions)
	if t.Failed() {
		return
	}

	var n outcome
	t.Cleanup(func() {
		t.Logf("conformance: discovered=%d selected=%d executed=%d byte-identical=%d expected-errors=%d adapter=%d deferred-M3=0 deferred-M5=%d diverged=%d failed=%d",
			len(cases), n.executed+n.m5+n.diverged, n.executed, n.html, n.expectedError,
			n.adapter, n.m5, n.diverged, n.executed-n.html-n.expectedError)
	})
	for id, c := range sortedCases(cases) {
		t.Run(id, func(t *testing.T) {
			if x, ok := exceptions[id]; ok {
				switch x.milestone {
				case "M5":
					n.m5++
				default:
					n.diverged++
				}
				t.Skipf("%s %s: %s", x.status, x.milestone, x.reason)
			}
			n.executed++
			if laravelCase(id) {
				n.adapter++
			}
			if checkFixture(t, c, overlays[id]) {
				n.expectedError++
			} else {
				n.html++
			}
		})
	}
}

func sortedCases(cases map[string]fixture) func(func(string, fixture) bool) {
	return func(yield func(string, fixture) bool) {
		for _, id := range sortedKeys(cases) {
			if !yield(id, cases[id]) {
				return
			}
		}
	}
}

func discoverCases(t *testing.T, root string) map[string]fixture {
	t.Helper()
	cases := make(map[string]fixture)
	for _, group := range readDir(t, root) {
		groupDir := filepath.Join(root, group.Name())
		if !group.IsDir() {
			t.Fatalf("not a fixture group: %s", groupDir)
		}
		children := readDir(t, groupDir)
		if len(children) == 0 {
			t.Fatalf("empty fixture group: %s", groupDir)
		}
		for _, child := range children {
			id := group.Name() + "/" + child.Name()
			dir := filepath.Join(groupDir, child.Name())
			if !child.IsDir() {
				t.Fatalf("not a fixture case: %s", dir)
			}
			c := fixture{id: id, dir: dir, sources: map[string]string{"template.blade.html": "template"}}
			for _, name := range []string{"template.blade.php", "template.blade.html", "data.json", "expected.html"} {
				mustBeFile(t, filepath.Join(dir, name))
			}
			for rel := range walkFiles(t, filepath.Join(dir, "views"), true) {
				stem, ok := strings.CutSuffix(rel, ".blade.html")
				if !ok {
					if !strings.HasSuffix(rel, ".blade.php") {
						t.Fatalf("%s: unexpected view file %q", id, rel)
					}
					mustBeFile(t, filepath.Join(dir, "views", strings.TrimSuffix(rel, ".blade.php")+".blade.html"))
					continue
				}
				mustBeFile(t, filepath.Join(dir, "views", stem+".blade.php"))
				view := strings.ReplaceAll(stem, "/", ".")
				c.sources["views/"+rel] = view
				if err := goblade.ValidateViewName(view); err != nil {
					t.Fatalf("%s: %v", id, err)
				}
			}
			cases[id] = c
		}
	}
	if len(cases) == 0 {
		t.Fatal("oracle corpus contains no cases")
	}
	return cases
}

func findOverlays(t *testing.T, cases map[string]fixture, exceptions map[string]exception) map[string]map[string]string {
	t.Helper()
	out := make(map[string]map[string]string)
	for name, file := range walkFiles(t, "overlays", true) {
		parts := strings.SplitN(name, "/", 3)
		if len(parts) != 3 {
			t.Errorf("orphan overlay %q", name)
			continue
		}
		id := parts[0] + "/" + parts[1]
		c, ok := cases[id]
		if !ok || c.sources[parts[2]] == "" {
			t.Errorf("overlay %q has no matching oracle source", name)
			continue
		}
		// Deferred cases do not have a Go render yet.
		if exceptions[id].status == "deferred" {
			t.Errorf("overlay %q belongs to a deferred case", name)
			continue
		}
		if out[id] == nil {
			out[id] = make(map[string]string)
		}
		out[id][parts[2]] = file
	}
	return out
}

func checkFixture(t *testing.T, c fixture, overlays map[string]string) (expectedError bool) {
	t.Helper()
	views := fixtureViews(t, c, overlays)
	setup := readSetup(t, c.dir)
	want := readFile(t, filepath.Join(c.dir, "expected.html"))
	data := readData(t, c, setup)
	var got string
	var err error
	if laravelCase(c.id) {
		got, err = renderLaravelFixture(t, c, views, data, setup)
	} else {
		got, err = renderFixture(views, data, setup)
	}
	if setup.ExpectedError != "" {
		if len(want) != 0 {
			t.Fatal("expected_error requires empty expected.html")
		}
		if got != "" || errorClass(err) != setup.ExpectedError {
			t.Fatalf("want %s with no output, got %q and %v", setup.ExpectedError, got, err)
		}
		return true
	}
	// expected_render_error describes Oxblade's own behavior, not the Laravel
	// oracle. Unless explicitly diverged, compare Laravel's HTML in this case.
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !bytes.Equal([]byte(got), want) {
		i := commonPrefix(got, string(want))
		t.Fatalf("byte %d: want %q (%d bytes total), got %q (%d bytes total)", i,
			want[max(0, i-20):min(len(want), i+70)], len(want), got[max(0, i-20):min(len(got), i+70)], len(got))
	}
	return false
}

func fixtureViews(t *testing.T, c fixture, overlays map[string]string) map[string]string {
	t.Helper()
	views := make(map[string]string)
	for rel, key := range c.sources {
		name := overlays[rel]
		if name == "" {
			name = filepath.Join(c.dir, rel)
		}
		src := readFile(t, name)
		if !utf8.Valid(src) {
			t.Fatalf("%s is not UTF-8", name)
		}
		if _, duplicate := views[key]; duplicate {
			t.Fatalf("multiple fixture views resolve to %q", key)
		}
		views[key] = string(src)
	}
	return views
}

func commonPrefix(a, b string) int {
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	return i
}

func readDir(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustBeFile(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.Mode().IsRegular() {
		t.Fatalf("not a regular file: %s", path)
	}
}

func walkFiles(t *testing.T, root string, optional bool) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			if name == root && optional && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() {
			if !d.Type().IsRegular() || root == name {
				return fmt.Errorf("unexpected file type: %s", name)
			}
			rel, err := filepath.Rel(root, name)
			if err != nil {
				return err
			}
			files[filepath.ToSlash(rel)] = name
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

type fixtureSetup struct {
	ExpectedError       string `json:"expected_error"`
	ExpectedRenderError string `json:"expected_render_error"`
	ExpectedWarnings    []struct {
		Level   int
		Message string
	} `json:"expected_warnings"`
	Fragment           *string
	FragmentIf         *bool `json:"fragment_if"`
	Fragments          json.RawMessage
	DoubleEncode       *bool `json:"double_encode"`
	Sections           bool
	SharedSectionViews []string `json:"shared_section_views"`
	PrependLocations   []string `json:"prepend_locations"`
	Register           string
	Session            map[string]any
	OldInput           map[string]any `json:"old_input"`
	Context            map[string]any
	User               *oracleUser
	Abilities          map[string]bool
	Environment        string
	URL                string
	Vite               string
	Translation        *struct{ Locale, Fallback string }
	translator         *translate.Translator
	prependedViews     []map[string]string
}

func readSetup(t *testing.T, dir string) (out fixtureSetup) {
	t.Helper()
	name := filepath.Join(dir, "setup.json")
	raw, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return out
	}
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		err = json.Unmarshal(raw, &out)
	} else {
		err = errors.New("setup must be a JSON object")
	}
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if out.ExpectedError != "" && out.ExpectedRenderError != "" {
		t.Fatal("conflicting expected errors")
	}
	if len(out.ExpectedWarnings) > 0 && out.ExpectedError != "ErrorException" {
		for _, w := range out.ExpectedWarnings {
			if w.Level != 8192 { // PHP E_DEPRECATED warnings do not fail rendering.
				t.Fatal("no Goblade equivalent for expected PHP warnings")
			}
		}
	}
	// The PHP fixture runner substitutes the case's lang/ directory.
	// Missing and nested translation fixtures intentionally have no dictionary.
	if out.Translation != nil {
		lang := filepath.Join(dir, "lang")
		tr, err := translate.LoadDir(lang, defaultLocale(out.Translation.Locale), defaultLocale(out.Translation.Fallback))
		if err != nil {
			t.Fatal(err)
		}
		out.translator = tr
	}
	for _, loc := range out.PrependLocations {
		locDir := filepath.Join(dir, loc)
		locViews := make(map[string]string)
		for rel, file := range walkFiles(t, locDir, false) {
			stem, ok := strings.CutSuffix(rel, ".blade.html")
			if !ok {
				continue
			}
			view := strings.ReplaceAll(stem, "/", ".")
			src := readFile(t, file)
			if !utf8.Valid(src) {
				t.Fatalf("%s is not UTF-8", file)
			}
			locViews[view] = string(src)
		}
		out.prependedViews = append(out.prependedViews, locViews)
	}
	return out
}

func defaultLocale(locale string) string {
	if locale == "" {
		return "en"
	}
	return locale
}
