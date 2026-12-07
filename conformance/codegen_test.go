package conformance

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/testfixture"
)

func TestCodegenConformance(t *testing.T) {
	root := testfixture.Path(t, "../../oxblade/conformance", "cases")
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	cases := discoverCases(t, root)
	exceptions := readManifest(t, "divergences.toml")
	overlays := findOverlays(t, cases, exceptions)
	repo, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(where, cmd string, args ...string) string {
		t.Helper()
		p := exec.CommandContext(t.Context(), cmd, args...)
		p.Dir = where
		mod := "-mod=mod"
		if where == repo {
			mod = "-mod=readonly"
		}
		p.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS="+mod, "GOMAXPROCS=4", "GOBLADE_CONFORMANCE_DIR="+filepath.Dir(root))
		out, err := p.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", cmd, args, err, out)
		}
		return string(out)
	}
	bin := filepath.Join(dir, "goblade")
	run(repo, "go", "build", "-o", bin, "./cmd/goblade")
	write("go.mod", fmt.Sprintf("module github.com/bowerbird-si/goblade/codegenproof\n\ngo 1.27\nrequire github.com/bowerbird-si/goblade v0.0.0\nreplace github.com/bowerbird-si/goblade => %q\n", repo))
	write("standalone.toml", `allow_invalid = true
Conditions = ["weekend"]
[Directives]
money = ""
fixturerow = ""
`)
	write("adapter.toml", `allow_invalid = true
Laravel = true
verify_transforms = true
Conditions = ["weekend"]
[Directives]
money = ""
fixturerow = ""
csrf = ""
method = ""
vite = ""
vitereactrefresh = ""
`)
	write("extensions.toml", `allow_invalid = true
Conditions = ["weekend"]
[Directives]
money = ""
fixturerow = ""
pair = ""
badge = ""
`)
	for i, id := range sortedKeys(cases) {
		if _, skip := exceptions[id]; skip {
			continue
		}
		c := cases[id]
		setup := readSetup(t, c.dir)
		group := "standalone"
		if laravelCase(id) {
			group = "adapter"
		} else if setup.Register == "extensions" {
			group = "extensions"
		}
		ns := "case" + strconv.Itoa(i)
		for key, source := range fixtureViews(t, c, overlays[id]) {
			write(group+"/vendor/"+ns+"/"+strings.ReplaceAll(key, ".", "/")+".blade.html", source)
		}
	}
	for _, group := range []string{"standalone", "adapter", "extensions"} {
		run(dir, bin, "build", "--views", group, "--out", group+"gen", "--config", group+".toml")
	}
	for _, file := range []string{"conformance_test.go", "data_test.go", "laravel_cases_test.go", "laravel_test.go", "manifest_test.go", "render_test.go", "divergences.toml"} {
		write(file, string(readFile(t, file)))
	}
	if err := os.CopyFS(filepath.Join(dir, "overlays"), os.DirFS("overlays")); err != nil {
		t.Fatal(err)
	}
	write("compiled_test.go", generatedProof)
	args := []string{"test", "-count=1", "-run=^TestCompiledOracle$", "-v"}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "-race" && s.Value == "true" {
				args = append(args, "-race")
				break
			}
		}
	}
	log := run(dir, "go", args...)
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "compiled_cases=") {
			t.Log(strings.TrimSpace(line))
			return
		}
	}
	t.Fatalf("generated subprocess did not report its execution counts:\n%s", log)
}

