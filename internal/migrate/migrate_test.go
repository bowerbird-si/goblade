package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/check"
)

func TestWholeConstructFallback(t *testing.T) {
	for _, php := range []string{
		"{{ new Example()->value() }}",
		"@widget(new Example()->label())",
		"@widget(new Foo())",
		"@widget(Foo::bar())",
		"@widget(fn () => 1)",
		"@if (DB::table('rows')->delete())<b>secret</b>@endif",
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
		"<?php if ($guard) { return; } ?>guarded",
		"<?php if ($guard) exit; ?>guarded",
		"<?php if ($guard) die(); ?>guarded",
		"<?php if ($guard) throw new Exception(); ?>guarded",
		"<?php if ($$guard) return; ?>guarded",
		"<?php if ($x) { echo 'no'; } ?>unproven",
		"@php if ($guard) return; @endphp guarded",
		"@php class A { public string $name { get => 'x'; } } @endphp unproven",
		"@php class A { public private(set) string $name; } @endphp unproven",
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

func TestLiteralUnknownDirectiveStaysLiteral(t *testing.T) {
	const source = `@widget('new Example()->label()', 2, true) @other()`
	r, err := Template("page.blade.php", source, Config{})
	if err != nil || r.Report.Pending != 0 || r.Template != source {
		t.Fatalf("%+v, %v", r, err)
	}
}

func TestMigratedRawEchoChecksTrust(t *testing.T) {
	for _, src := range []string{
		`{!! $user->attributes !!}`, `{!! $slot->title !!}`, `<?= $user->attributes ?>`,
		`{!! $user->attributes() !!}`, `@php($slot = $name){!! $slot !!}`,
		`<x-box title="{!! $slot->title !!}" />`, `<x-box {!! $user->attributes !!} />`,
	} {
		r, err := Template("page.blade.php", src, Config{})
		if err != nil || r.Report.Pending != 1 {
			t.Fatalf("%s: %+v, %v", src, r, err)
		}
	}
	const escaped = `{{ $user->attributes }}`
	r, err := Template("page.blade.php", escaped, Config{})
	if err != nil || r.Report.Pending != 0 {
		t.Fatalf("%+v, %v", r, err)
	}
	if got, err := renderMigrated(r.Template, map[string]any{"user": map[string]string{"attributes": "<i>x</i>"}}); err != nil || got != "&lt;i&gt;x&lt;/i&gt;" {
		t.Fatalf("escaped member: %q, %v", got, err)
	}
	for _, tc := range []struct {
		source, key string
		cfg         Config
	}{
		{`{!! $slot !!}`, "slot", Config{}},
		{`{!! $attributes !!}`, "attributes", Config{}},
		{`<?= $markup ?>`, "markup", Config{Types: map[string]string{"markup": "html"}}},
	} {
		r, err := Template("page.blade.php", tc.source, tc.cfg)
		if err != nil || r.Report.Pending != 0 {
			t.Fatalf("%+v, %v", r, err)
		}
		if got, err := renderMigrated(r.Template, map[string]any{tc.key: "<i>x</i>"}); err == nil || got != "" {
			t.Fatalf("untrusted %s rendered %q, %v", tc.key, got, err)
		}
		if got, err := renderMigrated(r.Template, map[string]any{tc.key: goblade.TrustedHTML("<i>x</i>")}); err != nil || got != "<i>x</i>" {
			t.Fatalf("trusted %s rendered %q, %v", tc.key, got, err)
		}
	}
}

func TestMigratedRawEchoPreservesComponentValues(t *testing.T) {
	r, err := Template("components/frame.blade.php", `<div {!! $attributes !!}>{!! $slot !!}</div>`, Config{})
	if err != nil || r.Report.Pending != 0 {
		t.Fatalf("%+v, %v", r, err)
	}
	views := map[string]string{
		"page":             `<x-frame class="example"><i>body</i></x-frame>`,
		"components.frame": r.Template,
	}
	env := goblade.New(goblade.WithLoader(goblade.MemoryLoader(views)))
	if got, err := env.Render("page", nil); err != nil || got != `<div class="example"><i>body</i></div>` {
		t.Fatalf("got %q, %v", got, err)
	}
	checks, err := check.Check(t.Context(), check.Config{Sources: views})
	if err != nil || checks.Failed {
		t.Fatalf("checker rejected trusted components: %v, %v", checks.Diagnostics, err)
	}
}

func renderMigrated(src string, data map[string]any) (string, error) {
	env := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{"page": src})))
	return env.Render("page", data)
}

