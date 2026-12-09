package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/check"
)

func TestCheckCLI(t *testing.T) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", fmt.Sprintf("module example.test/views\n\ngo 1.27\n\nrequire github.com/bowerbird-si/goblade v0.0.0\nreplace github.com/bowerbird-si/goblade => %q\n", repo))
	write("handler.go", `package app
import blade "github.com/bowerbird-si/goblade"
type User struct { Name string }
func (u *User) Greeting(prefix string) string { return prefix + u.Name }
func render(env *blade.Environment, user *User) {
	env.Render("account", map[string]any{"user":user})
}
func renderMap(env *blade.Environment, data map[string]any) {
	env.Render("map",data)
}
`)
	write("resources/blade/account.blade.html", "é\n{{ user.Greeting(\"Hi!\") }}\n")
	write("resources/blade/map.blade.html", "plain")
	t.Chdir(dir)
	// Allow the Go subprocess to complete the throwaway application's module
	// metadata. Tests never change the checker repository's manifests.
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOWORK", "off")
	invoke := func(args ...string) (int, string, string) {
		t.Helper()
		var out, diagnostics bytes.Buffer
		code := run(t.Context(), args, &out, &diagnostics)
		return code, out.String(), diagnostics.String()
	}
	t.Run("clean defaults and exact model", func(t *testing.T) {
		if code, out, err := invoke("check"); code != 0 || out != "" || err != "" {
			t.Fatalf("code %d, stdout %q, stderr %q", code, out, err)
		}
	})
	t.Run("JSON schema", func(t *testing.T) {
		code, out, err := invoke("check", "--pkg", ".", "--views", "resources/blade", "--policy", "strict", "--format", "json")
		var result check.Result
		if decode := json.Unmarshal([]byte(out), &result); code != 0 || decode != nil || err != "" || result.Outcome != check.OutcomeValid || len(result.Diagnostics) == 0 {
			t.Fatalf("code %d, decode %v, stdout %q, stderr %q", code, decode, out, err)
		}
	})
	t.Run("invalid spans", func(t *testing.T) {
		write("resources/blade/account.blade.html", "é\nα {{ user.Missing }}")
		defer write("resources/blade/account.blade.html", `{{ user.Name }}`)
		code, out, err := invoke("check")
		if want := "resources/blade/account.blade.html:2:6: invalid [member]"; code != 1 || !strings.Contains(out, want) || err != "" {
			t.Fatalf("expected %q, got code %d stdout %q stderr %q", want, code, out, err)
		}
	})
	t.Run("Laravel view discovery", func(t *testing.T) {
		write("laravel.go", `package app
import ("context"; blade "github.com/bowerbird-si/goblade/laravel")
func respond(ctx context.Context, user *User) *blade.ViewResponse {
	return blade.View(ctx, "laravel", map[string]any{"user":user})
}
`)
		write("resources/blade/laravel.blade.html", `{{ user.Greeting("Hi") }} {{ csrf_token() }}`)
		defer os.Remove(filepath.Join(dir, "laravel.go"))
		defer os.Remove(filepath.Join(dir, "resources/blade/laravel.blade.html"))
		code, out, err := invoke("check", "--policy", "strict")
		if code != 0 || out != "" || err != "" {
			t.Fatalf("code %d stdout %q stderr %q", code, out, err)
		}
	})
	t.Run("opaque directive discovery", func(t *testing.T) {
		write("registration.go", `package app
import blade "github.com/bowerbird-si/goblade"
var paint = blade.WithDirectiveFunc("paint", func(*blade.DirectiveContext)(blade.HTML,error) {
	return blade.TrustedHTML("paint"),nil
})
`)
		write("resources/blade/paint.blade.html", `@paint("color")`)
		defer os.Remove(filepath.Join(dir, "registration.go"))
		defer os.Remove(filepath.Join(dir, "resources/blade/paint.blade.html"))
		code, out, err := invoke("check", "--policy", "strict")
		if code != 1 || !strings.Contains(out, "[directive-dynamic]") || err != "" {
			t.Fatalf("code %d stdout %q stderr %q", code, out, err)
		}
	})
	t.Run("collect reassigned object", func(t *testing.T) {
		write("resources/blade/map.blade.html", "plain")
		write("resources/blade/account.blade.html", `@code value := {a: 1}; value = {b: 2} @endcode{{ collect(value).count() }}`)
		defer write("resources/blade/account.blade.html", `{{ user.Name }}`)
		if code, out, err := invoke("check", "--policy", "strict"); code != 0 || out != "" || err != "" {
			t.Fatalf("code %d stdout %q stderr %q", code, out, err)
		}
		if code, out, err := invoke("check", "--pkg=", "--policy", "strict"); code != 0 || out != "" || err != "" {
			t.Fatalf("views only: code %d stdout %q stderr %q", code, out, err)
		}
	})
	t.Run("open map may shadow helpers", func(t *testing.T) {
		src := `{{ str.upper("a") }} {{ len([1]) }} {{ collect([1]).count() }}`
		write("resources/blade/account.blade.html", src)
		defer write("resources/blade/account.blade.html", `{{ user.Name }}`)
		if code, out, err := invoke("check", "--policy", "strict"); code != 0 || out != "" || err != "" {
			t.Fatalf("closed literal: code %d stdout %q stderr %q", code, out, err)
		}
		write("resources/blade/map.blade.html", src)
		defer write("resources/blade/map.blade.html", "plain")
		code, out, err := invoke("check", "--policy", "strict", "--format", "json")
		var result check.Result
		if decode := json.Unmarshal([]byte(out), &result); code != 1 || err != "" || decode != nil || result.Outcome != check.OutcomeDynamic {
			t.Fatalf("open map: code %d stdout %q stderr %q, decode %v", code, out, err, decode)
		}
		for _, name := range []string{"str", "len", "collect"} {
			found := false
			for _, d := range result.Diagnostics {
				if d.View == "map" && d.Outcome == check.OutcomeDynamic && src[d.Start:d.End] == name {
					found = true
				}
			}
			if !found {
				t.Errorf("missing dynamic identifier %q", name)
			}
		}
	})
	t.Run("named render entry points", func(t *testing.T) {
		calls := []struct{ name, expr string }{
			{"to", `(*blade.Engine).RenderTo(env, nil, %q, map[string]any{"user":user})`},
			{"sections", `env.RenderSections(%q, map[string]any{"user":user})`},
			{"sectionlist", `env.RenderSectionList(%q, map[string]any{"user":user})`},
			{"fragment", `env.RenderFragment(%q, "one", map[string]any{"user":user})`},
			{"fragments", `env.RenderFragments(%q, []string{"one"}, map[string]any{"user":user})`},
		}
		var src strings.Builder
		src.WriteString("package app\nimport blade \"github.com/bowerbird-si/goblade\"\nfunc calls(env *blade.Engine, user *User) {\n")
		for _, call := range calls {
			f := "resources/blade/" + call.name + ".blade.html"
			write(f, `{{ user.Missing }}`)
			defer os.Remove(filepath.Join(dir, f))
			fmt.Fprintf(&src, call.expr+"\n", call.name)
			fmt.Fprintf(&src, call.expr+"\n", "missing_"+call.name)
		}
		write("calls.go", src.String()+"}\n")
		defer os.Remove(filepath.Join(dir, "calls.go"))
		code, out, err := invoke("check", "--policy", "strict", "--format", "json")
		var result check.Result
		if decode := json.Unmarshal([]byte(out), &result); code != 1 || err != "" || decode != nil {
			t.Fatalf("code %d stdout %q stderr %q, decode %v", code, out, err, decode)
		}
		for _, call := range calls {
			var missing, member bool
			for _, d := range result.Diagnostics {
				missing = missing || d.View == "missing_"+call.name && d.Code == "unknown-view" && d.Outcome == check.OutcomeInvalid
				member = member || d.View == call.name && d.Code == "member" && d.Outcome == check.OutcomeInvalid
			}
			if !missing || !member {
				t.Errorf("%s: missing view detected=%v, wrong field detected=%v", call.name, missing, member)
			}
		}
	})
	t.Run("dynamic policies", func(t *testing.T) {
		write("resources/blade/map.blade.html", `{{ user.Name }}`)
		defer write("resources/blade/map.blade.html", "plain")
		for _, test := range []struct {
			policy  string
			code    int
			visible bool
		}{{"warn", 0, true}, {"strict", 1, true}, {"ignore", 0, false}} {
			code, out, err := invoke("check", "--policy", test.policy)
			if code != test.code || strings.Contains(out, "dynamic") != test.visible || err != "" {
				t.Errorf("%s: code %d stdout %q stderr %q", test.policy, code, out, err)
			}
		}
	})
	t.Run("source and parse limits", func(t *testing.T) {
		write("resources/blade/map.blade.html", `{{ (((1))) }}`)
		defer write("resources/blade/map.blade.html", "plain")
		for _, test := range []struct{ flag, code string }{{"--max-source-bytes", "source-limit"}, {"--max-parse-depth", "parse-limit"}} {
			code, out, err := invoke("check", "--pkg=", test.flag, "2")
			if code != 1 || !strings.Contains(out, test.code) || err != "" {
				t.Errorf("code %d stdout %q stderr %q", code, out, err)
			}
		}
	})
	t.Run("unknown Go call target", func(t *testing.T) {
		write("missing.go", `package app
import blade "github.com/bowerbird-si/goblade"
func missing(env *blade.Engine) { env.Render("missing", nil) }
`)
		defer os.Remove(filepath.Join(dir, "missing.go"))
		code, out, err := invoke("check")
		if code != 1 || !strings.Contains(out, "missing.go:3:") || !strings.Contains(out, "unknown view") || err != "" {
			t.Fatalf("code %d stdout %q stderr %q", code, out, err)
		}
	})
	t.Run("package load failure", func(t *testing.T) {
		code, _, err := invoke("check", "--pkg", "./nonexistent")
		if code != 2 || !strings.Contains(err, "load Go packages") {
			t.Fatalf("code %d stderr %q", code, err)
		}
	})
	t.Run("usage and help", func(t *testing.T) {
		for _, args := range [][]string{nil, {"unknown"}, {"check", "--nope"}, {"check", "trailing"}, {"check", "--policy=off"}, {"check", "--format=xml"}, {"check", "--max-source-bytes=-1"}, {"check", "--max-parse-depth=-1"}, {"check", "--views=missing"}} {
			if code, _, err := invoke(args...); code != 2 || err == "" {
				t.Errorf("%v: code %d stderr %q", args, code, err)
			}
		}
		if code, _, err := invoke("check", "--help"); code != 0 || !strings.Contains(err, "max-parse-depth") {
			t.Fatalf("code %d stderr %q", code, err)
		}
	})
}

