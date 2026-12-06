//go:build unix

package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestWalkRejectsDirectoryReplacedByFIFO(t *testing.T) {
	path := t.TempDir()
	trigger, child := filepath.Join(path, "a"), filepath.Join(path, "b")
	writeTest(t, trigger, "")
	if err := os.Mkdir(child, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	// walk already captured b as a directory. Replace it before descent.
	err = walk(t.Context(), root, "", func(name string) error {
		if name != "a" {
			t.Fatalf("visited unexpected file %q", name)
		}
		if err := os.Remove(child); err != nil {
			t.Fatal(err)
		}
		return syscall.Mkfifo(child, 0600)
	})
	if err == nil {
		t.Fatal("walk accepted a FIFO as a directory")
	}
}

func TestRunRejectsNestedDestinationSymlink(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "alias", "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	writeTest(t, filepath.Join(src, "alias", "nested", "page.blade.php"), "{{ $value }}")
	real := filepath.Join(dst, "real")
	if err := os.Mkdir(real, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dst, "alias")); err != nil {
		t.Fatal(err)
	}

	if _, err := Run(t.Context(), Options{Source: src, Out: dst}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("migration accepted nested destination symlink: %v", err)
	}
	if got, err := os.ReadDir(real); err != nil || len(got) != 0 {
		t.Fatalf("migration wrote through the symlink: %v %v", got, err)
	}
}
