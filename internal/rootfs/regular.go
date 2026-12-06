package rootfs

import (
	"fmt"
	"io/fs"
	"os"
)

// OpenRegular opens a regular file. It rejects symlinks observed at the final
// component and checks that the opened file is the same inode observed by Lstat.
func OpenRegular(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	return openSameRegular(root, name, info)
}

func openSameRegular(root *os.Root, name string, info fs.FileInfo) (*os.File, error) {
	// Even after Lstat, a concurrent replacement can turn the path into a FIFO.
	f, err := root.OpenFile(name, os.O_RDONLY|Nonblock, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		f.Close()
		return nil, fmt.Errorf("%s changed while opening", name)
	}
	return f, nil
}
