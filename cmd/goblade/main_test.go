package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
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
		for _, args := range [][]string{nil, {"build"}, {"check", "--nope"}, {"check", "trailing"}, {"check", "--policy=off"}, {"check", "--format=xml"}, {"check", "--max-source-bytes=-1"}, {"check", "--max-parse-depth=-1"}, {"check", "--views=missing"}} {
			if code, _, err := invoke(args...); code != 2 || err == "" {
				t.Errorf("%v: code %d stderr %q", args, code, err)
			}
		}
		if code, _, err := invoke("check", "--help"); code != 0 || !strings.Contains(err, "max-parse-depth") {
			t.Fatalf("code %d stderr %q", code, err)
		}
	})
}
