package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type buildTest struct {
	t   *testing.T
	dir string
}

func newBuildTest(t *testing.T) buildTest {
	t.Helper()
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	d := buildTest{t, t.TempDir()}
	d.write("go.mod", fmt.Sprintf("module example.test/app\n\ngo 1.27\nrequire github.com/bowerbird-si/goblade v0.0.0\nreplace github.com/bowerbird-si/goblade => %q\n", repo))
	t.Chdir(d.dir)
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOWORK", "off")
	return d
}

func (d buildTest) write(path, body string) {
	d.t.Helper()
	p := filepath.Join(d.dir, path)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		d.t.Fatal(err)
	}
}
func (d buildTest) read(path string) string {
	d.t.Helper()
	b, err := os.ReadFile(filepath.Join(d.dir, path))
	if err != nil {
		d.t.Fatal(err)
	}
	return string(b)
}
func (d buildTest) run(code int, args ...string) string {
	d.t.Helper()
	var output, diagnostics bytes.Buffer
	got := run(d.t.Context(), append([]string{"build"}, args...), &output, &diagnostics)
	if got != code {
		d.t.Fatalf("build %v: got exit %d, want %d\n%s\n%s", args, got, code, output.String(), diagnostics.String())
	}
	return diagnostics.String()
}
func (d buildTest) goRun(wantOK bool, args ...string) string {
	d.t.Helper()
	cmd := exec.CommandContext(d.t.Context(), "go", args...)
	cmd.Dir = d.dir
	cmd.Env = append(os.Environ(), "GOMAXPROCS=4")
	b, err := cmd.CombinedOutput()
	if (err == nil) != wantOK {
		d.t.Fatalf("go %v: %v\n%s", args, err, b)
	}
	return string(b)
}
func (d buildTest) records(out string) map[string]struct{ View, Fingerprint string } {
	d.t.Helper()
	var data struct {
		Files map[string]struct{ View, Fingerprint string }
	}
	if err := json.Unmarshal([]byte(d.read(out+"/goblade_blade_manifest.json")), &data); err != nil {
		d.t.Fatal(err)
	}
	return data.Files
}
func (d buildTest) generated(out, view string) string {
	d.t.Helper()
	for file, r := range d.records(out) {
		if r.View == view {
			return out + "/" + file
		}
	}
	d.t.Fatalf("missing generated view %s", view)
	return ""
}

func TestBuildRuntime(t *testing.T) {
	d := newBuildTest(t)
	d.write("resources/blade/welcome.blade.html", "Hello {{ name }}")
	d.write("resources/blade/page.blade.html", `@includeif('partials.marker')@include(target)<x-dynamic-component :component="component" />
@if(show) @fragment('results'){{ name ?? 'visitor' }}@endfragment @endif`)
	d.write("resources/blade/partials/marker.blade.html", "!")
	d.write("resources/blade/region.blade.html", "surrounding @region('cart')Hello {{ name }}@endregion text")
	d.write("resources/blade/child.blade.html", "@extends('layout')@section('main')child @parent @endsection")
	d.write("resources/blade/layout.blade.html", "@section('main')parent @show")
	d.write("resources/blade/cycle/a.blade.html", "@include('cycle.b')")
	d.write("resources/blade/cycle/b.blade.html", "@include('cycle.a')")
	d.write("resources/blade/error.blade.html", "SHIFT\n\nα {{ missing }}")
	d.write("resources/blade/caller.blade.html", "SHIFT\n@include('error')")
	d.write("compile.toml", `[[Replace]]
Find = "SHIFT"
With = "one\ntwo\nthree"
`)
	d.run(0, "--config", "compile.toml")
	d.run(0, "--config", "compile.toml", "--check")
	d.write("integration_test.go", runtimeTest)
	d.goRun(true, "test", ".")
}