const generatedProof = `package conformance

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/testfixture"
	"github.com/bowerbird-si/goblade/codegenproof/standalonegen"
	"github.com/bowerbird-si/goblade/codegenproof/adaptergen"
	"github.com/bowerbird-si/goblade/codegenproof/extensionsgen"
)

type localTemplate struct {
	goblade.CompiledTemplate
	name string
}
func (l localTemplate) View() string { return l.name }

func TestCompiledOracle(t *testing.T) {
	cases:=discoverCases(t,testfixture.Path(t,"","cases"))
	exceptions:=readManifest(t,"divergences.toml")
	overlays:=findOverlays(t,cases,exceptions)
	catalogs:=map[string][]goblade.CompiledTemplate{}
	for _,list:=range [][]goblade.CompiledTemplate{standalonegen.Templates(),adaptergen.Templates(),extensionsgen.Templates()} {
		for _,item:=range list {
			namespace,name,_:=strings.Cut(item.View(),"::")
			catalogs[namespace]=append(catalogs[namespace],localTemplate{item,name})
		}
	}
	classes:=[]error{goblade.ErrSyntax,goblade.ErrType,goblade.ErrLimit,goblade.ErrMissingView,goblade.ErrMissingKey,goblade.ErrJSONEncoding,goblade.ErrDebugAbort,goblade.ErrRender}
	var casesRun,compiledCases,fastCases,eligible,successful,expectedErrors,interpretedCases int
	var total goblade.CompiledStats
	for i,id:=range sortedKeys(cases) {
		if _,skip:=exceptions[id];skip {continue}
		t.Run(id,func(t *testing.T){
			casesRun++
			c:=cases[id]
			views:=fixtureViews(t,c,overlays[id])
			setup:=readSetup(t,c.dir)
			want:=string(readFile(t,filepath.Join(c.dir,"expected.html")))
			options:=[]goblade.Option{goblade.WithCompiled(catalogs["case"+strconv.Itoa(i)]...)}
			run:=func(o []goblade.Option,s *goblade.CompiledStats)(string,error){
				data:=readData(t,c,setup)
				if laravelCase(id) {return renderLaravelFixtureWith(t,c,views,data,setup,o,s)}
				return renderFixtureWith(views,data,setup,o,s)
			}
			reference,referenceErr:=run(nil,nil)
			var stats goblade.CompiledStats
			got,err:=run(options,&stats)
			if got!=reference {t.Fatalf("compiled %q differs from interpreter %q",got,reference)}
			if (err==nil)!=(referenceErr==nil) {t.Fatalf("compiled error %v differs from interpreter %v",err,referenceErr)}
			for _,k:=range classes {
				if errors.Is(err,k)!=errors.Is(referenceErr,k) {t.Fatalf("class %v differs: compiled=%v interpreted=%v",k,err,referenceErr)}
			}
			if setup.ExpectedError!="" {
				expectedErrors++
				if got!="" || want!="" || errorClass(err)!=setup.ExpectedError {t.Fatalf("expected %s, got %q and %v",setup.ExpectedError,got,err)}
			} else if err!=nil || got!=want {
				t.Fatalf("Laravel output %q, got %q and %v",want,got,err)
			}
			ineligible:=setup.Register=="extensions" || errors.Is(referenceErr,goblade.ErrSyntax)
			if !ineligible {
				eligible++
				if stats.CompiledViews==0 {t.Fatal("eligible case bypassed generated view")}
				if err==nil {
					successful++
					if stats.FastOps>0 {fastCases++}
				}
			}
			if stats.CompiledViews>0 {compiledCases++}
			if stats.InterpreterFallbacks>0 {interpretedCases++}
			total.CompiledViews+=stats.CompiledViews
			total.FastOps+=stats.FastOps
			total.FallbackOps+=stats.FallbackOps
			total.InterpreterFallbacks+=stats.InterpreterFallbacks
		})
	}
	t.Logf("cases=%d expected_errors=%d eligible=%d compiled_cases=%d compiled_views=%d fast_cases=%d successful=%d fast_ops=%d fallback_ops=%d interpreter_fallbacks=%d interpreter_cases=%d",
		casesRun,expectedErrors,eligible,compiledCases,total.CompiledViews,fastCases,successful,total.FastOps,total.FallbackOps,total.InterpreterFallbacks,interpretedCases)
	if casesRun!=1103 || total.FastOps==0 || fastCases*100<successful*95 || interpretedCases==0 {
		t.Fatal("incomplete generated execution coverage")
	}
}
`