func TestStrictPHPArithmeticAndArrayComparison(t *testing.T) {
	type comparison struct {
		expr, want string
	}
	cases := []comparison{
		{`('2' + 1) === 3`, "true"},
		{`(" 002 " + 1) === 3`, "true"},
		{`('2.0' + 1) === 3.0`, "true"},
		{`[1,2] === [1,2]`, "true"},
		{`[1,2] === [2,1]`, "false"},
		{`['1',2] === [1,2]`, "false"},
		{`[0 => 1, 1 => 2] === [1,2]`, "true"},
		{`['a' => [1], 'b' => 2] === ['a' => [1], 'b' => 2]`, "true"},
		{`['a' => 1, 'b' => 2] === ['b' => 2, 'a' => 1]`, "false"},
	}
	// The lowered Go-first expressions materialize integer literals as native ints.
	if strconv.IntSize == 64 {
		cases = append(cases,
			comparison{`(9223372036854775806 + 1) === 9223372036854775807`, "true"},
			comparison{`(9223372036854775807 + 1) === 9223372036854775808.0`, "true"},
			comparison{`(-9223372036854775807 - 2) === -9223372036854775808.0`, "true"},
			comparison{`(4611686018427387904 * 2) === 9223372036854775808.0`, "true"},
		)
	}
	for _, tc := range cases {
		t.Run(tc.expr, func(t *testing.T) {
			r, err := Template("page.blade.php", "@if("+tc.expr+") true @else false @endif", Config{})
			if err != nil || r.Report.Pending != 0 {
				t.Fatalf("%+v, %v", r, err)
			}
			if got, err := renderMigrated(r.Template, nil); err != nil || strings.TrimSpace(got) != tc.want {
				t.Fatalf("%s: got %q, %v", r.Template, got, err)
			}
		})
	}
}

func TestStrictPHPComparisonRejectsCycles(t *testing.T) {
	r, err := Template("page.blade.php", `@if($a === $b) yes @endif`, Config{})
	if err != nil || r.Report.Pending != 0 {
		t.Fatalf("%+v, %v", r, err)
	}
	cycle := map[string]any{}
	cycle["self"] = cycle
	if got, err := renderMigrated(r.Template, map[string]any{"a": cycle, "b": cycle}); err == nil || !strings.Contains(err.Error(), "cycle") || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
	shared := []any{1}
	dag := []any{shared, shared}
	if got, err := renderMigrated(r.Template, map[string]any{"a": dag, "b": dag}); err != nil || strings.TrimSpace(got) != "yes" {
		t.Fatalf("acyclic shared child: got %q, %v", got, err)
	}
}

func TestMigrationScaleAndUnicodeColumns(t *testing.T) {
	const count = 12_000
	const pending = `é{{ new A() }}`
	var src strings.Builder
	src.WriteString(strings.Repeat(pending, count))
	for i := range count {
		fmt.Fprintf(&src, "{{ $data->branch%d->leaf }}", i)
	}
	r, err := Template("page.blade.php", src.String(), Config{})
	if err != nil || r.Report.Pending != count {
		t.Fatalf("pending=%d, %v", r.Report.Pending, err)
	}
	m := r.Report.Markers[count-1]
	if want := (count-1)*(len(pending)-1) + 2; m.Line != 1 || m.Column != want {
		t.Fatalf("last marker %d:%d, want 1:%d", m.Line, m.Column, want)
	}
	if got := strings.Count(r.Model, "`blade:\"leaf\"`"); got != count {
		t.Fatalf("want %d model leaves, got %d", count, got)
	}
}

func TestStarterModelTypeCollision(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeTest(t, filepath.Join(src, "a-b.blade.php"), `{{ $one }}`)
	writeTest(t, filepath.Join(src, "a_b.blade.php"), `{{ $two }}`)
	for range 2 {
		r, err := Run(t.Context(), Options{Source: src, Out: dst})
		if err != nil || len(r.Files) != 2 {
			t.Fatalf("%+v, %v", r, err)
		}
		fset := token.NewFileSet()
		var files []*ast.File
		for i, file := range r.Files {
			f, err := parser.ParseFile(fset, filepath.Join(dst, file.Model), nil, parser.AllErrors)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"ABBladeModel", "ABBladeModel2"}[i]
			if got := f.Decls[0].(*ast.GenDecl).Specs[0].(*ast.TypeSpec).Name.Name; got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
			files = append(files, f)
		}
		if _, err := new(types.Config).Check("views", fset, files, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHeredocPreservesEscapedDoubleQuote(t *testing.T) {
	const src = "return ['heredoc' => <<<TEXT\n" + `say \"hello\"\nnow` + "\nTEXT, 'quoted' => \"say \\\"hello\\\"\\nnow\"];"
	input, output := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(input, "en"), 0755); err != nil {
		t.Fatal(err)
	}
	writeTest(t, filepath.Join(input, "en", "messages.php"), "<?php "+src)
	if err := Lang(t.Context(), input, output); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(output, "en", "messages.json"))
	if err != nil {
		t.Fatal(err)
	}
	var messages map[string]string
	if err := json.Unmarshal(got, &messages); err != nil {
		t.Fatal(err)
	}
	if messages["heredoc"] != "say \\\"hello\\\"\nnow" || messages["quoted"] != "say \"hello\"\nnow" {
		t.Fatalf("decoded %#v", messages)
	}
}

