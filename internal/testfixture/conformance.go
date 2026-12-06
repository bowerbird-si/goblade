// Package testfixture resolves the shared Laravel conformance oracle for tests.
package testfixture

import (
	"os"
	"path/filepath"
	"testing"
)

// Path resolves a fixture relative to the configured conformance directory.
// fallback is the default conformance directory relative to the test package.
func Path(t testing.TB, fallback string, parts ...string) string {
	t.Helper()
	root := os.Getenv("GOBLADE_CONFORMANCE_DIR")
	if root == "" {
		root = fallback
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