const runtimeTest = `package app
import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
	"github.com/bowerbird-si/goblade"
	"example.test/app/viewsgen"
)

func TestCompiled(t *testing.T) {
	loader := goblade.MemoryLoader(map[string]string{
		"page": "@includeif('partials.marker')@include(target)<x-dynamic-component :component=\"component\" />\n@if(show) @fragment('results'){{ name ?? 'visitor' }}@endfragment @endif",
		"partials.marker":"!",
		"dynamic":"{{ name }}",
		"components.dynamic":"{{ suffix }}",
		"cycle.a":"@include('cycle.b')",
		"cycle.b":"@include('cycle.a')",
		"child":"@extends('layout')@section('main')child @parent @endsection",
		"layout":"@section('main')parent @show",
	})
	data:=map[string]any{"target":"dynamic","component":"dynamic","name":"<&","show":true}
	options:=[]goblade.Option{goblade.WithLoader(loader),goblade.WithShare("suffix","?")}
	interpreted:=goblade.New(options...)
	compiled:=goblade.New(append(options,viewsgen.Option())...)
	var stats goblade.CompiledStats
	var out bytes.Buffer
	want,err:=interpreted.Render("page",data)
	if err!=nil {t.Fatal(err)}
	if err:=compiled.RenderTo(&out,"page",data,goblade.WithCompiledStats(&stats));err!=nil || out.String()!=want || stats.CompiledViews!=2 || stats.InterpreterFallbacks!=2 || stats.FastOps<2 {
		t.Fatalf("want %q got %q, stats %+v, error %v",want,out.String(),stats,err)
	}
	part,err:=compiled.RenderFragments("page",nil,data)
	if err!=nil || part!="&lt;&amp;" {t.Fatalf("fragment %q %v",part,err)}
	ordered,err:=compiled.RenderSectionList("child",nil)
	expected,refErr:=interpreted.RenderSectionList("child",nil)
	if err!=nil || refErr!=nil || !reflect.DeepEqual(ordered,expected) {t.Fatalf("section %v vs %v (%v, %v)",ordered,expected,err,refErr)}
	compareFailure:=func(view string,in map[string]any,opts ...goblade.Option) {
		a:=goblade.New(append(options,opts...)...)
		b:=goblade.New(append(append(options,opts...),viewsgen.Option())...)
		_,e1:=a.Render(view,in)
		_,e2:=b.Render(view,in)
		var d1,d2 *goblade.Error
		if !errors.Is(e1,goblade.ErrLimit)||!errors.Is(e2,goblade.ErrLimit)||!errors.As(e1,&d1)||!errors.As(e2,&d2)||d1.Message!=d2.Message||len(d1.Stack)!=len(d2.Stack)||d1.View!=d2.View {
			t.Fatalf("different limits: %v vs %v",e1,e2)
		}
	}
	compareFailure("cycle.a",nil,goblade.MaxDepth(5))
	compareFailure("page",data,goblade.MaxOutputBytes(5))
	compareFailure("page",data,goblade.MaxExpansion(4))
	compareFailure("page",data,goblade.MaxDepth(2))
	for work:=1;work<=500;work++ {
		a:=goblade.New(append(options,goblade.MaxWork(work))...)
		b:=goblade.New(append(options,goblade.MaxWork(work),viewsgen.Option())...)
		x,e1:=a.Render("page",data)
		y,e2:=b.Render("page",data)
		if x!=y || (e1==nil)!=(e2==nil) {t.Fatalf("work %d: %q, %v vs %q, %v",work,x,e1,y,e2)}
		var d1,d2 *goblade.Error
		if errors.As(e1,&d1) && errors.As(e2,&d2) && (d1.Kind!=d2.Kind || d1.View!=d2.View || d1.Line!=d2.Line || d1.Col!=d2.Col) {t.Fatalf("work %d: %v vs %v",work,d1,d2)}
	}
	ctx,cancel:=context.WithCancel(context.Background()); cancel()
	if _,err:=compiled.Render("page",data,goblade.WithContext(ctx));!errors.Is(err,context.Canceled){t.Fatalf("cancellation %v",err)}

	// A catalog without a loader can still report original source coordinates.
	embedded:=goblade.New(viewsgen.Option(),goblade.WithRegionView("region"))
	if got,err:=embedded.Render("welcome",map[string]any{"name":"Ada"});err!=nil || got!="Hello Ada" {t.Fatalf("welcome %q %v",got,err)}
	_,err=embedded.Render("error",nil,goblade.StrictMissingKeys(true))
	var diag *goblade.Error
	if !errors.Is(err,goblade.ErrMissingKey) || !errors.As(err,&diag) || diag.File!="error.blade.html" || diag.Line!=3 || diag.Col!=6 || diag.Snippet!="α {{ missing }}\n     ^" {
		t.Fatalf("original span: %+v",err)
	}
	_,err=embedded.Render("caller",nil,goblade.StrictMissingKeys(true))
	if !errors.As(err,&diag) || len(diag.Stack)!=1 || diag.Stack[0].File!="caller.blade.html" || diag.Stack[0].Line!=2 || diag.Stack[0].Col!=1 {
		t.Fatalf("original call stack: %v %+v",err,diag)
	}
	k,err:=embedded.TrustedView("region")
	if err!=nil {t.Fatal(err)}
	sel,err:=embedded.SelectRegion(k,"cart")
	if err!=nil {t.Fatal(err)}
	if got,err:=embedded.RenderSelectedRegion(sel,data,goblade.WithCompiledStats(&stats));err!=nil || got!="Hello &lt;&amp;" || stats.CompiledViews!=1 || stats.FastOps<1 {
		t.Fatalf("region %q %v %+v",got,err,stats)
	}

	precompiler:=goblade.New(append(options,viewsgen.Option(),goblade.WithPrecompiler(func(s goblade.Source)(string,error){
		if s.Name=="page" {return "@include(target)",nil}
		return s.Text,nil
	}))...)
	if got,err:=precompiler.Render("page",data,goblade.WithCompiledStats(&stats));err!=nil || got!="&lt;&amp;" || stats.CompiledViews!=0 || stats.InterpreterFallbacks!=2 {
		t.Fatalf("precompiler %q %v %+v",got,err,stats)
	}
}
`

