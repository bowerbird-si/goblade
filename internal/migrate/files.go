package migrate

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	gotoken "go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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

// ReportDestination pins the directory of a preflighted report.
type ReportDestination struct {
	root *os.Root
	name string
}

// Close releases the pinned report directory.
func (d *ReportDestination) Close() error { return d.root.Close() }

// Write writes the JSON report without following a destination symlink.
func (d *ReportDestination) Write(r Report) error {
	b, err := r.JSON()
	if err != nil {
		return err
	}
	return atomicWrite(d.root, d.name, b)
}

// PrepareReport rejects report paths under protected roots before migration writes.
func PrepareReport(name string, opts Options) (*ReportDestination, error) {
	sourceDir, _, err := sourceParts(opts)
	if err != nil {
		return nil, err
	}
	source, err := directoryPath(sourceDir, false)
	if err != nil {
		return nil, err
	}
	output, err := directoryPath(opts.Out, true)
	if err != nil {
		return nil, err
	}

	path, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	root, parent, err := openAnchoredRoot(filepath.Dir(path), false)
	if err != nil {
		return nil, err
	}
	base := filepath.Base(path)
	resolved := filepath.Join(parent, base)
	for _, protected := range []string{source, output} {
		for _, candidate := range []string{path, resolved} {
			if rel, e := filepath.Rel(protected, candidate); e == nil && filepath.IsLocal(rel) {
				root.Close()
				return nil, fmt.Errorf("--report must be outside source and output directories: %s", name)
			}
		}
	}
	info, err := root.Lstat(base)
	if err == nil {
		if !info.Mode().IsRegular() {
			root.Close()
			return nil, fmt.Errorf("--report is not a regular file: %s", name)
		}
		if opts.Config != "" {
			if config, e := os.Stat(opts.Config); e == nil && os.SameFile(info, config) {
				root.Close()
				return nil, fmt.Errorf("--report aliases migration config: %s", name)
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		root.Close()
		return nil, err
	}
	return &ReportDestination{root: root, name: base}, nil
}

// directoryPath validates each ancestor before a selected root is used or created.
func directoryPath(path string, allowMissing bool) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var paths []string
	for p := abs; ; p = filepath.Dir(p) {
		paths = append(paths, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	for i := len(paths) - 1; i >= 0; i-- {
		info, err := os.Lstat(paths[i])
		if allowMissing && errors.Is(err, fs.ErrNotExist) {
			return abs, nil
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s is not a directory (symlink roots are not allowed)", paths[i])
		}
	}
	return abs, nil
}

// openAnchoredRoot opens path step-by-step from the filesystem root using
// handle-anchored Lstat/Mkdir/OpenRoot/Stat checks so no ancestor or leaf
// symlink or concurrent rename can redirect root acquisition or directory creation.
func openAnchoredRoot(path string, create bool) (*os.Root, string, error) {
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

func openRoots(source, output string) (*os.Root, *os.Root, string, error) {
	src, actualSrc, err := openAnchoredRoot(source, false)
	if err != nil {
		return nil, nil, "", err
	}
	actualOut, err := filepath.Abs(output)
	if err != nil {
		src.Close()
		return nil, nil, "", err
	}
	if actualSrc == actualOut {
		src.Close()
		return nil, nil, "", fmt.Errorf("source and output must be different directories")
	}
	dst, actualOut, err := openAnchoredRoot(output, true)
	if err != nil {
		src.Close()
		return nil, nil, "", err
	}
	srcInfo, err1 := src.Stat(".")
	dstInfo, err2 := dst.Stat(".")
	if err1 == nil && err2 == nil && os.SameFile(srcInfo, dstInfo) {
		dst.Close()
		src.Close()
		return nil, nil, "", fmt.Errorf("source and output must be different directories")
	}
	// A generated directory under the input tree is not an input, including
	// when the user runs lang a second time against its unchanged source.
	skip := ""
	if rel, e := filepath.Rel(actualSrc, actualOut); e == nil && filepath.IsLocal(rel) {
		skip = filepath.ToSlash(rel)
	}
	return src, dst, skip, nil
}

func openDir(root *os.Root, path string) (*os.File, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", path)
	}
	f, err := root.OpenFile(path, os.O_RDONLY|directoryOnly|nonblock, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
		f.Close()
		return nil, fmt.Errorf("%s changed while opening", path)
	}
	return f, nil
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
		f, err := openDir(root, path)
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

func sourceParts(opts Options) (dir, file string, err error) {
	if opts.Diff != "" {
		return opts.Source, "", nil
	}
	info, err := os.Lstat(opts.Source)
	if err != nil {
		return "", "", err
	}
	if info.IsDir() {
		return opts.Source, "", nil
	}
	if !info.Mode().IsRegular() || !strings.HasSuffix(opts.Source, ".blade.php") {
		return "", "", fmt.Errorf("%s: expected a .blade.php file or directory", opts.Source)
	}
	return filepath.Dir(opts.Source), filepath.Base(opts.Source), nil
}

// Run converts a view file or tree, or replays a Git range onto previously migrated files.
func Run(ctx context.Context, opts Options) (Report, error) {
	report := newReport()
	sourceDir, singleFile, err := sourceParts(opts)
	if err != nil {
		return report, err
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
	// All starter models within an output directory are in the same Go
	// package. Reserve any types already declared in existing model files
	// before allocating new names so incremental runs never emit duplicate types.
	usedTypes := map[string]map[string]bool{}
	loadExistingModels := func(dir string) map[string]bool {
		if m, ok := usedTypes[dir]; ok {
			return m
		}
		m := map[string]bool{}
		usedTypes[dir] = m
		f, e := openDir(dst, dir)
		if e != nil {
			return m
		}
		entries, e := f.ReadDir(maxFiles)
		f.Close()
		if e != nil && !errors.Is(e, io.EOF) {
			return m
		}
		fset := gotoken.NewFileSet()
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_blade_model.go") {
				continue
			}
			rel := entry.Name()
			if dir != "." {
				rel = dir + "/" + rel
			}
			srcBytes, e := read(dst, rel, MaxSourceBytes)
			if e != nil {
				continue
			}
			parsed, e := goparser.ParseFile(fset, rel, srcBytes, 0)
			if e != nil {
				continue
			}
			for _, decl := range parsed.Decls {
				gen, ok := decl.(*goast.GenDecl)
				if !ok || gen.Tok != gotoken.TYPE {
					continue
				}
				for _, spec := range gen.Specs {
					if ts, ok := spec.(*goast.TypeSpec); ok {
						m[ts.Name.Name] = true
					}
				}
			}
		}
		return m
	}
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
		dir := filepath.ToSlash(filepath.Dir(name))
		used := loadExistingModels(dir)
		baseType := modelType(name)
		typeName := baseType
		for n := 2; used[typeName]; n++ {
			typeName = baseType + strconv.Itoa(n)
		}
		res, e := template(name, string(data), cfg, typeName)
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
				used[typeName] = true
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
