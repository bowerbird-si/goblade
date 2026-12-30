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

func TestAutomaticConformancePin(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=unused", "commit", "-qm", "fixture", "--allow-empty"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	head, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	if err := os.WriteFile("go.mod", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("conformance", 0700); err != nil {
		t.Fatal(err)
	}
	for _, commit := range []string{strings.TrimSpace(string(head)), strings.Repeat("0", 40)} {
		pin := "[oracle]\ncommit = '" + commit + "'\n"
		if err := os.WriteFile("conformance/pin.toml", []byte(pin), 0600); err != nil {
			t.Fatal(err)
		}
		err := checkPin("conformance")
		if (err == nil) != (commit == strings.TrimSpace(string(head))) {
			t.Fatalf("pin %s, HEAD %s: %v", commit, head, err)
		}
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
