package migrate

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/check"
)

func TestWholeConstructFallback(t *testing.T) {
	for _, php := range []string{
		"{{ new Example()->value() }}",
		"@php class A { public string $name { get => 'x'; } } @endphp",
		"@php class A { public private(set) string $name; } @endphp",
		"@if (DB::table('rows')->delete())<b>secret</b>@endif",
		"<?php if ($x) { echo 'no'; } ?>",
		"{{ $$variable }}",
	} {
		r, e := Template("views/test.blade.php", "<p>keep</p>\n"+php+"\n<p>end</p>", Config{})
		if e != nil || r.Report.Pending != 1 {
			t.Fatalf("%q: %#v %v", php, r, e)
		}
		if m := r.Report.Markers[0]; m.Line != 2 || m.Column != 1 || m.File != "views/test.blade.php" || m.Snippet != php {
			t.Fatalf("%q: %#v", php, m)
		}
		env := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{"test": r.Template})))
		if got, err := env.Render("test", nil); err != nil || got != "<p>keep</p>\n\n<p>end</p>" {
			t.Fatalf("%q: got %q with %v", php, got, err)
		}
		result, err := check.Check(context.Background(), check.Config{Sources: map[string]string{"test": r.Template}})
		if err != nil || result.Failed {
			t.Fatalf("%q: %v %v", php, result, err)
		}
	}
}

func TestMigrationPreservesMarkupAndInfersModel(t *testing.T) {
	const src = "literal @@@ text\r\n<!-- note -->\n{{-- {{ $ignored }} --}}\n@verbatim {{ $ignored }} @endverbatim\r\n<x-card  :$person title='{{ $person->name }}' />"
	c := Config{Types: map[string]string{"person.name": "string"}}
	r, e := Template("123-example.blade.php", src, c)
	if e != nil || r.Report.Pending != 0 {
		t.Fatalf("%+v %v", r, e)
	}
	const want = "literal @@@ text\r\n<!-- note -->\n{{-- {{ $ignored }} --}}\n@verbatim {{ $ignored }} @endverbatim\r\n<x-card  :person=\"person\" title='{{ person.name }}' />"
	if r.Template != want {
		t.Fatalf("got %q want %q", r.Template, want)
	}
	if _, e := parser.ParseFile(token.NewFileSet(), r.Report.Model, r.Model, parser.AllErrors); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(r.Model, `Name string `) {
		t.Fatal(r.Model)
	}
	if strings.Contains(r.Model, "Ignored") {
		t.Fatal(r.Model)
	}
}

func TestFileConfinement(t *testing.T) {
	root := t.TempDir()
	input, output, foreign := filepath.Join(root, "input"), filepath.Join(root, "out"), filepath.Join(root, "foreign")
	for _, dir := range []string{input, output, foreign} {
		if e := os.Mkdir(dir, 0755); e != nil {
			t.Fatal(e)
		}
	}
	writeTest(t, filepath.Join(foreign, "file.blade.php"), "foreign")
	if e := os.Symlink(filepath.Join(foreign, "file.blade.php"), filepath.Join(input, "escape.blade.php")); e != nil {
		t.Skipf("symlinks unavailable: %v", e)
	}
	if _, e := Run(context.Background(), Options{Source: input, Out: output}); e == nil {
		t.Fatal("source symlink accepted")
	}
	if e := os.Remove(filepath.Join(input, "escape.blade.php")); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(input, "sub"), 0755); e != nil {
		t.Fatal(e)
	}
	writeTest(t, filepath.Join(input, "sub", "a.blade.php"), "inside")
	if e := os.Symlink(foreign, filepath.Join(output, "sub")); e != nil {
		t.Fatal(e)
	}
	if _, e := Run(context.Background(), Options{Source: input, Out: output}); e == nil {
		t.Fatal("escaping destination accepted")
	}
	if _, e := os.Stat(filepath.Join(foreign, "a.blade.html")); !os.IsNotExist(e) {
		t.Fatalf("destination escaped: %v", e)
	}
	if _, e := Template("large.blade.php", strings.Repeat("x", MaxSourceBytes+1), Config{}); e == nil {
		t.Fatal("oversized input accepted")
	}
}

