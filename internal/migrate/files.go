package migrate

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const maxFiles = 32768
const maxTotalBytes = 256 << 20

func safeName(name string) bool {
	return filepath.IsLocal(name) && fs.ValidPath(filepath.ToSlash(name)) && name != "."
}
func read(root *os.Root, name string, limit int64) ([]byte, error) {
	if !safeName(name) {
		return nil, fmt.Errorf("non-local path %q", name)
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	// Nonblock prevents a concurrent replacement with a FIFO from hanging.
	f, err := root.OpenFile(name, os.O_RDONLY|nonblock, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, fmt.Errorf("%s changed while opening", name)
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	return b, err
}

func atomicWrite(root *os.Root, name string, data []byte) error {
	if !safeName(name) {
		return fmt.Errorf("non-local destination %q", name)
	}
	parent := filepath.Dir(name)
	if err := root.MkdirAll(parent, 0755); err != nil {
		return err
	}
	dest, err := root.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer dest.Close()
	name = filepath.Base(name)
	if info, e := dest.Lstat(name); e == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular destination", name)
	} else if e != nil && !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	temp := ".goblade-" + rand.Text()
	f, err := dest.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer dest.Remove(temp)
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return dest.Rename(temp, name)
}

// WriteReport writes the JSON report to an explicitly selected destination.
func WriteReport(name string, r Report) error {
	b, err := r.JSON()
	if err != nil {
		return err
	}
	return writePath(name, b)
}
func writePath(name string, data []byte) error {
	root, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer root.Close()
	return atomicWrite(root, filepath.Base(name), data)
}

func openRoots(source, output string) (*os.Root, *os.Root, string, error) {
	src, err := os.OpenRoot(source)
	if err != nil {
		return nil, nil, "", err
	}
	actualSrc, err := canonicalDir(source)
	if err != nil {
		src.Close()
		return nil, nil, "", err
	}
	if err = os.MkdirAll(output, 0755); err != nil {
		src.Close()
		return nil, nil, "", err
	}
	actualOut, err := canonicalDir(output)
	if err != nil {
		src.Close()
		return nil, nil, "", err
	}
	if actualSrc == actualOut {
		src.Close()
		return nil, nil, "", fmt.Errorf("source and output must be different directories")
	}
	dst, err := os.OpenRoot(output)
	if err != nil {
		src.Close()
		return nil, nil, "", err
	}
	// A generated directory under the input tree is not an input, including
	// when the user runs lang a second time against its unchanged source.
	skip := ""
	if rel, e := filepath.Rel(actualSrc, actualOut); e == nil && filepath.IsLocal(rel) {
		skip = filepath.ToSlash(rel)
	}
	return src, dst, skip, nil
}
func canonicalDir(path string) (string, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(path)
}

func walk(ctx context.Context, root *os.Root, skip string, visit func(string) error) error {
	count := 0
	var dir func(string, int) error
	dir = func(path string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth >= 96 {
			return fmt.Errorf("%s: directory traversal depth limit exceeded", path)
		}
		f, err := root.Open(path)
		if err != nil {
			return err
		}
		var entries []os.DirEntry
		for {
			batch, e := f.ReadDir(256)
			count += len(batch)
			if count > maxFiles {
				f.Close()
				return fmt.Errorf("%s: directory traversal entry limit exceeded", path)
			}
			entries = append(entries, batch...)
			if errors.Is(e, io.EOF) {
				break
			}
			if e != nil {
				f.Close()
				return e
			}
			if e = ctx.Err(); e != nil {
				f.Close()
				return e
			}
		}
		if err = f.Close(); err != nil {
			return err
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, d := range entries {
			if e := ctx.Err(); e != nil {
				return e
			}
			name := d.Name()
			if path != "." {
				name = path + "/" + name
			}
			if d.Name() == ".git" || name == skip {
				continue
			}
			if d.IsDir() {
				if e := dir(name, depth+1); e != nil {
					return e
				}
			} else if !d.Type().IsRegular() {
				return fmt.Errorf("%s: not a regular file (symlinks are not read)", name)
			} else if e := visit(name); e != nil {
				return e
			}
		}
		return nil
	}
	return dir(".", 0)
}

// Options selects migration input and destination paths.
type Options struct {
	Source, Out, Config, Preset, Diff string
}

// Run converts a view file or tree, or replays a Git range onto previously migrated files.
func Run(ctx context.Context, opts Options) (Report, error) {
	report := newReport()
	sourceDir := opts.Source
	singleFile := ""
	if opts.Diff == "" {
		if info, err := os.Lstat(opts.Source); err == nil {
			if info.Mode().IsRegular() {
				if !strings.HasSuffix(opts.Source, ".blade.php") {
					return report, fmt.Errorf("%s: expected a .blade.php file or directory", opts.Source)
				}
				sourceDir = filepath.Dir(opts.Source)
				singleFile = filepath.Base(opts.Source)
			} else if !info.IsDir() {
				return report, fmt.Errorf("%s: not a regular file or directory", opts.Source)
			}
		}
	}
	src, dst, skip, err := openRoots(sourceDir, opts.Out)
	if err != nil {
		return report, err
	}
	defer src.Close()
	defer dst.Close()
	if opts.Diff != "" {
		return replay(ctx, src, dst, opts)
	}
	cfg, err := loadConfig(src, opts.Config, opts.Preset)
	if err != nil {
		return report, err
	}
	total := 0
	visit := func(name string) error {
		if !strings.HasSuffix(name, ".blade.php") {
			return nil
		}
		data, e := read(src, name, MaxSourceBytes)
		if e != nil {
			return e
		}
		total += len(data)
		if total > maxTotalBytes {
			return fmt.Errorf("template input total exceeds %d bytes", maxTotalBytes)
		}
		res, e := Template(name, string(data), cfg)
		if e != nil {
			return e
		}
		if e = atomicWrite(dst, res.Report.Target, []byte(res.Template)); e != nil {
			return e
		}
		if res.Model != "" {
			// Never silently replace a model the application may have filled in.
			f, e := dst.OpenFile(res.Report.Model, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if e == nil {
				_, e = f.WriteString(res.Model)
				e = errors.Join(e, f.Close())
			}
			if e != nil && !errors.Is(e, fs.ErrExist) {
				return e
			}
		}
		report.add(res.Report)
		return nil
	}
	if singleFile != "" {
		return report, visit(singleFile)
	}
	err = walk(ctx, src, skip, visit)
	return report, err
}

func loadConfig(src *os.Root, explicit, preset string) (Config, error) {
	name := "goblade-migrate.toml"
	var b []byte
	var err error
	if explicit == "" {
		b, err = read(src, name, MaxSourceBytes)
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	} else {
		name = explicit
		root, e := os.OpenRoot(filepath.Dir(explicit))
		if e != nil {
			return Config{}, e
		}
		defer root.Close()
		b, err = read(root, filepath.Base(explicit), MaxSourceBytes)
	}
	if err != nil {
		return Config{}, err
	}
	c, err := decodeConfig(b, preset)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", name, err)
	}
	return c, nil
}
