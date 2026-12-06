package rootfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Open opens path step-by-step from the filesystem root using
// handle-anchored Lstat/Mkdir/OpenRoot/Stat checks so no ancestor or leaf
// symlink or concurrent rename can redirect root acquisition or directory creation.
func Open(path string, create bool) (*os.Root, string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	vol := filepath.VolumeName(abs)
	rootPath := vol + string(filepath.Separator)
	rel := strings.TrimPrefix(abs, rootPath)
	cur, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, "", err
	}
	if rel == "" {
		return cur, abs, nil
	}
	defer cur.Close()
	next, err := walkDir(cur, rel, create)
	return next, abs, err
}

// EnsureDir creates a local directory and returns a pinned handle to it. It
// rejects symlinks in every component and leaves root open for the caller.
func EnsureDir(root *os.Root, rel string) (*os.Root, error) {
	if !filepath.IsLocal(rel) || !fs.ValidPath(filepath.ToSlash(rel)) {
		return nil, fmt.Errorf("non-local directory %q", rel)
	}
	return walkDir(root, rel, true)
}

func walkDir(root *os.Root, rel string, create bool) (*os.Root, error) {
	if rel == "." {
		return root.OpenRoot(".")
	}
	cur := root
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		next, err := openChild(cur, seg, create)
		if cur != root {
			cur.Close()
		}
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

func openChild(root *os.Root, seg string, create bool) (*os.Root, error) {
	info, err := root.Lstat(seg)
	if create && errors.Is(err, fs.ErrNotExist) {
		if mkErr := root.Mkdir(seg, 0755); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
			return nil, mkErr
		}
		info, err = root.Lstat(seg)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory (symlink directories are not allowed)", filepath.Join(root.Name(), seg))
	}
	next, err := root.OpenRoot(seg)
	if err != nil {
		return nil, err
	}
	opened, err := next.Stat(".")
	if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
		next.Close()
		return nil, fmt.Errorf("%s changed while opening", filepath.Join(root.Name(), seg))
	}
	return next, nil
}