func TestBuildDiscoveryAndStaleRecovery(t *testing.T) {
	d := newBuildTest(t)
	d.write("resources/blade/account.blade.html", `<b>{{ user.old }}:{{ nums[1] }}:{{ labels.hit }}</b>`)
	d.write("resources/blade/cycle.blade.html", `{{ user.Name }}`)
	d.write("model/model.go", `package model
type User struct { Old string `+"\x60blade:\"old\"\x60"+` }
`)
	d.write("cycle/model.go", `package cycle
import "example.test/app/wiring"
var _ = wiring.Catalog
type User struct { Name string }
`)
	d.write("wiring/wiring.go", `package wiring
import "example.test/app/viewsgen"
var Catalog = viewsgen.Option
`)
	d.write("viewsgen/doc.go", `package viewsgen
import goblade "github.com/bowerbird-si/goblade"
import "example.test/app/model"
type local struct { Name string }
func sample(e *goblade.Engine,u *model.User,l local) {
	e.Render("account",map[string]any{"user":u,"nums":[]int{1,2},"labels":map[string]string{"hit":"yes"}})
	e.Render("local",map[string]any{"user":l})
}
`)
	d.write("app.go", `package app
import goblade "github.com/bowerbird-si/goblade"
import "example.test/app/cycle"
func sample(e *goblade.Engine,u cycle.User) {e.Render("cycle",map[string]any{"user":u})}
`)
	d.write("resources/blade/local.blade.html", `{{ user.Name }}`)
	d.run(0, "--types", "./...")
	generated := d.generated("viewsgen", "account")
	old := d.read(generated)
	if !strings.Contains(old, ".Old") || !strings.Contains(old, "[]int") || !strings.Contains(old, "map[string]string") {
		t.Fatalf("typed field/slice/map not lowered:\n%s", old)
	}
	if got := d.read(d.generated("viewsgen", "cycle")); strings.Contains(got, `"example.test/app/cycle"`) {
		t.Fatal("generated an import cycle")
	}
	if got := d.read(d.generated("viewsgen", "local")); !strings.Contains(got, ".(local)") || strings.Contains(got, `"example.test/app/viewsgen"`) {
		t.Fatal("same-package type was not unqualified")
	}
	d.write("fallback_test.go", `package app
import ("testing";"example.test/app/cycle";"example.test/app/viewsgen";"github.com/bowerbird-si/goblade")
func TestCycleSafeModel(t *testing.T) {
 var stats goblade.CompiledStats
 got,err:=goblade.New(viewsgen.Option()).Render("cycle",map[string]any{"user":cycle.User{Name:"ok"}},goblade.WithCompiledStats(&stats))
 if got!="ok" || err!=nil || stats.CompiledViews!=1 || stats.FallbackOps!=1 {t.Fatalf("%q %v %+v",got,err,stats)}
}
`)
	d.goRun(true, "test", ".")
	d.goRun(true, "build", "./...")
	d.write("model/model.go", `package model
type User struct { New string `+"\x60blade:\"old\"\x60"+` }
`)
	if out := d.goRun(false, "build", "./..."); !strings.Contains(out, ".Old undefined") {
		t.Fatalf("expected stale field error: %s", out)
	}
	d.run(1, "--types", "./...", "--check")
	if d.read(generated) != old {
		t.Fatal("--check wrote generated source")
	}
	d.run(0, "--types", "./...")
	if replacement := d.read(generated); replacement == old || !strings.Contains(replacement, ".New") {
		t.Fatalf("did not regenerate stale field:\n%s", replacement)
	}
	d.goRun(true, "build", "./...")
}

