package testfixture

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestConformancePathOverride(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "fixture.json")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBLADE_CONFORMANCE_DIR", root)
	t.Setenv("GOBLADE_REQUIRE_CONFORMANCE", "1")
	if got := Path(t, "not-the-oracle", "fixture.json"); got != path {
		t.Fatalf("got %s, want %s", got, path)
	}
}

func TestMissingConformanceGate(t *testing.T) {
	if os.Getenv("GOBLADE_TEST_MISSING_FIXTURE") == "1" {
		Path(t, "not-the-oracle", "missing.json")
		t.Fatal("Path returned a missing fixture")
	}
	t.Setenv("GOBLADE_TEST_MISSING_FIXTURE", "1")
	t.Setenv("GOBLADE_CONFORMANCE_DIR", t.TempDir())
	for _, required := range []string{"0", "1"} {
		t.Run(required, func(t *testing.T) {
			t.Setenv("GOBLADE_REQUIRE_CONFORMANCE", required)
			cmd := exec.Command(os.Args[0], "-test.run=^TestMissingConformanceGate$", "-test.v")
			out, err := cmd.CombinedOutput()
			if required == "1" {
				if err == nil || !strings.Contains(string(out), "conformance fixture unavailable:") {
					t.Fatalf("required fixture did not fail: %v\n%s", err, out)
				}
			} else if err != nil || !strings.Contains(string(out), "--- SKIP:") {
				t.Fatalf("optional fixture did not skip: %v\n%s", err, out)
			}
		})
	}
}
