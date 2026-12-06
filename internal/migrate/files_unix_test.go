//go:build unix

package migrate

import (
	"os"
	"path/filepath"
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