func TestBuildFingerprintAndOwnership(t *testing.T) {
	d := newBuildTest(t)
	d.write("resources/blade/a.blade.html", `@include(('b')) <x-c />`)
	d.write("resources/blade/b.blade.html", `@extends('a')`)
	d.write("resources/blade/components/c.blade.html", `@include('d')`)
	d.write("resources/blade/d.blade.html", "awake")
	d.write("resources/blade/unrelated.blade.html", "original")
	d.run(0)
	first := d.records("viewsgen")
	fp := func(name string) string {
		for _, x := range d.records("viewsgen") {
			if x.View == name {
				return x.Fingerprint
			}
		}
		return ""
	}
	d.write("resources/blade/b.blade.html", "@extends('a') changed")
	d.run(0)
	if first[filepath.Base(d.generated("viewsgen", "a"))].Fingerprint == fp("a") {
		t.Fatal("editing b did not invalidate grouped include in a")
	}
	first = d.records("viewsgen")
	d.write("resources/blade/d.blade.html", "changed")
	d.run(1, "--check")
	d.run(0)
	for name, r := range first {
		if r.View == "" {
			continue
		}
		if changed := r.Fingerprint != fp(r.View); changed != (r.View != "unrelated") {
			t.Errorf("%s unexpected fingerprint update: %v", name, changed)
		}
	}
	d.run(0, "--check")
	// Neither hand-written replacements nor untracked generated-looking
	// files are made eligible for removal by obsolete entries.
	protected := d.generated("viewsgen", "b")
	d.write(protected, "package viewsgen // manually maintained\n")
	untracked := "viewsgen/untracked_blade_gen.go"
	d.write(untracked, "// Code generated by goblade build; DO NOT EDIT.\npackage viewsgen\n")
	obsolete := d.generated("viewsgen", "unrelated")
	for _, name := range []string{"b", "unrelated"} {
		if err := os.Remove("resources/blade/" + name + ".blade.html"); err != nil {
			t.Fatal(err)
		}
	}
	d.run(0, "--prune=false")
	_ = d.read(obsolete)
	d.run(1, "--check")
	d.run(0)
	if _, err := os.Stat(obsolete); !os.IsNotExist(err) {
		t.Fatalf("obsolete file not pruned: %v", err)
	}
	if !strings.Contains(d.read(protected), "manually") {
		t.Fatal("overwrote a handwritten file")
	}
	_ = d.read(untracked)
	d.write("resources/blade/b.blade.html", "restore")
	if got := d.run(2); !strings.Contains(got, "refusing to overwrite") {
		t.Fatal(got)
	}

	if err := os.Symlink(d.t.TempDir(), "escape"); err != nil {
		t.Skip("symlinks unavailable")
	}
	d.run(2, "--out", "escape/generated")
	d.run(2, "--views", "escape/..", "--out", "escape")
}

func TestBuildDiscoveryBootstrapsRegistry(t *testing.T) {
	d := newBuildTest(t)
	d.write("app.go", `package app
import ("github.com/bowerbird-si/goblade"; "example.test/app/viewsgen")
type User struct { Name string }
func render(u User) { goblade.New(viewsgen.Option()).Render("hello",map[string]any{"user":u}) }
`)
	d.write("resources/blade/hello.blade.html", "Hello {{ user.Name }}")
	d.run(0, "--types", "./...")
	d.goRun(true, "build", "./...")
}

func TestPrependCheckAndBuild(t *testing.T) {
	d := newBuildTest(t)
	d.write("resources/blade/page.blade.html", "@include('header')|@include('footer')")
	d.write("resources/blade/header.blade.html", "base-header")
	d.write("resources/blade/footer.blade.html", "base-footer")
	d.write("themes/first/header.blade.html", "first-header")
	d.write("themes/first/footer.blade.html", "first-footer")
	d.write("themes/second/header.blade.html", "second-header")

	var out, diag bytes.Buffer
	if code := run(t.Context(), []string{"check", "--pkg", "", "--views", "resources/blade", "--prepend", "themes/first", "--prepend", "themes/second"}, &out, &diag); code != 0 {
		t.Fatalf("check --prepend exit %d\n%s\n%s", code, out.String(), diag.String())
	}

	d.run(0, "--views", "resources/blade", "--prepend", "themes/first", "--prepend", "themes/second", "--out", "viewsgen")
	d.write("prepend_test.go", `package app
import (
	"testing"
	"github.com/bowerbird-si/goblade"
	"example.test/app/viewsgen"
)
func TestPrependedBuild(t *testing.T) {
	e := goblade.New(viewsgen.Option())
	got, err := e.Render("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "second-header|first-footer"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
`)
	d.goRun(true, "test", ".")
}