func TestMigrationCommands(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "php"), filepath.Join(root, "go")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write(filepath.Join(src, "a.blade.php"), `<p>{{ $user->name }}</p>{{ ((new User())->private()) }}`)
	write(filepath.Join(src, "b.blade.php"), `@livewire('notice', ['open' => true])<livewire:notice wire:key="x" :$user />`)
	write(filepath.Join(src, "goblade-migrate.toml"), "[types]\n\"user.name\" = \"string\"\n")
	report := filepath.Join(root, "migration.json")
	var stdout, stderr bytes.Buffer
	invoke := func(want int, args ...string) {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if got := run(context.Background(), args, &stdout, &stderr); got != want {
			t.Fatalf("%v returned %d, want %d: %s", args, got, want, stderr.String())
		}
	}
	invoke(0, "migrate", src, "--out", dst, "--report", report, "--preset", "livewire")
	if got := read(filepath.Join(dst, "a.blade.html")); !strings.Contains(got, "<p>{{ user.name }}</p>{{-- todo(") || strings.Contains(got, "private()") {
		t.Fatal(got)
	}
	if got := read(filepath.Join(dst, "a_blade_model.go")); !strings.Contains(got, "type ABladeModel struct") || !strings.Contains(got, "Name string") {
		t.Fatal(got)
	}
	if got := read(filepath.Join(dst, "b.blade.html")); !strings.Contains(got, `@gowire("notice", {open: true})<gowire:notice wire:key="x" :user="user" />`) {
		t.Fatal(got)
	}
	invoke(0, "report", report)
	if !strings.Contains(stdout.String(), "1 pending marker") || !strings.Contains(stdout.String(), "a.blade.php:1:") {
		t.Fatal(stdout.String())
	}
	invoke(2, "migrate", src)
	invoke(2, "migrate", src, "--out", dst, "--preset", "missing")
	invoke(2, "report", dst)
	invoke(0, "migrate", "--help")
}

