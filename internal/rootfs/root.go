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
	built := rootPath
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		built = filepath.Join(built, seg)
		info, err := cur.Lstat(seg)
		if create && errors.Is(err, fs.ErrNotExist) {
			if mkErr := cur.Mkdir(seg, 0755); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
				cur.Close()
				return nil, "", mkErr
			}
			info, err = cur.Lstat(seg)
		}
		if err != nil {
			cur.Close()
			return nil, "", err
		}
		if !info.IsDir() {
			cur.Close()
			return nil, "", fmt.Errorf("%s is not a directory (symlink roots are not allowed)", built)
		}
		next, err := cur.OpenRoot(seg)
		if err != nil {
			cur.Close()
			return nil, "", err
		}
		opened, err := next.Stat(".")
		if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
			next.Close()
			cur.Close()
			return nil, "", fmt.Errorf("%s changed while opening", built)
		}
		cur.Close()
		cur = next
	}
	return cur, abs, nil
}
