package migrate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ErrConflicts reports a replay that left some destinations untouched.
var ErrConflicts = errors.New("migration replay has conflicts")

var oid = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

type gitRepo struct {
	dir string
	ctx context.Context
}

func (g gitRepo) read(limit int64, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(g.ctx, "git", args...)
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(), "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(out, limit+1))
	if int64(len(b)) > limit {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, fmt.Errorf("git %s output exceeds %d bytes", args[0], limit)
	}
	wait := cmd.Wait()
	if err != nil {
		return nil, err
	}
	if wait != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], wait, strings.TrimSpace(stderr.String()))
	}
	return b, nil
}
func (g gitRepo) commit(ref string) (string, error) {
	if ref == "" || strings.ContainsAny(ref, "\x00\r\n") {
		return "", fmt.Errorf("invalid Git revision %q", ref)
	}
	b, e := g.read(256, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if e != nil {
		return "", e
	}
	s := strings.TrimSpace(string(b))
	if !oid.MatchString(s) {
		return "", fmt.Errorf("invalid Git object ID")
	}
	return s, nil
}

type tree map[string]string

func (g gitRepo) tree(commit, prefix string) (tree, error) {
	b, e := g.read(16<<20, "ls-tree", "-r", "-z", "--full-tree", commit)
	if e != nil {
		return nil, e
	}
	files := tree{}
	for line := range strings.SplitSeq(string(b), "\x00") {
		meta, path, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		name, ok := strings.CutPrefix(path, prefix)
		if !ok || !(strings.HasSuffix(name, ".blade.php") || name == "goblade-migrate.toml") {
			continue
		}
		f := strings.Fields(meta)
		if len(f) != 3 || f[0] != "100644" && f[0] != "100755" || f[1] != "blob" || !oid.MatchString(f[2]) || !safeName(name) || strings.Count(name, "/") >= 96 {
			return nil, fmt.Errorf("invalid Git source path %q", path)
		}
		files[name] = f[2]
		if len(files) > maxFiles {
			return nil, fmt.Errorf("Git tree file limit exceeded")
		}
	}
	return files, nil
}

func replay(ctx context.Context, src, dst *os.Root, opts Options) (Report, error) {
	report := newReport()
	old, newer, ok := strings.Cut(opts.Diff, "..")
	if !ok || old == "" || newer == "" || strings.HasPrefix(newer, ".") || strings.Contains(newer, "..") {
		return report, fmt.Errorf("--diff requires OLD..NEW")
	}
	g := gitRepo{src.Name(), ctx}
	b, err := g.read(4096, "rev-parse", "--show-prefix")
	if err != nil {
		return report, err
	}
	prefix := strings.TrimSuffix(string(b), "\n")
	a, err := g.commit(old)
	if err != nil {
		return report, err
	}
	z, err := g.commit(newer)
	if err != nil {
		return report, err
	}
	base, err := g.tree(a, prefix)
	if err != nil {
		return report, err
	}
	next, err := g.tree(z, prefix)
	if err != nil {
		return report, err
	}
	var oldCfg, newCfg Config
	if opts.Config != "" {
		oldCfg, err = loadConfig(src, opts.Config, opts.Preset)
		newCfg = oldCfg
	} else {
		configAt := func(t tree) (Config, error) {
			var b []byte
			if object := t["goblade-migrate.toml"]; object != "" {
				var err error
				b, err = g.read(MaxSourceBytes, "cat-file", "blob", object)
				if err != nil {
					return Config{}, err
				}
			}
			return decodeConfig(b, opts.Preset)
		}
		oldCfg, err = configAt(base)
		if err == nil {
			newCfg, err = configAt(next)
		}
	}
	if err != nil {
		return report, err
	}
	changed := map[string]bool{}
	for name, sha := range base {
		if next[name] != sha {
			changed[name] = true
		}
	}
	for name, sha := range next {
		if base[name] != sha {
			changed[name] = true
		}
	}
	if opts.Config == "" && base["goblade-migrate.toml"] != next["goblade-migrate.toml"] {
		for name := range base {
			changed[name] = true
		}
		for name := range next {
			changed[name] = true
		}
	}
	delete(changed, "goblade-migrate.toml")
	names := make([]string, 0, len(changed))
	for name := range changed {
		names = append(names, name)
	}
	sort.Strings(names)
	total := 0
	get := func(name, object string, cfg Config) (Result, error) {
		if object == "" {
			return Result{Report: FileReport{Source: name, Target: targetName(name), ByKind: map[string]int{}, Markers: []Marker{}}}, nil
		}
		b, err := g.read(MaxSourceBytes, "cat-file", "blob", object)
		if err != nil {
			return Result{}, err
		}
		total += len(b)
		if total > maxTotalBytes {
			return Result{}, fmt.Errorf("Git input total exceeds %d bytes", maxTotalBytes)
		}
		return Template(name, string(b), cfg)
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		oldRes, err := get(name, base[name], oldCfg)
		if err != nil {
			return report, err
		}
		newRes, err := get(name, next[name], newCfg)
		if err != nil {
			return report, err
		}
		file := newRes.Report
		file.Model = ""
		target := file.Target
		if oldRes.Template == newRes.Template && (base[name] == "") == (next[name] == "") {
			report.add(file)
			continue
		}
		current, err := read(dst, target, MaxSourceBytes)
		exists := err == nil
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return report, err
		}
		local := string(current)
		merged := newRes.Template
		conflict := false
		switch {
		case !exists && base[name] == "":
			// A new path, with no competing local version.
		case !exists:
			conflict = next[name] != ""
		case base[name] == "":
			conflict = local != newRes.Template
		case next[name] == "":
			conflict = local != oldRes.Template
		case local == newRes.Template || local == oldRes.Template:
		default:
			merged, conflict, err = merge(ctx, local, oldRes.Template, newRes.Template)
			if err != nil {
				return report, err
			}
		}
		if conflict {
			report.Conflicts++
			file.Pending++
			file.ByKind["diff-conflict"]++
			file.Markers = append(file.Markers, Marker{Kind: "diff-conflict", File: name, Line: 1, Column: 1, Detail: "overlapping upstream and local changes; destination left unchanged"})
		} else if next[name] == "" {
			if exists {
				if err = dst.Remove(target); err != nil {
					return report, err
				}
			}
		} else if merged != local || !exists {
			if err = atomicWrite(dst, target, []byte(merged)); err != nil {
				return report, err
			}
		}
		report.add(file)
	}
	if report.Conflicts != 0 {
		return report, ErrConflicts
	}
	return report, nil
}

func merge(ctx context.Context, local, base, next string) (string, bool, error) {
	// Pass only generated file names to git. merge-file uses no attributes,
	// configured merge drivers, working-tree filters or repository checkout.
	dir, err := os.MkdirTemp("", "goblade-merge-")
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(dir)
	for _, f := range []struct{ name, data string }{{"local", local}, {"base", base}, {"next", next}} {
		if err = os.WriteFile(filepath.Join(dir, f.name), []byte(f.data), 0600); err != nil {
			return "", false, err
		}
	}
	cmd := exec.CommandContext(ctx, "git", "merge-file", "--stdout", "--diff3", "--", "local", "base", "next")
	cmd.Dir = dir
	b, err := cmd.Output()
	if err == nil {
		return string(b), false, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 && exit.ExitCode() <= 127 {
		return "", true, nil
	}
	return "", false, fmt.Errorf("git merge-file: %w", err)
}