func TestLangCommand(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "lang"), filepath.Join(root, "catalogue")
	for _, path := range []string{"en", "vendor/checkout/en"} {
		if err := os.MkdirAll(filepath.Join(src, path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src, name), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("en.json", "{\"One\":\"Two\"}\n")
	write("en/messages.php", `<?php
declare(strict_types=1);
return array(
  'hello' => "Hello " . 'world',
  'list' => [-3, +.5, true, null],
  'nowdoc' => <<<'TEXT'
    A $name
    TEXT,
  'heredoc' => <<<TEXT
    A\nline
    TEXT,
);
`)
	write("vendor/checkout/en/cart.php", `<?php return ['total' => 'Total'];`)
	var stdout, stderr bytes.Buffer
	if got := run(context.Background(), []string{"lang", src, "--out", dst}, &stdout, &stderr); got != 0 {
		t.Fatal(stderr.String())
	}
	b, err := os.ReadFile(filepath.Join(dst, "en/messages.json"))
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if e := json.Unmarshal(b, &data); e != nil {
		t.Fatal(e)
	}
	if data["hello"] != "Hello world" || data["nowdoc"] != "A $name" || data["heredoc"] != "A\nline" {
		t.Fatal(data)
	}
	for _, file := range []string{"en.json", "vendor/checkout/en/cart.json"} {
		if _, e := os.Stat(filepath.Join(dst, file)); e != nil {
			t.Fatal(e)
		}
	}
	write("en/unsafe.php", "<?php\nreturn ['name' => getenv('SECRET')];\n")
	stderr.Reset()
	if got := run(context.Background(), []string{"lang", src, "--out", dst}, &stdout, &stderr); got != 2 || !strings.Contains(stderr.String(), "en/unsafe.php:2: dynamic") {
		t.Fatal(stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dst, "en/unsafe.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected unsafe output: %v", err)
	}
}

func TestMigrateReportPreflightPreservesProtectedFiles(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "php"), filepath.Join(root, "out")
	for _, dir := range []string{src, dst} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	input := filepath.Join(src, "a.blade.php")
	target := filepath.Join(dst, "a.blade.html")
	model := filepath.Join(dst, "a_blade_model.go")
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	protected := map[string]string{input: "{{ $name }}", target: "local edit", model: "custom model"}
	for path, contents := range protected {
		write(path, contents)
	}
	write(filepath.Join(src, "b.blade.php"), "other view")
	var stdout, stderr bytes.Buffer
	invoke := func(want int, diff, report string) {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		args := []string{"migrate", src, "--out", dst, "--report", report}
		if diff != "" {
			args = append(args, "--diff", diff)
		}
		if got := run(t.Context(), args, &stdout, &stderr); got != want {
			t.Fatalf("%v returned %d, want %d: %s", args, got, want, stderr.String())
		}
	}
	unchanged := func() {
		t.Helper()
		for path, want := range protected {
			if got, err := os.ReadFile(path); err != nil || string(got) != want {
				t.Fatalf("%s changed to %q (%v), want %q", path, got, err, want)
			}
		}
		if _, err := os.Stat(filepath.Join(dst, "b.blade.html")); !os.IsNotExist(err) {
			t.Fatalf("migration wrote before report preflight: %v", err)
		}
	}
	for _, name := range []string{input, target, model, filepath.Join(dst, "new.json")} {
		invoke(2, "", name)
		if !strings.Contains(stderr.String(), "--report must be outside") {
			t.Fatal(stderr.String())
		}
		unchanged()
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(dst, alias); err == nil {
		invoke(2, "", filepath.Join(alias, "a.blade.html"))
		unchanged()
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable for replay check")
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", src, "-c", "user.name=Migration Fixture", "-c", "user.email=fixture@example.test"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "base")
	write(input, "upstream")
	protected[input] = "upstream"
	git("add", "a.blade.php")
	git("commit", "-qm", "change")
	invoke(2, "HEAD~1..HEAD", target)
	unchanged()
	invoke(1, "HEAD~1..HEAD", filepath.Join(root, "conflict.json"))
	if !strings.Contains(stderr.String(), "1 conflicts; current files were preserved") {
		t.Fatal(stderr.String())
	}
	unchanged()
}

func TestCheckRestrictedCLI(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	invoke := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := run(t.Context(), args, &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	good := write("good.blade.html", `<p>{{ user?.name ?? 'guest' }}</p>`)
	bad := write("bad.blade.html", "é\r\nβ {!! raw !!}")
	oversized := write("big.blade.html", strings.Repeat("a", 70000))

	t.Run("valid file passes", func(t *testing.T) {
		code, out, stderr := invoke("check", "--restricted", good)
		if code != 0 || out != "" || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out, stderr)
		}
	})

	t.Run("policy violation reports location and reason", func(t *testing.T) {
		code, out, stderr := invoke("check", "--restricted", good, bad)
		if code != 1 || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out, stderr)
		}
		if !strings.Contains(out, ":2:3: invalid [restricted.raw-echo]") {
			t.Fatalf("unexpected stdout: %q", out)
		}
	})

	t.Run("json format", func(t *testing.T) {
		code, out, stderr := invoke("check", "--restricted", "--format", "json", bad)
		if code != 1 || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out, stderr)
		}
		var res check.Result
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatalf("invalid JSON: %v (%q)", err, out)
		}
		if !res.Failed || res.Outcome != check.OutcomeInvalid || len(res.Diagnostics) != 1 {
			t.Fatalf("unexpected result: %+v", res)
		}
		d := res.Diagnostics[0]
		if d.Line != 2 || d.Column != 3 || d.Code != "restricted.raw-echo" {
			t.Fatalf("unexpected diagnostic: %+v", d)
		}
	})

	t.Run("oversized file capped and rejected", func(t *testing.T) {
		code, out, stderr := invoke("check", "--restricted", oversized)
		if code != 1 || stderr != "" || !strings.Contains(out, "[restricted.limit-source-bytes]") {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out, stderr)
		}
	})

	t.Run("usage and io errors return 2", func(t *testing.T) {
		if code, _, _ := invoke("check", "--restricted"); code != 2 {
			t.Fatalf("expected exit 2 without files, got %d", code)
		}
		if code, _, _ := invoke("check", "--restricted", "--pkg", ".", good); code != 2 {
			t.Fatalf("expected exit 2 with conflicting --pkg, got %d", code)
		}
		if code, _, _ := invoke("check", "--restricted", filepath.Join(dir, "missing.blade.html")); code != 2 {
			t.Fatalf("expected exit 2 on missing file, got %d", code)
		}
	})

	t.Run("long path label is bounded", func(t *testing.T) {
		label := boundedFileLabel(strings.Repeat("x", 300) + "\n\t")
		if len(label) > restrictedCLILabelCap || !strings.HasSuffix(label, "...") {
			t.Fatalf("unexpected label: len=%d %q", len(label), label)
		}
	})
}