func TestReplayPreservesEditsAndConflicts(t *testing.T) {
	if _, e := exec.LookPath("git"); e != nil {
		t.Skip("Git unavailable")
	}
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	orig := filepath.Join(repo, "views")
	out := filepath.Join(root, "go")
	if e := os.MkdirAll(orig, 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(out, 0755); e != nil {
		t.Fatal(e)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.test")
		b, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("git %v: %s: %v", args, b, e)
		}
		return strings.TrimSpace(string(b))
	}
	git("init", "-q")
	writeTest(t, filepath.Join(orig, "merge.blade.php"), "<h1>old title</h1>\na\nb\nc\nd\n<p>old note</p>\n")
	writeTest(t, filepath.Join(orig, "conflict.blade.php"), "<p>old</p>\n")
	writeTest(t, filepath.Join(orig, "delete.blade.php"), "delete\n")
	git("add", ".")
	git("commit", "-qm", "old")
	first := git("rev-parse", "HEAD")
	writeTest(t, filepath.Join(orig, "merge.blade.php"), "<h1>new title</h1>\na\nb\nc\nd\n<p>old note</p>\n")
	writeTest(t, filepath.Join(orig, "conflict.blade.php"), "<p>upstream</p>\n")
	git("rm", "-q", "views/delete.blade.php")
	writeTest(t, filepath.Join(orig, "new.blade.php"), "new\n")
	git("add", ".")
	git("commit", "-qm", "new")
	writeTest(t, filepath.Join(out, "merge.blade.html"), "<h1>old title</h1>\na\nb\nc\nd\n<p>my note</p>\n")
	writeTest(t, filepath.Join(out, "conflict.blade.html"), "<p>manual</p>\n")
	writeTest(t, filepath.Join(out, "delete.blade.html"), "delete\n")
	r, e := Run(context.Background(), Options{Source: orig, Out: out, Diff: first + "..HEAD"})
	if !errors.Is(e, ErrConflicts) || r.Conflicts != 1 || len(r.Files) != 4 {
		t.Fatalf("%+v %v", r, e)
	}
	for file, want := range map[string]string{
		"merge.blade.html":    "<h1>new title</h1>\na\nb\nc\nd\n<p>my note</p>\n",
		"conflict.blade.html": "<p>manual</p>\n",
		"new.blade.html":      "new\n",
	} {
		b, e := os.ReadFile(filepath.Join(out, file))
		if e != nil || string(b) != want {
			t.Fatalf("%s: %q %v", file, b, e)
		}
	}
	if _, e := os.Stat(filepath.Join(out, "delete.blade.html")); !os.IsNotExist(e) {
		t.Fatalf("deleted path still present: %v", e)
	}
}

func writeTest(t *testing.T, path, text string) {
	t.Helper()
	if e := os.WriteFile(path, []byte(text), 0644); e != nil {
		t.Fatal(e)
	}
}

func TestRawGuardDoesNotExposeMarkup(t *testing.T) {
	for _, raw := range []string{
		"<?php $a = 'x'; if ($guard): // note ?>guarded<?php endif; ?>",
		"<?php if ($guard) { ?>guarded<?php } ?>",
	} {
		r, err := Template("page.blade.php", "prefix"+raw, Config{})
		if err != nil || r.Report.Pending != 1 || r.Report.Markers[0].Snippet != raw {
			t.Fatalf("unsafe partial migration: %+v, %v", r, err)
		}
		env := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{"page": r.Template})))
		if got, err := env.Render("page", nil); err != nil || got != "prefix" {
			t.Fatalf("guarded region leaked: %q, %v", got, err)
		}
	}
}

func TestStaticRawPHPAndWhitespace(t *testing.T) {
	r, err := Template("page.blade.php", "a<?= 42 ?>\r\nb<?php echo 'c'; ?>\nd", Config{})
	if err != nil || r.Report.Pending != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	env := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{"page": r.Template})))
	const want = "a42bcd"
	if got, err := env.Render("page", nil); err != nil || got != want {
		t.Fatalf("got %q (%v), want %q; from %q", got, err, want, r.Template)
	}
}

func TestRunSingleFile(t *testing.T) {
	srcDir := t.TempDir()
	outDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "welcome.blade.php")
	if err := os.WriteFile(srcFile, []byte(`Hello {{ $name }}`), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := Run(t.Context(), Options{Source: srcFile, Out: outDir})
	if err != nil {
		t.Fatalf("single-file migrate failed: %v", err)
	}
	if len(report.Files) != 1 || report.Files[0].Pending != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	got, err := os.ReadFile(filepath.Join(outDir, "welcome.blade.html"))
	if err != nil || string(got) != `Hello {{ php.blade_echo(name) }}` {
		t.Fatalf("got %q (%v), want Hello {{ php.blade_echo(name) }}", string(got), err)
	}
}
