package goblade_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestDependencyIsolation(t *testing.T) {
	t.Parallel()

	listDeps := func(tags string, pkgs ...string) []string {
		t.Helper()
		args := []string{"list"}
		if tags != "" {
			args = append(args, "-tags", tags)
		}
		args = append(args, "-f", `{{join .Deps "\n"}}`)
		args = append(args, pkgs...)
		out, err := exec.Command("go", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("go %v failed: %v\n%s", args, err, out)
		}
		return strings.Fields(string(out))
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

	// Pagination adds only go.laravel.com/pagination (no framework, tools, OTel, or gRPC).
	for _, dep := range listDeps("", "./pagination") {
		if dep == "go.laravel.com/pagination" {
			continue
		}
		for _, prefix := range forbidden {
			if strings.HasPrefix(dep, prefix) {
				t.Errorf("./pagination unexpectedly imports %s", dep)
			}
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
