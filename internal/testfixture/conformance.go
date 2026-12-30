// Package testfixture resolves the shared Laravel conformance oracle for tests.
package testfixture

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// Path resolves a fixture relative to the configured conformance directory.
// fallback is the default conformance directory relative to the test package.
func Path(t testing.TB, fallback string, parts ...string) string {
	t.Helper()
	root := os.Getenv("GOBLADE_CONFORMANCE_DIR")
	if root == "" {
		root = fallback
		if err := checkPin(root); err != nil {
			if os.Getenv("GOBLADE_REQUIRE_CONFORMANCE") == "1" {
				t.Fatalf("conformance fixture unavailable: %v", err)
			}
			t.Skipf("local Laravel oracle unavailable: %v", err)
		}
	}
	name := filepath.Join(append([]string{root}, parts...)...)
	if _, err := os.Stat(name); err != nil {
		if os.Getenv("GOBLADE_REQUIRE_CONFORMANCE") == "1" || !os.IsNotExist(err) {
			t.Fatalf("conformance fixture unavailable: %v", err)
		}
		t.Skipf("local Laravel oracle not available: %s", name)
	}
	return name
}

// ConformanceDir locates the root of the local Laravel oracle from a top-level test package.
func ConformanceDir(t testing.TB) string {
	t.Helper()
	return Path(t, "../../oxblade/conformance")
}

// Only automatic discovery requires the pinned checkout. Explicit overrides
// also support exported fixtures without a Git working tree.
func checkPin(root string) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		if filepath.Dir(dir) == dir {
			return fmt.Errorf("cannot locate Goblade module")
		}
		dir = filepath.Dir(dir)
	}
	var pin struct {
		Oracle struct{ Commit string }
	}
	if _, err := toml.DecodeFile(filepath.Join(dir, "conformance", "pin.toml"), &pin); err != nil {
		return err
	}
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("cannot verify %s at %s: %w", root, pin.Oracle.Commit, err)
	}
	if got := strings.TrimSpace(string(out)); got != pin.Oracle.Commit {
		return fmt.Errorf("%s is at %s, want %s", root, got, pin.Oracle.Commit)
	}
	return nil
}
