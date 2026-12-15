package goblade_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestDependencyIsolation(t *testing.T) {
	t.Parallel()

	listField := func(field, tags string, pkgs ...string) []string {
		t.Helper()
		args := []string{"list"}
		if tags != "" {
			args = append(args, "-tags", tags)
		}
		args = append(args, "-f", `{{join .`+field+` "\n"}}`)
		args = append(args, pkgs...)
		out, err := exec.Command("go", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("go %v failed: %v\n%s", args, err, out)
		}
		return strings.Fields(string(out))
	}
	listDeps := func(tags string, pkgs ...string) []string {
		return listField("Deps", tags, pkgs...)
	}
	listImports := func(tags string, pkgs ...string) []string {
		return listField("Imports", tags, pkgs...)
	}

	isThirdParty := func(pkg string) bool {
		if !strings.Contains(pkg, ".") {
			return false
		}
		if strings.HasPrefix(pkg, "github.com/bowerbird-si/goblade") {
			return false
		}
		if strings.HasPrefix(pkg, "crypto/") || strings.HasPrefix(pkg, "vendor/") {
			return false
		}
		return true
	}

	// Default core and translate must never pull go.laravel.com, compiler tools, OTel, or gRPC.
	forbidden := []string{
		"go.laravel.com/",
		"golang.org/x/tools/",
		"google.golang.org/",
		"go.opentelemetry.io/",
	}
	for _, target := range []string{".", "./translate"} {
		for _, dep := range listDeps("", target) {
			for _, prefix := range forbidden {
				if strings.HasPrefix(dep, prefix) {
					t.Errorf("%s unexpectedly imports %s", target, dep)
				}
			}
		}
	}

	// Pagination directly imports only go.laravel.com/pagination from go.laravel.com
	// and must never pull the framework runtime, compiler tools, OTel, or gRPC.
	for _, imp := range listImports("", "./pagination") {
		if imp == "go.laravel.com/pagination" {
			continue
		}
		if imp == "go.laravel.com" || strings.HasPrefix(imp, "go.laravel.com/") {
			t.Errorf("./pagination directly imports unexpected Laravel package %s", imp)
		}
	}
	allowedPaginationLaravelDeps := map[string]bool{
		"go.laravel.com/pagination": true,
	}
	for _, dep := range listDeps("", "go.laravel.com/pagination") {
		if strings.HasPrefix(dep, "go.laravel.com/") {
			allowedPaginationLaravelDeps[dep] = true
		}
	}
	forbiddenPaginationRoots := []string{
		"go.laravel.com/framework",
		"go.laravel.com/web",
		"go.laravel.com/routing",
		"go.laravel.com/database",
		"go.laravel.com/auth",
	}
	forbiddenPaginationPrefixes := []string{
		"golang.org/x/tools/",
		"google.golang.org/",
		"go.opentelemetry.io/",
	}
	for _, dep := range listDeps("", "./pagination") {
		if dep == "go.laravel.com" {
			t.Errorf("./pagination unexpectedly imports %s", dep)
			continue
		}
		for _, root := range forbiddenPaginationRoots {
			if dep == root || strings.HasPrefix(dep, root+"/") {
				t.Errorf("./pagination unexpectedly imports %s", dep)
			}
		}
		for _, prefix := range forbiddenPaginationPrefixes {
			if strings.HasPrefix(dep, prefix) {
				t.Errorf("./pagination unexpectedly imports %s", dep)
			}
		}
		if strings.HasPrefix(dep, "go.laravel.com/") && !allowedPaginationLaravelDeps[dep] {
			t.Errorf("./pagination unexpectedly imports %s", dep)
		}
	}

	// Under -tags goblade_no_format, core goblade and translate have zero third-party deps.
	for _, target := range []string{".", "./translate"} {
		var thirdParty []string
		for _, dep := range listDeps("goblade_no_format", target) {
			if isThirdParty(dep) {
				thirdParty = append(thirdParty, dep)
			}
		}
		if len(thirdParty) > 0 {
			t.Errorf("%s with -tags goblade_no_format has third-party deps: %v", target, thirdParty)
		}
	}
}