func TestRootSymlinksRejectedBeforeTraversal(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "source"), filepath.Join(root, "output")
	for _, dir := range []string{src, dst} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(src, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, opts := range []Options{
		{Source: alias, Out: dst, Diff: "HEAD..HEAD"},
		{Source: src, Out: alias, Diff: "HEAD..HEAD"},
		{Source: src, Out: filepath.Join(alias, "new"), Diff: "HEAD..HEAD"},
	} {
		if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("migrate %+v: %v", opts, err)
		}
		if err := Lang(t.Context(), opts.Source, opts.Out); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("lang %+v: %v", opts, err)
		}
	}
	if _, err := os.Stat(filepath.Join(src, "new")); !os.IsNotExist(err) {
		t.Fatalf("destination under symlink was created: %v", err)
	}
}

func TestEchoEarlyExitAndQualifiedExitSuppressSuffix(t *testing.T) {
	for _, tc := range []struct {
		name, src string
	}{
		{"echo exit", `{{ exit(1) }}<p>secret</p>`},
		{"echo qualified exit", `{{ \exit(1) }}<p>secret</p>`},
		{"short echo qualified die", `<?= \die("no") ?><p>secret</p>`},
		{"attr echo qualified exit", `<x-card title="{{ \exit(1) }}" /><p>secret</p>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Template("page.blade.php", tc.src, Config{})
			if err != nil || r.Report.Pending == 0 {
				t.Fatalf("%+v, %v", r, err)
			}
			if strings.Contains(r.Template, "secret") {
				t.Fatalf("following markup survived early exit: %q", r.Template)
			}
		})
	}
}

func TestUnknownDirectiveInAttributeAndArrayLiteral(t *testing.T) {
	r, err := Template("page.blade.php", `<x-card title="@widget(new Example()->label())" />`, Config{})
	if err != nil || r.Report.Pending == 0 {
		t.Fatalf("expected pending marker for PHP in attribute directive: %+v, %v", r, err)
	}
	if strings.Contains(r.Template, "new Example()") {
		t.Fatalf("PHP expression survived verbatim in attribute: %q", r.Template)
	}
	for _, src := range []string{
		`@widget(['a' => 1])`,
		`<x-card title="@widget(['a' => 1])" />`,
	} {
		r, err := Template("page.blade.php", src, Config{})
		if err != nil || r.Report.Pending != 0 || r.Template != src {
			t.Fatalf("%q: got %q pending=%d err=%v", src, r.Template, r.Report.Pending, err)
		}
	}
}

func TestIncrementalStarterModelTypeCollision(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeTest(t, filepath.Join(src, "a_b.blade.php"), `{{ $two }}`)
	if _, err := Run(t.Context(), Options{Source: src, Out: dst}); err != nil {
		t.Fatal(err)
	}
	writeTest(t, filepath.Join(src, "a-b.blade.php"), `{{ $one }}`)
	r, err := Run(t.Context(), Options{Source: src, Out: dst})
	if err != nil || len(r.Files) != 2 {
		t.Fatalf("%+v, %v", r, err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	seen := map[string]bool{}
	for _, file := range r.Files {
		f, err := parser.ParseFile(fset, filepath.Join(dst, file.Model), nil, parser.AllErrors)
		if err != nil {
			t.Fatal(err)
		}
		name := f.Decls[0].(*ast.GenDecl).Specs[0].(*ast.TypeSpec).Name.Name
		if seen[name] {
			t.Fatalf("duplicate model type %q", name)
		}
		seen[name] = true
		files = append(files, f)
	}
	if _, err := new(types.Config).Check("views", fset, files, nil); err != nil {
		t.Fatal(err)
	}
}

func TestLoopAndNullMigrationSoundness(t *testing.T) {
	// Nullable local reassigned inside a loop must not fold $n === null to !isset(nil).
	r, err := Template("nullable.blade.php", `@php($n = null)@foreach([1, 2] as $i){{ $n === null ? 1 : 0 }}@php($n = $i)@endforeach`, Config{})
	if err != nil || r.Report.Pending != 0 {
		t.Fatalf("nullable loop: %+v, %v", r, err)
	}
	if strings.Contains(r.Template, "isset(nil)") {
		t.Fatalf("folded nullable local to nil: %q", r.Template)
	}

	// Escaped or mutated PHP loop counters and aliased foreach vars must be marked pending.
	for _, tc := range []struct {
		name, src string
	}{
		{"for counter reused", `@php($i = 8)@for($i = 0; $i < 2; $i++)@endfor{{ $i }}`},
		{"for body mutated", `@php($i = 8)@for($i = 0; $i < 2; $i++){{ $i }}@php($i = "a")@endfor|{{ $i }}`},
		{"foreach alias", `@foreach([6, 7] as $i => $i){{ $i }}@endforeach`},
		{"foreach escaped key", `@foreach([3 => 'x'] as $k => $v)@endforeach{{ $k }}`},
		{"data_get wildcard", `{{ data_get($rows, ['*.name']) }}`},
		{"data_get collection default", `{{ data_get([], 'missing', collect([])) }}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Template("page.blade.php", tc.src, Config{})
			if err != nil || res.Report.Pending == 0 {
				t.Fatalf("expected pending marker for %s: got %q pending=%d err=%v", tc.name, res.Template, res.Report.Pending, err)
			}
		})
	}
}
