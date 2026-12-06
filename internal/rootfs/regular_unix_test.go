//go:build unix

package rootfs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRegularOpenRejectsReplacedFIFO(t *testing.T) {
	const child = "GOBLADE_TEST_REPLACED_FIFO"
	if os.Getenv(child) != "1" {
		// Isolate the open in a process so a regression cannot hang the test suite.
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRegularOpenRejectsReplacedFIFO$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("FIFO replacement check: %v (%v)\n%s", err, ctx.Err(), out)
		}
		return
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "view"
	if err := root.WriteFile(name, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := root.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(dir+"/"+name, 0600); err != nil {
		if errors.Is(err, syscall.ENOTSUP) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	f, err := openSameRegular(root, name, info)
	if err == nil {
		f.Close()
		t.Fatal("opened a FIFO as the original regular file")
	}
	if !strings.Contains(err.Error(), "changed while opening") {
		t.Fatalf("expected post-open identity rejection, got %v", err)
	}
}
